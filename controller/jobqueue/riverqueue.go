// The playbook job queue uses River. PostgreSQL is the production backend;
// SQLite (experimental in River) is supported for local runs and demos. The
// scheduler enqueues one job per (target, playbook) pair; a River client in the
// master process consumes them and dispatches each run to the worker pool,
// with at most as many concurrent runs as there are worker processes.
package jobqueue

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/riverdriver/riversqlite"
	"github.com/riverqueue/river/rivermigrate"
	"go.uber.org/zap"

	// Registers the "sqlite" database/sql driver used by riversqlite.
	_ "modernc.org/sqlite"
)

const (
	// QueueName is the name of the queue playbook runs are worked from.
	QueueName = "playbooks"

	// jobKind identifies playbook run jobs in the river_job table.
	jobKind = "playbook_run"

	// jobTimeout bounds one playbook run; a run that outlives it is canceled
	// and its result is still recorded by the applier.
	jobTimeout = 30 * time.Minute

	// maxAttempts is how many times a failed run is retried before River
	// discards the job. The next scheduled run enqueues the playbook again
	// regardless, so this only bounds immediate re-runs.
	maxAttempts = 3
)

// PlaybookRunArgs is the payload of one playbook run job.
type PlaybookRunArgs struct {
	// Target is the collection target name.
	Target string `json:"target"`
	// Playbook is the job name within the target (strangle.yml name).
	Playbook string `json:"playbook"`
	// RunID is the store run this job executes. Empty for legacy callers.
	RunID uint64 `json:"run_id,omitempty"`
	// Check requests Ansible's --check (dry-run) mode for this job.
	Check bool `json:"check,omitempty"`
}

// Kind implements river.JobArgs.
func (PlaybookRunArgs) Kind() string { return jobKind }

// PlaybookWorker works playbook run jobs.
type PlaybookWorker struct {
	river.WorkerDefaults[PlaybookRunArgs]
	// Run executes the named playbook of the named target and records its
	// result. In production it is the applier's Trigger.
	Run func(ctx context.Context, target, playbook string) error
	// RunWithID is the production variant: it receives the store run ID and
	// the check-mode flag so the applier updates the record created at
	// enqueue time and builds the right ansible-playbook arguments.
	RunWithID func(ctx context.Context, target, playbook string, runID uint64, check bool) error
}

// Work implements river.Worker.
func (w *PlaybookWorker) Work(ctx context.Context, job *river.Job[PlaybookRunArgs]) error {
	if w.RunWithID != nil {
		return w.RunWithID(ctx, job.Args.Target, job.Args.Playbook, job.Args.RunID, job.Args.Check)
	}
	if w.Run == nil {
		return fmt.Errorf("riverqueue: worker has no run function")
	}
	return w.Run(ctx, job.Args.Target, job.Args.Playbook)
}

// backend is the common surface of the PostgreSQL and SQLite River clients.
type backend interface {
	EnqueueRun(context.Context, string, string, uint64, bool) (string, error)
	CancelRun(context.Context, string) error
	Start(context.Context) error
	Stop(context.Context) error
	Close()
}

// Client is a handle on the River queue for playbook runs.
type Client struct {
	backend backend
}

// Open connects to the database at dsn, applies River's migrations and builds
// a client that works playbook runs with at most workers concurrent runs.
// A postgres:// DSN selects PostgreSQL; anything else selects SQLite. The
// logger is dedicated to River's own logs and may use a different level from
// strangle's main logger.
func Open(ctx context.Context, dsn string, workers int, run func(ctx context.Context, target, playbook string, runID uint64, check bool) error, riverLogger *zap.Logger) (*Client, error) {
	// River logs through slog; the adapter writes to a zap core that already
	// carries the component field, so every River entry is tagged too.
	sugared := logging.WithComponent(riverLogger, logging.ComponentRiverQueue)
	slogLogger := slog.New(newZapSlogHandler(sugared.Desugar().Core()))
	riverWorkers := river.NewWorkers()
	river.AddWorker(riverWorkers, &PlaybookWorker{RunWithID: func(ctx context.Context, target, playbook string, runID uint64, check bool) error {
		ctx = ansible_playbook_wrapper.WithCheck(ansible_playbook_wrapper.WithRunID(ctx, runID), check)
		return run(ctx, target, playbook, runID, check)
	}})
	conf := &river.Config{
		JobTimeout:  jobTimeout,
		MaxAttempts: maxAttempts,
		Queues: map[string]river.QueueConfig{
			QueueName: {MaxWorkers: workers},
		},
		Workers: riverWorkers,
		Logger:  slogLogger,
	}

	if isPostgres(dsn) {
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			return nil, fmt.Errorf("riverqueue: connect: %w", err)
		}
		driver := riverpgxv5.New(pool)
		client, err := openClient(ctx, driver, conf, slogLogger, func() { pool.Close() })
		if err != nil {
			return nil, err
		}
		return &Client{backend: &pgBackend{client: client, pool: pool}}, nil
	}

	db, err := sql.Open("sqlite", sqliteDriverDSN(dsn))
	if err != nil {
		return nil, fmt.Errorf("riverqueue: open sqlite: %w", err)
	}
	// SQLite allows one writer at a time; a single connection avoids most
	// SQLITE_BUSY errors. The DSN also sets a busy timeout and WAL journaling.
	db.SetMaxOpenConns(1)
	driver := riversqlite.New(db)
	client, err := openClient(ctx, driver, conf, slogLogger, func() { db.Close() })
	if err != nil {
		return nil, err
	}
	return &Client{backend: &sqliteBackend{client: client, db: db}}, nil
}

// openClient applies River's migrations and creates a client for either driver.
func openClient[TTx any](ctx context.Context, driver riverdriver.Driver[TTx], conf *river.Config, logger *slog.Logger, closeOnError func()) (*river.Client[TTx], error) {
	migrator, err := rivermigrate.New(driver, &rivermigrate.Config{Logger: logger})
	if err != nil {
		closeOnError()
		return nil, fmt.Errorf("riverqueue: new migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		closeOnError()
		return nil, fmt.Errorf("riverqueue: migrate: %w", err)
	}
	client, err := river.NewClient(driver, conf)
	if err != nil {
		closeOnError()
		return nil, fmt.Errorf("riverqueue: new client: %w", err)
	}
	return client, nil
}

func isPostgres(dsn string) bool {
	s := strings.ToLower(strings.TrimSpace(dsn))
	return strings.HasPrefix(s, "postgres://") || strings.HasPrefix(s, "postgresql://")
}

// sqliteDriverDSN converts the strangle SQLite DSN forms (bare path, file: URI,
// sqlite:// or sqlite3:// URI) into a modernc.org/sqlite URL with the pragmas
// River recommends: a busy timeout, foreign keys and WAL journaling.
func sqliteDriverDSN(dsn string) string {
	s := strings.TrimSpace(dsn)
	lower := strings.ToLower(s)
	for _, prefix := range []string{"sqlite3://", "sqlite://"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	if !strings.HasPrefix(s, "file:") {
		s = "file:" + s
	}
	const pragmas = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate"
	if strings.Contains(s, "?") {
		return s + "&" + pragmas
	}
	return s + "?" + pragmas
}

// pgBackend adapts River's PostgreSQL client to backend.
type pgBackend struct {
	client *river.Client[pgx.Tx]
	pool   *pgxpool.Pool
}

func (b *pgBackend) EnqueueRun(ctx context.Context, target, playbook string, runID uint64, check bool) (string, error) {
	res, err := b.client.Insert(ctx, PlaybookRunArgs{
		Target: target, Playbook: playbook, RunID: runID, Check: check,
	}, &river.InsertOpts{Queue: QueueName})
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(res.Job.ID, 10), nil
}

func (b *pgBackend) CancelRun(ctx context.Context, jobID string) error {
	id, err := strconv.ParseInt(jobID, 10, 64)
	if err != nil {
		return fmt.Errorf("riverqueue: invalid job ID %q: %w", jobID, err)
	}
	_, err = b.client.JobCancel(ctx, id)
	return err
}

func (b *pgBackend) Start(ctx context.Context) error { return b.client.Start(ctx) }
func (b *pgBackend) Stop(ctx context.Context) error  { return b.client.Stop(ctx) }
func (b *pgBackend) Close()                          { b.pool.Close() }

// sqliteBackend adapts River's SQLite client to backend.
type sqliteBackend struct {
	client *river.Client[*sql.Tx]
	db     *sql.DB
}

func (b *sqliteBackend) EnqueueRun(ctx context.Context, target, playbook string, runID uint64, check bool) (string, error) {
	res, err := b.client.Insert(ctx, PlaybookRunArgs{
		Target: target, Playbook: playbook, RunID: runID, Check: check,
	}, &river.InsertOpts{Queue: QueueName})
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(res.Job.ID, 10), nil
}

func (b *sqliteBackend) CancelRun(ctx context.Context, jobID string) error {
	id, err := strconv.ParseInt(jobID, 10, 64)
	if err != nil {
		return fmt.Errorf("riverqueue: invalid job ID %q: %w", jobID, err)
	}
	_, err = b.client.JobCancel(ctx, id)
	return err
}

func (b *sqliteBackend) Start(ctx context.Context) error { return b.client.Start(ctx) }
func (b *sqliteBackend) Stop(ctx context.Context) error  { return b.client.Stop(ctx) }
func (b *sqliteBackend) Close()                          { b.db.Close() }

// EnqueueRun adds a job that runs the named playbook of the named target. It
// returns the River job ID, and carries runID in the payload so the worker can
// mark that run record as running.
func (c *Client) EnqueueRun(ctx context.Context, target, playbook string, runID uint64, check bool) (string, error) {
	return c.backend.EnqueueRun(ctx, target, playbook, runID, check)
}

// CancelRun marks a queued or running job as canceled. River cancels the
// worker's context for running jobs; the applier observes that context and
// finalizes the run record as canceled.
func (c *Client) CancelRun(ctx context.Context, jobID string) error {
	return c.backend.CancelRun(ctx, jobID)
}

// Start begins fetching and working queued playbook runs. Canceling ctx later
// does not cancel in-flight jobs; use Stop for a graceful drain.
func (c *Client) Start(ctx context.Context) error { return c.backend.Start(ctx) }

// Stop gracefully shuts the client down, waiting for in-flight runs to finish
// and be recorded, bounded by ctx.
func (c *Client) Stop(ctx context.Context) error { return c.backend.Stop(ctx) }

// Close releases the database pool.
func (c *Client) Close() { c.backend.Close() }

package jobqueue

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestOpenSQLiteWorksRuns(t *testing.T) {
	t.Parallel()

	dsn := "sqlite://" + filepath.Join(t.TempDir(), "river.db")
	type worked struct {
		project, playbook string
		runID             uint64
		check             bool
	}
	got := make(chan worked, 1)
	client, err := Open(context.Background(), dsn, 1, func(_ context.Context, project, playbook string, runID uint64, check bool) error {
		got <- worked{project, playbook, runID, check}
		return nil
	}, zap.NewNop())
	if err != nil {
		t.Fatalf("open sqlite queue: %v", err)
	}
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := client.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	jobID, err := client.EnqueueRun(ctx, "demo", "demo", 42, false)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if jobID == "" {
		t.Fatal("empty job ID")
	}

	select {
	case job := <-got:
		if job.project != "demo" || job.playbook != "demo" || job.runID != 42 || job.check {
			t.Fatalf("unexpected job payload: %+v", job)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("job was not worked")
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	if err := client.Stop(stopCtx); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func TestCancelStaleRunsSQLite(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	client, err := Open(ctx, "sqlite://"+filepath.Join(t.TempDir(), "river.db"), 1, nil, zap.NewNop())
	if err != nil {
		t.Fatalf("open sqlite queue: %v", err)
	}
	defer client.Close()

	old := time.Now().Add(-time.Hour).UTC()
	ids := make([]int64, 0, 2)
	for i := 0; i < 2; i++ {
		jobID, err := client.EnqueueRun(ctx, "stale", "demo", 1, false)
		if err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		id, err := strconv.ParseInt(jobID, 10, 64)
		if err != nil {
			t.Fatalf("parse job ID: %v", err)
		}
		ids = append(ids, id)
	}

	b := client.backend.(*sqliteBackend)
	for _, id := range ids {
		if _, err := b.db.ExecContext(ctx,
			`UPDATE river_job SET created_at = ? WHERE id = ?`, old, id); err != nil {
			t.Fatalf("age job: %v", err)
		}
	}
	// A failure before the server went offline leaves a job retryable; that
	// retry is stale too and must not be worked on startup.
	if _, err := b.db.ExecContext(ctx,
		`UPDATE river_job SET state = 'retryable' WHERE id = ?`, ids[1]); err != nil {
		t.Fatalf("make job retryable: %v", err)
	}

	canceled, err := client.CancelStaleRuns(ctx, 10*time.Minute)
	if err != nil {
		t.Fatalf("cancel stale runs: %v", err)
	}
	if canceled != 2 {
		t.Fatalf("CancelStaleRuns() = %d, want 2", canceled)
	}

	for _, id := range ids {
		var state string
		if err := b.db.QueryRowContext(ctx, `SELECT state FROM river_job WHERE id = ?`, id).Scan(&state); err != nil {
			t.Fatalf("read job state: %v", err)
		}
		if state != "cancelled" {
			t.Fatalf("stale job %d state = %q, want cancelled", id, state)
		}
	}
}

func TestSQLiteDriverDSN(t *testing.T) {
	t.Parallel()

	got := sqliteDriverDSN("sqlite://river.db")
	if want := "file:river.db?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate"; got != want {
		t.Fatalf("sqliteDriverDSN() = %q, want %q", got, want)
	}
}

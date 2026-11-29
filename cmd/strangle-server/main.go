// Command strangle-server runs the strangle master process and its workers.
//
// "strangle-server serve" runs the master process, which spawns worker child
// processes that each own one embedded Ansible interpreter and dispatch
// playbook runs to them over unix sockets (the "worker" subcommand).
// Operator-facing commands live in the separate strangle-cli binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/common/sandboxing"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/controller/collection_manager"
	"github.com/kakwa/strangle/controller/housekeeping"
	"github.com/kakwa/strangle/controller/jobmanager"
	"github.com/kakwa/strangle/controller/jobqueue"
	"github.com/kakwa/strangle/controller/jobworker"
	"github.com/kakwa/strangle/controller/ssh"
	"github.com/kakwa/strangle/model"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var (
	serverConfigPath     string
	collectionConfigPath string
	socketPath           string
	sandboxManifestPath  string
	workerID             int
)

func main() {
	root := &cobra.Command{
		Use:   "strangle-server",
		Short: "Run the strangle server and its workers.",
		// The error is printed by main; keep cobra from printing it too.
		SilenceErrors: true,
		SilenceUsage:  true,
		Long: "strangle-server applies Ansible playbooks from a collection of targets " +
			"on a schedule and reports on the results through an HTTP API and web UI.\n\n" +
			"It reads two configuration files: a server file with process-level " +
			"settings and a collection file listing the Ansible targets to apply. " +
			"Each target directory must contain its own strangle.yml.\n\n" +
			"Run \"strangle-server serve\" to start the master process. Operator " +
			"commands (user, token, collection, run, hosts, ...) are in strangle-cli.",
	}

	root.AddCommand(serveCmd())
	root.AddCommand(workerCmd())

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// serveCmd starts the master process: it spawns the worker child processes,
// schedules the playbook runs and serves the HTTP API and web UI.
func serveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the strangle server (master process).",
		RunE:  run,
	}
	cmd.Flags().StringVarP(&serverConfigPath, "server-config", "s", "config/server.yml", "path to the server configuration file")
	cmd.Flags().StringVarP(&collectionConfigPath, "collection-config", "c", "config/collection.yml", "path to the collection configuration file")
	return cmd
}

// workerCmd is the subcommand run inside a worker child process: it serves
// the worker JSON-RPC API over a unix socket.
func workerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "worker",
		Short: "Run as a worker child process (started by the master, not for direct use).",
		RunE:  runWorker,
	}
	cmd.Flags().StringVar(&socketPath, "socket", "", "unix socket path to serve the worker JSON-RPC API on (required)")
	cmd.Flags().IntVar(&workerID, "worker-id", -1, "stable id of the worker slot assigned by the master (required)")
	cmd.Flags().StringVarP(&serverConfigPath, "server-config", "s", "config/server.yml", "path to the server configuration file")
	cmd.Flags().StringVarP(&collectionConfigPath, "collection-config", "c", "config/collection.yml", "path to the collection configuration file")
	cmd.Flags().StringVar(&sandboxManifestPath, "sandbox", "", "Landlock manifest written by the master (internal use)")
	_ = cmd.MarkFlagRequired("socket")
	_ = cmd.MarkFlagRequired("worker-id")
	return cmd
}

func run(cmd *cobra.Command, args []string) error {
	conf, err := cfg.Load(serverConfigPath, collectionConfigPath)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	lg, err := logging.New(conf.Server.LogLevel)
	if err != nil {
		return err
	}
	defer func() { _ = lg.Sync() }()

	// River emits its own client and migration logs at a separately
	// configurable level, so they can be kept quiet while strangle's logs
	// stay verbose. The queue adds the riverqueue component field itself.
	riverLG, err := logging.New(conf.Server.RiverLogs.Level)
	if err != nil {
		return err
	}
	defer func() { _ = riverLG.Sync() }()

	// Each subsystem tags its own entries; these component loggers are for
	// the master/worker process-level entries that sit outside them.
	apiLG := logging.WithComponent(lg, logging.ComponentAPI)
	dbLG := logging.WithComponent(lg, logging.ComponentDB)
	managerLG := logging.WithComponent(lg, logging.ComponentWorkerManager)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	// Git-backed targets are cloned into their configured path and pinned
	// to their tracked ref. A failure is reported, not fatal: the target
	// can be synced later through the collection hook endpoint.
	collMgr := collection_manager.New(conf.Targets, apiLG.Desugar())
	if collMgr.HasGit() {
		if err := collMgr.InitialSync(ctx); err != nil {
			apiLG.Errorw("collection sync failed at startup", "error", err)
		}
	}

	// The master keeps its own SSH multi for the host-key approval API; the
	// trust decisions are shared with the workers through the per-scope
	// files on disk.
	multi, err := ssh.BuildMulti(collMgr.Targets())
	if err != nil {
		return fmt.Errorf("failed to initialize SSH transport: %w", err)
	}
	defer multi.Close()

	// Spawn the worker child processes that actually run the playbooks.
	binPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	workerOpts, err := workerOptions(conf, collMgr.Targets(), lg)
	if err != nil {
		return err
	}
	mgr, err := jobmanager.NewManager(ctx, binPath, serverConfigPath, collectionConfigPath, conf.Server.Workers, lg, workerOpts...)
	if err != nil {
		return fmt.Errorf("failed to start workers: %w", err)
	}
	// Supervise the pool: a worker that dies or stops answering health
	// pings is restarted (with backoff) by the manager.
	mgr.Start(ctx)
	go func() {
		<-mgr.Down()
		managerLG.Errorw("a worker slot is permanently down; playbook runs will fail until the master is restarted")
	}()

	var (
		d        *store.DB
		jobQueue *jobqueue.Client
	)
	// fail stops everything started so far, in reverse order, before
	// returning err.
	fail := func(format string, err error) error {
		if jobQueue != nil {
			jobQueue.Close()
		}
		if d != nil {
			warnOn(dbLG, "failed to close store", d.Close())
		}
		warnOn(managerLG, "failed to stop workers", mgr.Stop())
		return fmt.Errorf(format, err)
	}

	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	d, err = store.Open(dctx, conf.Server.Database.DSN, store.WithLogger(lg))
	cancel()
	if err != nil {
		return fail("failed to open database: %w", err)
	}

	// collection.yml (including any git checkout refreshed above) is the
	// source of truth for collections. Replace their database rows at startup
	// so IDs, options and playbooks match the live configuration.
	dctx, cancel = context.WithTimeout(ctx, 15*time.Second)
	err = d.SyncCollections(dctx, collMgr.Targets())
	cancel()
	if err != nil {
		return fail("failed to load collections into database: %w", err)
	}

	var st store.Store = d
	var users auth.UserStore = d.Users()
	var tokens auth.TokenStore = d.Tokens()
	var access auth.CollectionAccess = d.Access()

	apr := ansible_playbook_wrapper.NewAnsible(collMgr.Targets(), mgr, st, lg)

	// Playbook runs flow through a postgres-backed River queue and a River
	// client in this process dispatches them to the worker pool. The
	// scheduler below decides when each individual (target, playbook) pair
	// runs.
	jobQueue, err = jobqueue.Open(ctx, conf.Server.Database.DSN, conf.Server.Workers, func(ctx context.Context, target, playbook string, runID uint64, check bool) error {
		return apr.Trigger(ansible_playbook_wrapper.WithCheck(ansible_playbook_wrapper.WithRunID(ctx, runID), check), target, playbook)
	}, riverLG)
	if err != nil {
		return fail("failed to initialize job queue: %w", err)
	}
	var enqueue api.RunEnqueuer = jobQueue

	jobProvider, runScheduled := scheduleCallbacks(collMgr, st, jobQueue, lg)
	sched := jobqueue.New(conf.Server.Schedule, jobProvider, runScheduled, lg)
	var syncer api.Syncer
	if collMgr.HasGit() {
		syncer = collMgr
	}
	srv := api.New(conf.Server.ListenAddr, apr, st, multi, enqueue, syncer, users, tokens, conf.Server.Auth.Token, lg,
		api.WithCollectionAccess(access),
		api.WithAuthDisabledIf(conf.Server.AuthDisable),
		api.WithTLS(conf.Server.TLS.CertFile, conf.Server.TLS.KeyFile))

	done := make(chan struct{})
	go func() {
		sched.Run(ctx)
		close(done)
	}()

	retentionDone := housekeeping.Start(ctx,
		housekeeping.NewRetention(st, conf.Server.Retention, collMgr.Targets, dbLG.Desugar()))
	cleanupDone := housekeeping.Start(ctx,
		housekeeping.NewHostCleanup(st, conf.Server.HostCleanup, collMgr.Targets, dbLG.Desugar()))

	// The queue runs on its own context, not the signal context: a SIGTERM
	// must not hard-cancel in-flight runs; Stop drains them.
	queueCtx, cancelQueue := context.WithCancel(context.Background())
	defer cancelQueue()
	if err := jobQueue.Start(queueCtx); err != nil {
		return fail("failed to start job queue: %w", err)
	}

	apiLG.Infow("starting strangle",
		"addr", conf.Server.ListenAddr,
		"default_schedule", conf.Server.Schedule,
		"scheduled_jobs", len(jobProvider()),
		"workers", conf.Server.Workers,
		"queue", "river",
		"targets", apr.TargetNames(),
	)
	if err := srv.ListenAndServe(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		apiLG.Errorw("server failed", "error", err)
		shutdown(stop, done, retentionDone, cleanupDone, mgr, st, jobQueue, lg)
		return err
	}
	shutdown(stop, done, retentionDone, cleanupDone, mgr, st, jobQueue, lg)
	apiLG.Infow("strangle stopped")
	return nil
}

// workerOptions builds the manager options for the sandbox configuration.
func workerOptions(conf cfg.Config, targets []cfg.TargetConfig, lg *zap.Logger) ([]jobmanager.ManagerOption, error) {
	if !conf.Server.Sandbox.Enabled {
		return nil, nil
	}
	if !sandboxing.KernelSupported() {
		logging.WithComponent(lg, logging.ComponentWorkerManager).
			Warnw("Landlock is not supported by this kernel: collection sandboxing will not be enforced")
	}
	manifests, err := sandboxing.Build(conf.Server.Sandbox, targets, serverConfigPath, collectionConfigPath)
	if err != nil {
		return nil, fmt.Errorf("build sandbox policies: %w", err)
	}
	return []jobmanager.ManagerOption{jobmanager.WithSandbox(manifests)}, nil
}

// scheduleCallbacks returns the job provider and callback for the scheduler.
// The provider reads the live target list on every reconcile: git-backed
// targets gain (or change) their playbooks and schedules only after a sync.
func scheduleCallbacks(collMgr *collection_manager.Manager, st store.Store, jobQueue *jobqueue.Client, lg *zap.Logger) (func() []jobqueue.Job, func(context.Context, string, string) error) {
	provider := func() []jobqueue.Job {
		var jobs []jobqueue.Job
		for _, t := range collMgr.Targets() {
			for _, pb := range t.Playbooks {
				jobs = append(jobs, jobqueue.Job{Target: t.Name, Playbook: pb.Name, Schedule: pb.Schedule})
			}
		}
		return jobs
	}
	runScheduled := func(ctx context.Context, target, playbook string) error {
		record := store.RunRecord{Target: target, Playbook: playbook, State: store.RunStateQueued}
		if err := st.CreateRun(ctx, &record); err != nil {
			return err
		}
		jobID, err := jobQueue.EnqueueRun(ctx, target, playbook, record.ID, false)
		if err != nil {
			return err
		}
		record.JobID = jobID
		if err := st.UpdateRun(ctx, record); err != nil {
			logging.WithComponent(lg, logging.ComponentDB).Warnw(
				"failed to store job ID for scheduled run", "run", record.ID, "error", err)
		}
		return nil
	}
	return provider, runScheduled
}

// runWorker serves the worker JSON-RPC API inside a worker child process.
func runWorker(cmd *cobra.Command, args []string) error {
	if socketPath == "" {
		return errors.New("--socket is required")
	}
	if workerID < 0 {
		return errors.New("--worker-id is required and must be non-negative")
	}

	// A sandboxed worker is pinned to one collection. Read and apply its
	// manifest before any SSH manager or embedded interpreter is created,
	// so no sibling collection's credentials enter this process.
	var manifest sandboxing.Manifest
	if sandboxManifestPath != "" {
		var err error
		manifest, err = sandboxing.ReadFile(sandboxManifestPath)
		if err != nil {
			return err
		}
		sandboxing.SetEnv(manifest.Env)
	}

	conf, err := cfg.Load(serverConfigPath, collectionConfigPath)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if manifest.Collection != "" {
		owned := make([]cfg.TargetConfig, 0, 1)
		for _, t := range conf.Targets {
			if t.Name == manifest.Collection {
				owned = append(owned, t)
			}
		}
		if len(owned) != 1 {
			return fmt.Errorf("sandbox manifest names unknown collection %q", manifest.Collection)
		}
		conf.Targets = owned
	}

	lg, err := logging.New(conf.Server.LogLevel)
	if err != nil {
		return err
	}
	defer func() { _ = lg.Sync() }()
	// Every component created inside this process inherits the worker id and
	// pid, so their entries can be matched with the manager's logs even as
	// the slot's process is restarted.
	workerBase := logging.WithWorker(lg, workerID)
	workerLG := logging.WithComponent(workerBase, logging.ComponentWorker)

	if sandboxManifestPath != "" {
		if !sandboxing.KernelSupported() {
			workerLG.Warnw("Landlock is not supported by this kernel: sandboxing is not enforced")
		}
		if err := sandboxing.Apply(manifest); err != nil {
			return fmt.Errorf("apply sandbox: %w", err)
		}
	}

	// The worker shares the master's checkouts: resolve the playbooks of
	// git-backed targets from disk so its SSH managers match what the
	// master will dispatch. Reload does not touch git.
	collMgr := collection_manager.New(conf.Targets, workerBase)
	if err := collMgr.Reload(); err != nil {
		workerLG.Errorw("failed to fully resolve collection for worker", "error", err)
	}

	multi, err := ssh.BuildMulti(collMgr.Targets())
	if err != nil {
		return fmt.Errorf("failed to initialize SSH transport: %w", err)
	}
	defer multi.Close()

	runner, err := ansible_playbook_wrapper.NewRunner(multi)
	if err != nil {
		return fmt.Errorf("failed to initialize embedded Python: %w", err)
	}
	defer runner.Close()

	srv := jobworker.NewRPCServer(jobworker.NewServer(runner, multi, workerBase))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	workerLG.Infow("starting worker", "socket", socketPath)
	return jobworker.Serve(ctx, socketPath, srv, workerBase, 10*time.Second)
}

// shutdown stops the scheduler, drains the job queue (waiting for in-flight
// playbook runs to finish and be recorded), then terminates the workers and
// closes the store in that order: in-progress runs may still be writing to
// the store while they finish, and they run inside the worker processes.
func shutdown(stop context.CancelFunc, done, retentionDone, cleanupDone <-chan struct{}, mgr *jobmanager.Manager, st store.Store, jobQueue *jobqueue.Client, lg *zap.Logger) {
	stop()
	<-done
	<-retentionDone
	<-cleanupDone
	qctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	warnOn(logging.WithComponent(lg, logging.ComponentRiverQueue), "job queue did not drain in time", jobQueue.Stop(qctx))
	cancel()
	jobQueue.Close()
	warnOn(logging.WithComponent(lg, logging.ComponentWorkerManager), "failed to stop workers", mgr.Stop())
	warnOn(logging.WithComponent(lg, logging.ComponentDB), "failed to close store", st.Close())
}

// warnOn logs what as a warning if err is non-nil.
func warnOn(lg *zap.SugaredLogger, what string, err error) {
	if err != nil {
		lg.Warnw(what, "error", err)
	}
}

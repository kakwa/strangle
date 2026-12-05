// Command strangle-server runs the strangle master process and its workers.
//
// "strangle-server serve" runs the master process, which spawns worker child
// processes that each own one embedded Ansible interpreter and dispatch
// playbook runs to them over unix sockets (the "worker" subcommand). Local
// UI accounts are provisioned out of band with the "user" subcommand.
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
	"github.com/kakwa/strangle/common/cipher"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/common/sandboxing"
	"github.com/kakwa/strangle/common/vault"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/controller/housekeeping"
	"github.com/kakwa/strangle/controller/jobmanager"
	"github.com/kakwa/strangle/controller/jobqueue"
	"github.com/kakwa/strangle/controller/jobworker"
	"github.com/kakwa/strangle/controller/project_manager"
	"github.com/kakwa/strangle/controller/ssh"
	"github.com/kakwa/strangle/model"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var (
	serverConfigPath    string
	projectConfigPath   string
	socketPath          string
	sandboxManifestPath string
	runtimeDir          string
	workerID            int
)

func main() {
	root := &cobra.Command{
		Use:   "strangle-server",
		Short: "Run the strangle server and its workers.",
		// The error is printed by main; keep cobra from printing it too.
		SilenceErrors: true,
		SilenceUsage:  true,
		Long: "strangle-server applies Ansible playbooks from a project of projects " +
			"on a schedule and reports on the results through an HTTP API and web UI.\n\n" +
			"It reads two configuration files: a server file with process-level " +
			"settings and a project file listing the Ansible projects to apply. " +
			"Each project directory must contain its own strangle.yml.\n\n" +
			"Run \"strangle-server serve\" to start the master process, and " +
			"\"strangle-server user\" to create the local UI accounts it logs in with.",
	}

	root.AddCommand(serveCmd())
	root.AddCommand(userCmd())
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
	cmd.Flags().StringVarP(&projectConfigPath, "project-config", "c", "config/project.yml", "path to the project configuration file")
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
	cmd.Flags().StringVarP(&projectConfigPath, "project-config", "c", "config/project.yml", "path to the project configuration file")
	cmd.Flags().StringVar(&sandboxManifestPath, "sandbox", "", "Landlock manifest written by the master (internal use)")
	cmd.Flags().StringVar(&runtimeDir, "runtime-dir", "", "per-project runtime directory for this worker's Ansible plugins and SSH bridge lock (internal use)")
	_ = cmd.MarkFlagRequired("socket")
	_ = cmd.MarkFlagRequired("worker-id")
	return cmd
}

func run(cmd *cobra.Command, args []string) error {
	conf, err := cfg.Load(serverConfigPath, projectConfigPath)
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

	// GORM's SQL statements are logged at a separately configurable level, so
	// query chatter can be quietened (or turned on at debug) while strangle's
	// own logs stay verbose.
	dbQueryLG, err := logging.New(conf.Server.DatabaseLogs.Level)
	if err != nil {
		return err
	}
	defer func() { _ = dbQueryLG.Sync() }()

	// Each subsystem tags its own entries; these component loggers are for
	// the master/worker process-level entries that sit outside them.
	apiLG := logging.WithComponent(lg, logging.ComponentAPI)
	dbLG := logging.WithComponent(lg, logging.ComponentDB)
	managerLG := logging.WithComponent(lg, logging.ComponentWorkerManager)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	// Git-backed projects are cloned into their configured path and pinned
	// to their tracked ref. A failure is reported, not fatal: the project
	// can be synced later through the project hook endpoint.
	collMgr := project_manager.New(conf.Projects, apiLG.Desugar())
	if collMgr.HasGit() {
		if err := collMgr.InitialSync(ctx); err != nil {
			apiLG.Errorw("project sync failed at startup", "error", err)
		}
	}

	// Spawn the worker child processes that actually run the playbooks.
	binPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	workerOpts, err := workerOptions(conf, collMgr.Projects(), lg)
	if err != nil {
		return err
	}
	workdir, err := conf.Server.WorkdirPath(serverConfigPath)
	if err != nil {
		return fmt.Errorf("resolve workdir: %w", err)
	}
	mgr, err := jobmanager.NewManager(ctx, binPath, serverConfigPath, projectConfigPath, conf.Server.Workers, lg, append(workerOpts, jobmanager.WithWorkdir(workdir))...)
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

	storeOpts := []store.OpenOption{store.WithLogger(lg), store.WithQueryLogger(dbQueryLG)}
	// The encryption block holds the symmetric key secret values and SSH
	// private keys are stored with. When set, the store encrypts them at
	// rest; without it they are stored in clear, the legacy behaviour.
	if conf.Server.Encryption.Enabled() {
		c, cerr := cipher.NewFromBase64(conf.Server.Encryption.Key)
		if cerr != nil {
			return fail("failed to parse encryption key: %w", cerr)
		}
		storeOpts = append(storeOpts, store.WithCipher(c))
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	d, err = store.Open(dctx, conf.Server.Database.DSN, storeOpts...)
	cancel()
	if err != nil {
		return fail("failed to open database: %w", err)
	}

	// project.yml (including any git checkout refreshed above) is the
	// source of truth for projects. Replace their database rows at startup
	// so IDs, options and playbooks match the live configuration.
	dctx, cancel = context.WithTimeout(ctx, 15*time.Second)
	err = d.SyncProjects(dctx, collMgr.Projects())
	cancel()
	if err != nil {
		return fail("failed to load projects into database: %w", err)
	}

	// The master keeps its own SSH multi for the host-key approval API. It
	// needs the store because trust decisions now live in the database, so it
	// is built after the database and project sync. The master never dials,
	// hence no signer provider.
	multi, err := ssh.BuildMulti(collMgr.Projects(), nil, d)
	if err != nil {
		return fail("failed to initialize SSH transport: %w", err)
	}
	defer multi.Close()

	var st store.Store = d
	var users auth.UserStore = d.Users()
	var tokens auth.TokenStore = d.Tokens()
	var access auth.ProjectAccess = d.Access()

	apr := ansible_playbook_wrapper.NewAnsible(collMgr.Projects(), mgr, st, lg)

	// Playbook runs flow through a postgres-backed River queue and a River
	// client in this process dispatches them to the worker pool. The
	// scheduler below decides when each individual (project, playbook) pair
	// runs.
	jobQueue, err = jobqueue.Open(ctx, conf.Server.Database.DSN, conf.Server.Workers, func(ctx context.Context, project, playbook string, runID uint64, check bool) error {
		return apr.Trigger(ansible_playbook_wrapper.WithCheck(ansible_playbook_wrapper.WithRunID(ctx, runID), check), project, playbook)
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
	// The optional Vault block configures the Vault (or OpenBao) KV v2
	// backend that vault-type secrets are read from. An absent block leaves
	// the client nil: vault-type secrets then fail to resolve, and the API
	// cannot read or export them.
	var vaultClient *vault.Client
	if conf.Server.Vault.Enabled() {
		vaultClient, err = vault.New(conf.Server.Vault)
		if err != nil {
			return fail("failed to initialize Vault client: %w", err)
		}
	}
	// The optional auth sub-blocks configure role resolution and the
	// LDAP and OAuth2 login backends. Each absent block leaves the
	// corresponding feature off, so the options are only applied when the
	// block is present and valid.
	apiOpts := []api.Option{
		api.WithProjectAccess(access),
		api.WithAuthDisabledIf(conf.Server.AuthDisable),
		api.WithVault(vaultClient),
		api.WithTLS(conf.Server.TLS.CertFile, conf.Server.TLS.KeyFile),
	}
	if conf.Server.Auth.Roles.Enabled() {
		rs, rerr := auth.NewRoleSettings(conf.Server.Auth.Roles.Default, conf.Server.Auth.Roles.Users, conf.Server.Auth.Roles.Groups)
		if rerr != nil {
			return fail("failed to parse role settings: %w", rerr)
		}
		apiOpts = append(apiOpts, api.WithRoles(rs))
	}
	if conf.Server.Auth.LDAP.Enabled() {
		l, lerr := auth.NewLDAPClient(auth.LDAPConfig{
			URL:           conf.Server.Auth.LDAP.URL,
			BaseDN:        conf.Server.Auth.LDAP.BaseDN,
			UserFilter:    conf.Server.Auth.LDAP.UserFilter,
			BindDN:        conf.Server.Auth.LDAP.BindDN,
			BindPassword:  conf.Server.Auth.LDAP.BindPassword,
			GroupBaseDN:   conf.Server.Auth.LDAP.GroupBaseDN,
			GroupUserAttr: conf.Server.Auth.LDAP.GroupUserAttr,
			SkipVerify:    conf.Server.Auth.LDAP.SkipVerify,
		})
		if lerr != nil {
			return fail("failed to initialize LDAP client: %w", lerr)
		}
		apiOpts = append(apiOpts, api.WithLDAPClient(l))
	}
	if conf.Server.Auth.OAuth2.Enabled() {
		o, oerr := auth.NewOAuth2Client(auth.OAuth2Config{
			ClientID:      conf.Server.Auth.OAuth2.ClientID,
			ClientSecret:  conf.Server.Auth.OAuth2.ClientSecret,
			AuthURL:       conf.Server.Auth.OAuth2.AuthURL,
			TokenURL:      conf.Server.Auth.OAuth2.TokenURL,
			UserInfoURL:   conf.Server.Auth.OAuth2.UserInfoURL,
			Scopes:        conf.Server.Auth.OAuth2.Scopes,
			RedirectURL:   conf.Server.Auth.OAuth2.RedirectURL,
			UsernameClaim: conf.Server.Auth.OAuth2.UsernameClaim,
			GroupsClaim:   conf.Server.Auth.OAuth2.GroupsClaim,
			SkipVerify:    conf.Server.Auth.OAuth2.SkipVerify,
		})
		if oerr != nil {
			return fail("failed to initialize OAuth2 client: %w", oerr)
		}
		apiOpts = append(apiOpts, api.WithOAuth2Client(o))
	}
	srv := api.New(conf.Server.ListenAddr, apr, st, multi, enqueue, syncer, users, tokens, conf.Server.Auth.Token, lg,
		apiOpts...)

	done := make(chan struct{})
	go func() {
		sched.Run(ctx)
		close(done)
	}()

	retentionDone := housekeeping.Start(ctx,
		housekeeping.NewRetention(st, conf.Server.Retention, collMgr.Projects, dbLG.Desugar()))
	cleanupDone := housekeeping.Start(ctx,
		housekeeping.NewHostCleanup(st, conf.Server.HostCleanup, collMgr.Projects, dbLG.Desugar()))
	rotationDone := housekeeping.Start(ctx,
		housekeeping.NewRotation(st, conf.Server.Rotation, dbLG.Desugar()))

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
		"projects", apr.ProjectNames(),
	)
	if err := srv.ListenAndServe(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		apiLG.Errorw("server failed", "error", err)
		shutdown(stop, done, retentionDone, cleanupDone, rotationDone, mgr, st, jobQueue, lg)
		return err
	}
	shutdown(stop, done, retentionDone, cleanupDone, rotationDone, mgr, st, jobQueue, lg)
	apiLG.Infow("strangle stopped")
	return nil
}

// workerOptions builds the manager options: workers are always pinned to
// projects, and when sandboxing is enabled a Landlock manifest is applied
// to each worker process.
func workerOptions(conf cfg.Config, projects []cfg.ProjectConfig, lg *zap.Logger) ([]jobmanager.ManagerOption, error) {
	names := make([]string, 0, len(projects))
	for _, t := range projects {
		names = append(names, t.Name)
	}
	opts := []jobmanager.ManagerOption{jobmanager.WithProjects(names)}
	if !conf.Server.Sandbox.Enabled {
		return opts, nil
	}
	if !sandboxing.KernelSupported() {
		logging.WithComponent(lg, logging.ComponentWorkerManager).
			Warnw("Landlock is not supported by this kernel: project sandboxing will not be enforced")
	}
	manifests, err := sandboxing.Build(conf.Server.Sandbox, projects, serverConfigPath, projectConfigPath, conf.Server.Database.DSN)
	if err != nil {
		return nil, fmt.Errorf("build sandbox policies: %w", err)
	}
	return append(opts, jobmanager.WithSandbox(manifests)), nil
}

// scheduleCallbacks returns the job provider and callback for the scheduler.
// The provider reads the live project list on every reconcile: git-backed
// projects gain (or change) their playbooks and schedules only after a sync.
func scheduleCallbacks(collMgr *project_manager.Manager, st store.Store, jobQueue *jobqueue.Client, lg *zap.Logger) (func() []jobqueue.Job, func(context.Context, string, string) error) {
	provider := func() []jobqueue.Job {
		var jobs []jobqueue.Job
		for _, t := range collMgr.Projects() {
			for _, pb := range t.Playbooks {
				jobs = append(jobs, jobqueue.Job{Project: t.Name, Playbook: pb.Name, Schedule: pb.Schedule})
			}
		}
		return jobs
	}
	runScheduled := func(ctx context.Context, project, playbook string) error {
		// A failed SSH connection cannot be fixed by another scheduled run a
		// minute later. Manual triggers bypass this check.
		if !jobQueue.ScheduledRunAllowed(project, playbook) {
			logging.WithComponent(lg, logging.ComponentRiverQueue).Debugw(
				"skipping scheduled run during ssh backoff",
				"project", project, "playbook", playbook)
			return nil
		}
		record := store.RunRecord{Project: project, Playbook: playbook, State: store.RunStateQueued}
		// Link the run to its project row so deleting the project
		// removes the run history. A missing row falls back to CreateRun.
		if id, err := st.ProjectID(ctx, project); err == nil {
			record.ProjectID = &id
		}
		if err := st.CreateRun(ctx, &record); err != nil {
			return err
		}
		jobID, err := jobQueue.EnqueueRun(ctx, project, playbook, record.ID, false)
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

	// A sandboxed worker is pinned to one project. Read and apply its
	// manifest before any SSH manager or embedded interpreter is created,
	// so no sibling project's credentials enter this process.
	var manifest sandboxing.Manifest
	if sandboxManifestPath != "" {
		var err error
		manifest, err = sandboxing.ReadFile(sandboxManifestPath)
		if err != nil {
			return err
		}
		sandboxing.SetEnv(manifest.Env)
	}

	conf, err := cfg.Load(serverConfigPath, projectConfigPath)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if manifest.Project != "" {
		owned := make([]cfg.ProjectConfig, 0, 1)
		for _, t := range conf.Projects {
			if t.Name == manifest.Project {
				owned = append(owned, t)
			}
		}
		if len(owned) != 1 {
			return fmt.Errorf("sandbox manifest names unknown project %q", manifest.Project)
		}
		conf.Projects = owned
	}

	lg, err := logging.New(conf.Server.LogLevel)
	if err != nil {
		return err
	}
	defer func() { _ = lg.Sync() }()

	// The worker's GORM statements (SSH key lookups on every dial) log at the
	// configured database_logs level.
	dbQueryLG, err := logging.New(conf.Server.DatabaseLogs.Level)
	if err != nil {
		return err
	}
	defer func() { _ = dbQueryLG.Sync() }()

	// Every component created inside this process inherits the worker id and
	// pid, so their entries can be matched with the manager's logs even as
	// the slot's process is restarted.
	workerBase := logging.WithWorker(lg, workerID)
	workerQueryLG := logging.WithWorker(dbQueryLG, workerID)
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
	// git-backed projects from disk so its SSH managers match what the
	// master will dispatch. Reload does not touch git.
	collMgr := project_manager.New(conf.Projects, workerBase)
	if err := collMgr.Reload(); err != nil {
		workerLG.Errorw("failed to fully resolve project for worker", "error", err)
	}

	// The worker's managers consult the project's stored private keys on
	// every dial, so the store is opened before the transport is built. The
	// project rows themselves are resolved lazily per dial: the master's
	// startup sync can still be in flight when this process opens.
	keyOpts := []store.OpenOption{store.WithLogger(workerBase), store.WithQueryLogger(workerQueryLG)}
	// The worker reads encrypted secret values and SSH keys from the same
	// store, so it needs the same cipher as the master.
	if conf.Server.Encryption.Enabled() {
		c, cerr := cipher.NewFromBase64(conf.Server.Encryption.Key)
		if cerr != nil {
			return fmt.Errorf("failed to parse encryption key: %w", cerr)
		}
		keyOpts = append(keyOpts, store.WithCipher(c))
	}
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	keyStore, err := store.Open(sctx, conf.Server.Database.DSN, keyOpts...)
	cancel()
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer keyStore.Close()

	// Vault-type secrets are resolved from the configured Vault KV store at
	// run time. The client is nil when the server has no vault block, in
	// which case a vault-type secret is a run error.
	var vaultClient *vault.Client
	if conf.Server.Vault.Enabled() {
		vaultClient, err = vault.New(conf.Server.Vault)
		if err != nil {
			return fmt.Errorf("failed to initialize Vault client: %w", err)
		}
	}

	providers := map[string]ssh.SignerProvider{}
	for _, t := range collMgr.Projects() {
		for _, pb := range t.Playbooks {
			providers[pb.SSHKey()] = ssh.NewStoredKeyProvider(keyStore, t.Name)
		}
	}
	multi, err := ssh.BuildMulti(collMgr.Projects(), providers, keyStore)
	if err != nil {
		return fmt.Errorf("failed to initialize SSH transport: %w", err)
	}
	defer multi.Close()

	// The worker's runtime files (embedded plugins, SSH bridge lock) go to
	// its per-project runtime directory when the master assigned one
	// (always, for pinned workers); the directory is inside the worker's
	// Landlock write set when sandboxed. Without an assignment they fall
	// back to its private scratch directory when sandboxed, otherwise to
	// the configured workdir.
	workdir, err := conf.Server.WorkdirPath(serverConfigPath)
	if err != nil {
		return fmt.Errorf("resolve workdir: %w", err)
	}
	switch {
	case runtimeDir != "":
		workdir = runtimeDir
	case sandboxManifestPath != "":
		if tmp := os.Getenv("TMPDIR"); tmp != "" {
			workdir = tmp
		}
	}
	runner, err := ansible_playbook_wrapper.NewRunner(multi, workdir)
	if err != nil {
		return fmt.Errorf("failed to initialize embedded Python: %w", err)
	}
	defer runner.Close()

	// The worker resolves the values of a run's declared secrets from the
	// store at run time (only the names cross the wire) and writes the
	// per-run secrets file to its private workdir. Vault-type secrets are
	// resolved from the configured Vault KV store at their path; the client
	// is nil when the server has no vault block.
	secretProvider := jobworker.NewStoredSecretProvider(keyStore, vaultClient)
	// The store resolves the stored facts of every project host for runs
	// that opt into external facts (only the flag crosses the wire; the
	// facts themselves stay in this process).
	srv := jobworker.NewRPCServer(jobworker.NewServer(runner, multi, secretProvider, workdir, workerBase).WithExternalFacts(keyStore))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	workerLG.Infow("starting worker", "socket", socketPath)
	return jobworker.Serve(ctx, socketPath, srv, workerBase, 10*time.Second)
}

// shutdown stops the scheduler, drains the job queue (waiting for in-flight
// playbook runs to finish and be recorded), then terminates the workers and
// closes the store in that order: in-progress runs may still be writing to
// the store while they finish, and they run inside the worker processes.
func shutdown(stop context.CancelFunc, done, retentionDone, cleanupDone, rotationDone <-chan struct{}, mgr *jobmanager.Manager, st store.Store, jobQueue *jobqueue.Client, lg *zap.Logger) {
	stop()
	<-done
	<-retentionDone
	<-cleanupDone
	<-rotationDone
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

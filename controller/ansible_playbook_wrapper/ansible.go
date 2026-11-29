// Package ansible_playbook_wrapper runs Ansible playbooks on a schedule and
// records their results: run metadata, per-host recap lines and per-task
// change traces.
package ansible_playbook_wrapper

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap"
)

// Executor runs one playbook and reports its outcome: the ansible-playbook
// exit code, its display output, the structured results recorded by the
// callbacks (per-host recap, per-task results and facts) and an error for
// failures outside the interpreter (setup, transport or a closed worker).
// The master's worker pool implements it; tests can provide their own.
type Executor interface {
	RunPlaybook(ctx context.Context, collection, scope, workingDir string, args ...string) (Result, error)
}

type runIDKey struct{}

// WithRunID attaches the store run ID to a run's context so the applier can
// update the record created when the job was enqueued.
func WithRunID(ctx context.Context, id uint64) context.Context {
	return context.WithValue(ctx, runIDKey{}, id)
}

func runIDFrom(ctx context.Context) uint64 {
	id, _ := ctx.Value(runIDKey{}).(uint64)
	return id
}

type checkKey struct{}

// WithCheck marks one run as a check (dry) run. Scheduled runs never set it;
// API/UI callers can request it per run.
func WithCheck(ctx context.Context, check bool) context.Context {
	return context.WithValue(ctx, checkKey{}, check)
}

func checkFrom(ctx context.Context) bool {
	check, _ := ctx.Value(checkKey{}).(bool)
	return check
}

type limitKey struct{}

// WithLimit attaches an Ansible host pattern to one run. Manual triggers store
// the pattern on the run record; callers that execute a run directly can use
// this helper instead.
func WithLimit(ctx context.Context, limit string) context.Context {
	return context.WithValue(ctx, limitKey{}, limit)
}

func limitFrom(ctx context.Context) string {
	limit, _ := ctx.Value(limitKey{}).(string)
	return limit
}

// Ansible applies playbooks for every configured target by dispatching each
// run to a worker process and records the results in a model.
type Ansible struct {
	mu       sync.RWMutex
	targets  map[string]cfg.TargetConfig
	exec     Executor
	store    store.Store
	logger   *zap.SugaredLogger
	dbLogger *zap.SugaredLogger
}

// NewAnsible returns an Applier for the given targets. Runs are executed by
// the given executor (a pool of worker processes in production).
func NewAnsible(targets []cfg.TargetConfig, exec Executor, st store.Store, logger *zap.Logger) *Ansible {
	a := &Ansible{
		targets:  map[string]cfg.TargetConfig{},
		exec:     exec,
		store:    st,
		logger:   logging.WithComponent(logger, logging.ComponentAnsibleRunner),
		dbLogger: logging.WithComponent(logger, logging.ComponentDB),
	}
	for _, t := range targets {
		a.targets[t.Name] = t
	}
	return a
}

// UpdateTargets updates the configured targets, e.g. after a git sync has
// reloaded a target's strangle.yml.
func (a *Ansible) UpdateTargets(targets []cfg.TargetConfig) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range targets {
		a.targets[t.Name] = t
	}
}

// TargetNames returns the names of all configured targets, sorted.
func (a *Ansible) TargetNames() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	names := make([]string, 0, len(a.targets))
	for name := range a.targets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Target returns the resolved configuration of one target, including its
// organization. The API uses it to expose collections as first-class
// entities under /api/v1/orgs/{org}/collections/{collection}.
func (a *Ansible) Target(name string) (cfg.TargetConfig, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	t, ok := a.targets[name]
	return t, ok
}

// Playbooks returns the names of the configured jobs of one target.
func (a *Ansible) Playbooks(target string) []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	t, ok := a.targets[target]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(t.Playbooks))
	for _, pb := range t.Playbooks {
		names = append(names, pb.Name)
	}
	return names
}

// PlaybookConfigs returns the configured jobs of one target, in order.
func (a *Ansible) PlaybookConfigs(target string) []cfg.PlaybookConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	t, ok := a.targets[target]
	if !ok {
		return nil
	}
	return t.Playbooks
}

// KnownPlaybook reports whether name is one of the target's job names.
func (a *Ansible) KnownPlaybook(target, name string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	t, ok := a.targets[target]
	if !ok {
		return false
	}
	_, found := t.Playbook(name)
	return found
}

// RunCycle runs every playbook of every target, in order, and records the
// results. It returns the first error encountered; playbooks after a failure
// still run.
func (a *Ansible) RunCycle(ctx context.Context) error {
	a.mu.RLock()
	targets := make([]cfg.TargetConfig, 0, len(a.targets))
	for _, t := range a.targets {
		targets = append(targets, t)
	}
	a.mu.RUnlock()
	sort.Slice(targets, func(i, j int) bool { return targets[i].Name < targets[j].Name })

	var firstErr error
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := a.runTarget(ctx, t); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			a.logger.Errorw("target cycle failed", "target", t.Name, "error", err)
		}
	}
	return firstErr
}

// Trigger runs one named job of a target now. It blocks until the run
// finishes. Runs dispatched through different workers may overlap with an
// in-progress cycle.
func (a *Ansible) Trigger(ctx context.Context, target, name string) error {
	a.mu.RLock()
	t, ok := a.targets[target]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown target %q", target)
	}
	pb, ok := t.Playbook(name)
	if !ok {
		return fmt.Errorf("unknown playbook %q for target %q", name, target)
	}
	return a.runTarget(ctx, t, pb)
}

// runTarget runs the given target's playbooks (or just one, when specified)
// and records the results. The target is a snapshot, safe to run without
// holding a.mu. It returns the first error encountered; playbooks after a
// failure still run.
func (a *Ansible) runTarget(ctx context.Context, t cfg.TargetConfig, only ...cfg.PlaybookConfig) error {
	playbooks := t.Playbooks
	if len(only) > 0 {
		playbooks = only
	}

	var targetErr error
	for _, pb := range playbooks {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The worker's bridge carries no scope information, so tell it which
		// SSH manager should serve this job.
		sshScope := ""
		if pb.Options.SSH.Enabled {
			sshScope = pb.SSHKey()
		}
		a.logger.Infow("running playbook",
			"target", t.Name,
			"playbook", pb.Name,
			"file", pb.PlaybookPath(),
		)
		if err := a.runPlaybook(ctx, t, pb, sshScope); err != nil {
			a.logger.Errorw("playbook failed",
				"target", t.Name,
				"playbook", pb.Name,
				"error", err,
			)
			if targetErr == nil {
				targetErr = err
			}
		}
	}
	return targetErr
}

// runPlaybook dispatches one playbook to the worker pool and persists the
// structured results it returns. The display output is stored as-is; it is
// never parsed for recap lines or task outcomes.
func (a *Ansible) runPlaybook(ctx context.Context, target cfg.TargetConfig, pb cfg.PlaybookConfig, sshScope string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	id := runIDFrom(ctx)
	started := time.Now().UTC()
	a.markRunning(ctx, id, started)
	check := checkFrom(ctx)
	limit := limitFrom(ctx)
	if limit == "" {
		limit = a.storedRunLimit(ctx, id)
	}
	result, runErr := a.exec.RunPlaybook(ctx, target.Name, sshScope, pb.WorkingDir, pb.ArgsWithLimit(check, limit)...)
	finished := time.Now().UTC()

	output := result.Output
	if runErr != nil {
		if output != "" {
			output += "\n"
		}
		output += fmt.Sprintf("[strangle] runner error: %v", runErr)
	}

	summaries, tasks := result.Hosts, result.Tasks
	a.logTaskEvents(pb, id, tasks, result.Errors)

	state := store.RunStateCompleted
	canceled := false
	if ctx.Err() != nil {
		state = store.RunStateCancelled
		canceled = true
		output += "\n[strangle] run canceled"
	}

	changedHosts, failedHosts := 0, 0
	hostRuns := make([]store.HostRunRecord, 0, len(summaries))
	for _, s := range summaries {
		status := hostStatus(s)
		switch status {
		case "changed":
			changedHosts++
		case "failed":
			failedHosts++
		}
		hostRuns = append(hostRuns, store.HostRunRecord{
			Target:       pb.TargetName,
			Host:         s.Host,
			Status:       status,
			TaskCounters: s.TaskCounters,
		})
	}

	taskStates := make([]store.TaskStateRecord, 0, len(tasks))
	for _, ts := range tasks {
		taskStates = append(taskStates, store.TaskStateRecord{
			Target:    pb.TargetName,
			Host:      ts.Host,
			Task:      ts.Task,
			Status:    ts.Status,
			LastRunAt: finished,
			LastDiff:  ts.Diff,
			LastError: ts.Error,
		})
	}

	run := store.RunRecord{
		ID:           id,
		Target:       pb.TargetName,
		Playbook:     pb.Name,
		StartedAt:    started,
		FinishedAt:   finished,
		DurationMS:   finished.Sub(started).Milliseconds(),
		ExitCode:     result.ExitCode,
		Success:      !canceled && runErr == nil && result.ExitCode == 0,
		Hosts:        len(summaries),
		ChangedHosts: changedHosts,
		FailedHosts:  failedHosts,
		Output:       output,
		State:        state,
		Canceled:     canceled,
		Check:        check,
		Inventory:    pb.Inventory,
		Logs:         result.Logs,
		Errors:       result.Errors,
	}

	// The run has completed: persist its results even if the context was
	// canceled while it was running (e.g. the process is shutting down).
	if err := a.store.SaveRun(context.WithoutCancel(ctx), store.RunInput{
		Run:   run,
		Hosts: hostRuns,
		Tasks: taskStates,
		Facts: result.Facts,
	}); err != nil {
		a.dbLogger.Errorw("failed to save playbook run",
			"run", id,
			"target", pb.TargetName,
			"playbook", pb.Name,
			"error", err,
		)
		return fmt.Errorf("save run: %w", err)
	}

	a.logger.Infow("playbook recorded",
		"target", pb.TargetName,
		"playbook", pb.Name,
		"exit_code", result.ExitCode,
		"success", run.Success,
		"hosts", run.Hosts,
		"duration_ms", run.DurationMS,
		"playbook_logs", len(result.Logs),
		"playbook_errors", len(result.Errors),
	)

	if runErr != nil {
		return runErr
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("ansible-playbook exited with code %d", result.ExitCode)
	}
	return nil
}

// logTaskEvents emits one structured event per task. Ansible reports one
// result per host/task, so the results are grouped by task and each host keeps
// its own status (with diff/error where relevant) inside the hosts array.
// inventory and playbook_file are absolute paths; `playbook` stays the job
// name. `run` is the store run ID, matching other run logs. Failures
// additionally carry Ansible's play-level error log.
func (a *Ansible) logTaskEvents(pb cfg.PlaybookConfig, runID uint64, tasks []TaskResult, errs []store.PlaybookLog) {
	baseFields := []any{
		"run", runID,
		"target", pb.TargetName,
		"playbook", pb.Name,
		"playbook_file", pb.PlaybookPath(),
		"inventory", pb.InventoryPath(),
	}

	// Preserve the order in which tasks first appeared.
	type taskGroup struct {
		name    string
		results []TaskResult
	}
	groups := make([]taskGroup, 0, len(tasks))
	byName := make(map[string]int, len(tasks))
	for _, ts := range tasks {
		i, ok := byName[ts.Task]
		if !ok {
			i = len(groups)
			byName[ts.Task] = i
			groups = append(groups, taskGroup{name: ts.Task})
		}
		groups[i].results = append(groups[i].results, ts)
	}

	for _, group := range groups {
		hosts := aggregateTaskHosts(group.results)
		fields := append([]any{}, baseFields...)
		fields = append(fields,
			"task", group.name,
			"hosts", hosts,
		)

		failed := false
		for _, h := range hosts {
			if h.Status == "failed" || h.Status == "unreachable" || h.Error != "" {
				failed = true
				break
			}
		}
		if failed && len(errs) > 0 {
			fields = append(fields, "error_logs", playbookLogArray(errs))
		}
		if failed {
			a.logger.Errorw("playbook task applied", fields...)
		} else {
			a.logger.Infow("playbook task applied", fields...)
		}
	}

	// Play-level errors can occur without any host/task result (for example
	// when no hosts remain), so emit them independently as well.
	for _, entry := range errs {
		fields := append([]any{}, baseFields...)
		fields = append(fields,
			"event", entry.Event,
			"message", entry.Message,
		)
		a.logger.Errorw("playbook error log", fields...)
	}
}

// markRunning updates the store record created when the run was enqueued so
// the API can show it as running. A missing record or store error is only
// logged: the run itself still proceeds.
func (a *Ansible) markRunning(ctx context.Context, id uint64, started time.Time) {
	if id == 0 || a.store == nil {
		return
	}
	record, err := a.store.Run(ctx, id)
	if err != nil {
		a.dbLogger.Warnw("run record not found for in-flight run", "run", id, "error", err)
		return
	}
	record.State = store.RunStateRunning
	record.StartedAt = started
	if err := a.store.UpdateRun(ctx, record); err != nil {
		a.dbLogger.Warnw("failed to mark run as running", "run", id, "error", err)
	}
}

// storedRunLimit reads the host pattern saved when a manual run was queued.
// The queue payload intentionally stays small, so the worker looks it up by
// run ID instead of carrying mutable run metadata through River.
func (a *Ansible) storedRunLimit(ctx context.Context, id uint64) string {
	if id == 0 || a.store == nil {
		return ""
	}
	record, err := a.store.Run(ctx, id)
	if err != nil {
		a.dbLogger.Warnw("run record not found for in-flight run", "run", id, "error", err)
		return ""
	}
	return record.Limit
}

// hostStatus reduces a host's per-status counters to a single outcome.
func hostStatus(s HostSummary) string {
	switch {
	case s.Failed > 0:
		return "failed"
	case s.Unreachable > 0:
		return "unreachable"
	case s.Changed > 0:
		return "changed"
	}
	return "ok"
}

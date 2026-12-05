package ansible_playbook_wrapper_test

import (
	"context"
	"errors"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/tests/testutil"
	"slices"
	"strings"
	"testing"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap"
)

func namedTarget(name string, dir string) cfg.ProjectConfig {
	return cfg.ProjectConfig{
		Name: name,
		Playbooks: []cfg.PlaybookConfig{{
			Name:        "site",
			ProjectName: name,
			Playbook:    "site.yml",
			Inventory:   "inventory",
			WorkingDir:  dir,
		}},
	}
}

func TestRunCycleRecordsEveryTarget(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenDB(t, "applier")
	executed := make(chan string, 4)
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.ProjectConfig{namedTarget("zeta", t.TempDir()), namedTarget("alpha", t.TempDir())},
		executorFunc(func(_ context.Context, project, _ string, _ string, _ []string, _ bool, _ ...string) (ansible_playbook_wrapper.Result, error) {
			executed <- project
			return ansible_playbook_wrapper.Result{
				Hosts: []ansible_playbook_wrapper.HostSummary{{
					Host: "web1", TaskCounters: store.TaskCounters{Ok: 1},
				}},
			}, nil
		}),
		st, zap.NewNop(),
	)

	if err := apr.RunCycle(ctx); err != nil {
		t.Fatalf("RunCycle() error: %v", err)
	}
	if got := []string{<-executed, <-executed}; !slices.Equal(got, []string{"alpha", "zeta"}) {
		t.Errorf("execution order = %v, want sorted project names", got)
	}
	runs, err := st.ListRuns(ctx, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("ListRuns() = %v, %v; want two runs", runs, err)
	}
	projects := []string{runs[0].Project, runs[1].Project}
	if !slices.Contains(projects, "alpha") || !slices.Contains(projects, "zeta") {
		t.Errorf("recorded projects = %v", projects)
	}
}

func TestInFlightRunStateAndRunnerError(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenDB(t, "applier")
	id := uint64(42)
	if err := st.SaveRun(ctx, store.RunInput{Run: store.RunRecord{
		ID: id, Project: "prod", Playbook: "site", State: store.RunStateQueued,
	}}); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	var stateDuringRun string
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.ProjectConfig{namedTarget("prod", t.TempDir())},
		executorFunc(func(ctx context.Context, _, _, _ string, _ []string, _ bool, _ ...string) (ansible_playbook_wrapper.Result, error) {
			record, err := st.Run(ctx, id)
			if err != nil {
				t.Fatalf("read in-flight run: %v", err)
			}
			stateDuringRun = record.State
			return ansible_playbook_wrapper.Result{ExitCode: 3},
				errors.New("worker socket closed")
		}),
		st, zap.NewNop(),
	)
	err := apr.Trigger(ansible_playbook_wrapper.WithRunID(ctx, id), "prod", "site")
	if err == nil || !strings.Contains(err.Error(), "worker socket closed") {
		t.Fatalf("Trigger() error = %v, want the runner error", err)
	}
	if stateDuringRun != store.RunStateRunning {
		t.Errorf("state during run = %q, want %q", stateDuringRun, store.RunStateRunning)
	}

	run, err := st.Run(ctx, id)
	if err != nil {
		t.Fatalf("Run(%d) error: %v", id, err)
	}
	runs, _ := st.ListRuns(ctx, 10)
	if len(runs) != 1 || runs[0].ID != id {
		t.Errorf("runs = %v, want the pre-created run ID to be reused", runs)
	}
	if run.State != store.RunStateCompleted || run.Success || run.ExitCode != 3 {
		t.Errorf("recorded run = %+v, want a completed failed run", run)
	}
}

func TestCancellationIsRecorded(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenDB(t, "applier")
	id := uint64(7)
	if err := st.SaveRun(ctx, store.RunInput{Run: store.RunRecord{
		ID: id, Project: "prod", Playbook: "site", State: store.RunStateQueued,
	}}); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	runCtx, cancel := context.WithCancel(ansible_playbook_wrapper.WithRunID(ctx, id))
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.ProjectConfig{namedTarget("prod", t.TempDir())},
		executorFunc(func(context.Context, string, string, string, []string, bool, ...string) (ansible_playbook_wrapper.Result, error) {
			cancel()
			return ansible_playbook_wrapper.Result{}, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(runCtx, "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}
	run, err := st.Run(ctx, id)
	if err != nil {
		t.Fatalf("Run(%d) error: %v", id, err)
	}
	if !run.Canceled || run.State != store.RunStateCancelled || run.Success {
		t.Errorf("recorded run = %+v, want a cancelled, unsuccessful run", run)
	}
}

func TestHostsComeOnlyFromResults(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenDB(t, "applier")
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.ProjectConfig{namedTarget("prod", t.TempDir())},
		executorFunc(func(context.Context, string, string, string, []string, bool, ...string) (ansible_playbook_wrapper.Result, error) {
			return ansible_playbook_wrapper.Result{
				Hosts: []ansible_playbook_wrapper.HostSummary{
					{Host: "web1", TaskCounters: store.TaskCounters{Ok: 1}},
					{Host: "db1", TaskCounters: store.TaskCounters{Ok: 1, Changed: 1}},
				},
			}, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(ctx, "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}

	// Only reported hosts exist; web2 never ran, so it has no row.
	hosts, err := st.ListHosts(ctx)
	if err != nil || len(hosts) != 2 {
		t.Fatalf("ListHosts() = %v, %v; want the two reported hosts", hosts, err)
	}
	byName := map[string]store.HostRecord{}
	for _, h := range hosts {
		byName[h.Name] = h
	}
	if web1 := byName["web1"]; web1.LastStatus != "ok" {
		t.Errorf("web1 = %+v, want status ok", web1)
	}
	if db1 := byName["db1"]; db1.LastStatus != "changed" {
		t.Errorf("db1 = %+v, want status changed", db1)
	}
	if _, ok := byName["web2"]; ok {
		t.Error("web2 was never in the recap, want no host row")
	}
}

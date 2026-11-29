package ansible_playbook_wrapper_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

type executorFunc func(ctx context.Context, collection, scope, workingDir string, args ...string) (ansible_playbook_wrapper.Result, error)

func (f executorFunc) RunPlaybook(ctx context.Context, collection, scope, workingDir string, args ...string) (ansible_playbook_wrapper.Result, error) {
	return f(ctx, collection, scope, workingDir, args...)
}

func testTarget(dir string) cfg.TargetConfig {
	return cfg.TargetConfig{
		Name:       "prod",
		Org:        "lab",
		WorkingDir: dir,
		Playbooks: []cfg.PlaybookConfig{{
			Name:       "site",
			TargetName: "prod",
			Playbook:   "site.yml",
			Inventory:  "inventory",
			WorkingDir: dir,
		}},
	}
}

func TestCheckModeRun(t *testing.T) {
	st := testutil.OpenDB(t, "applier")
	var gotArgs []string
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(t.TempDir())},
		executorFunc(func(_ context.Context, _, _, _ string, args ...string) (ansible_playbook_wrapper.Result, error) {
			gotArgs = args
			return ansible_playbook_wrapper.Result{Output: "PLAY [all] ***"}, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(ansible_playbook_wrapper.WithCheck(context.Background(), true), "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}
	if !slices.Contains(gotArgs, "--check") {
		t.Fatalf("executor args = %v, want --check", gotArgs)
	}
	runs, err := st.ListRuns(context.Background(), 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns() = %v, %v", runs, err)
	}
	if !runs[0].Check {
		t.Fatal("recorded run is not marked as a check run")
	}
}

func TestTaskResultsAreKeptForEveryRun(t *testing.T) {
	result := ansible_playbook_wrapper.Result{
		Output: "TASK [Install nginx] *******\nchanged: [web1]",
		Hosts: []ansible_playbook_wrapper.HostSummary{{
			Host:         "web1",
			TaskCounters: store.TaskCounters{Changed: 1},
		}},
		Tasks: []ansible_playbook_wrapper.TaskResult{{
			Task:   "Install nginx",
			Host:   "web1",
			Status: "changed",
			Diff:   "--- before\n+++ after\n@@ -1 +1 @@\n-old\n+new",
		}},
	}
	st := testutil.OpenDB(t, "applier")
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(t.TempDir())},
		executorFunc(func(context.Context, string, string, string, ...string) (ansible_playbook_wrapper.Result, error) {
			return result, nil
		}),
		st, zap.NewNop(),
	)
	for range 2 {
		if err := apr.Trigger(context.Background(), "prod", "site"); err != nil {
			t.Fatalf("Trigger() error: %v", err)
		}
	}

	runs, err := st.ListRuns(context.Background(), 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("ListRuns() = %v, %v", runs, err)
	}
	for _, run := range runs {
		tasks, err := st.RunTasks(context.Background(), run.ID)
		if err != nil || len(tasks) != 1 {
			t.Fatalf("RunTasks(%d) = %v, %v; want one task result", run.ID, tasks, err)
		}
		if tasks[0].Task != "Install nginx" || tasks[0].Host != "web1" ||
			tasks[0].Status != "changed" || !strings.Contains(tasks[0].Diff, "+new") ||
			tasks[0].RunID != run.ID {
			t.Errorf("RunTasks(%d)[0] = %+v", run.ID, tasks[0])
		}
	}
}

func TestPlaybookLogsAndErrorsAreSaved(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenDB(t, "applier-playbook-log")
	id := uint64(23)
	if err := st.SaveRun(ctx, store.RunInput{Run: store.RunRecord{
		ID: id, State: store.RunStateQueued,
	}}); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	logs := []store.PlaybookLog{
		{Event: "play_start", Message: "Bootstrap hosts"},
		{Event: "warning", Message: "deprecated module"},
	}
	errs := []store.PlaybookLog{{Event: "error", Message: "Task failed: boom"}}
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(t.TempDir())},
		executorFunc(func(context.Context, string, string, string, ...string) (ansible_playbook_wrapper.Result, error) {
			return ansible_playbook_wrapper.Result{Logs: logs, Errors: errs}, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(ansible_playbook_wrapper.WithRunID(ctx, id), "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}
	run, err := st.Run(ctx, id)
	if err != nil {
		t.Fatalf("Run(%d) error: %v", id, err)
	}
	if !slices.Equal(run.Logs, logs) {
		t.Errorf("run.Logs = %+v, want %+v", run.Logs, logs)
	}
	if !slices.Equal(run.Errors, errs) {
		t.Errorf("run.Errors = %+v, want %+v", run.Errors, errs)
	}
}

func TestFactsAreSavedAndRefreshed(t *testing.T) {
	result := ansible_playbook_wrapper.Result{
		Facts: map[string]json.RawMessage{"web1": []byte(`{"ansible_hostname":"web1"}`)},
		Hosts: []ansible_playbook_wrapper.HostSummary{{
			Host:         "web1",
			TaskCounters: store.TaskCounters{Ok: 1},
		}},
	}
	st := testutil.OpenDB(t, "applier")
	facts := result.Facts
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(t.TempDir())},
		executorFunc(func(context.Context, string, string, string, ...string) (ansible_playbook_wrapper.Result, error) {
			return result, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(context.Background(), "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}

	hostFact := func() json.RawMessage {
		t.Helper()
		hosts, err := st.ListHosts(context.Background())
		if err != nil || len(hosts) != 1 {
			t.Fatalf("ListHosts() = %v, %v", hosts, err)
		}
		return hosts[0].Facts
	}
	testutil.AssertJSONEqual(t, hostFact(), facts["web1"])

	// A later run without facts must not erase the last known blob.
	apr = ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(t.TempDir())},
		executorFunc(func(context.Context, string, string, string, ...string) (ansible_playbook_wrapper.Result, error) {
			return ansible_playbook_wrapper.Result{}, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(context.Background(), "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}
	testutil.AssertJSONEqual(t, hostFact(), facts["web1"])
}

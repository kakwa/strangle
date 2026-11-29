package ansible_playbook_wrapper_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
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

func TestHostLimitFromQueuedRunIsPassedToAnsible(t *testing.T) {
	st := testutil.OpenDB(t, "applier-host-limit")
	ctx := context.Background()
	record := store.RunRecord{
		Target: "prod", Playbook: "site", Comment: "one host", Limit: "web1",
	}
	if err := st.CreateRun(ctx, &record); err != nil {
		t.Fatalf("CreateRun(): %v", err)
	}
	var gotArgs []string
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(t.TempDir())},
		executorFunc(func(_ context.Context, _, _, _ string, args ...string) (ansible_playbook_wrapper.Result, error) {
			gotArgs = args
			return ansible_playbook_wrapper.Result{}, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(ansible_playbook_wrapper.WithRunID(ctx, record.ID), "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}
	if !slices.Contains(gotArgs, "--limit") ||
		!slices.Contains(gotArgs, "web1") {
		t.Fatalf("executor args = %v, want --limit web1", gotArgs)
	}
	run, err := st.Run(ctx, record.ID)
	if err != nil {
		t.Fatalf("Run(%d): %v", record.ID, err)
	}
	if run.Comment != "one host" || run.Limit != "web1" {
		t.Errorf("run = %+v, want the queued comment and host limit preserved", run)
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

func TestTaskApplicationEventsAreLogged(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	st := testutil.OpenDB(t, "applier-task-log")
	dir := t.TempDir()
	result := ansible_playbook_wrapper.Result{
		Hosts: []ansible_playbook_wrapper.HostSummary{
			{Host: "web1", TaskCounters: store.TaskCounters{Ok: 1}},
			{Host: "web2", TaskCounters: store.TaskCounters{Failed: 1}},
		},
		Tasks: []ansible_playbook_wrapper.TaskResult{
			// Ansible records one result per loop item; these must collapse
			// into one host entry per task in the log.
			{Task: "Ensure nginx", Host: "web1", Status: "skipped"},
			{Task: "Ensure nginx", Host: "web1", Status: "ok"},
			{Task: "Ensure nginx", Host: "web2", Status: "skipped"},
			{Task: "Ensure nginx", Host: "web2", Status: "changed", Diff: "+ version"},
			{Task: "Write config", Host: "web2", Status: "failed", Error: "boom"},
		},
		Errors: []store.PlaybookLog{{Event: "error", Message: "Task failed: boom"}},
	}
	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.TargetConfig{testTarget(dir)},
		executorFunc(func(context.Context, string, string, string, ...string) (ansible_playbook_wrapper.Result, error) {
			return result, nil
		}),
		st, zap.New(core),
	)
	if err := apr.Trigger(ansible_playbook_wrapper.WithRunID(context.Background(), 42), "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}

	wantInventory := filepath.Join(dir, "inventory")
	wantPlaybookFile := filepath.Join(dir, "site.yml")
	entries := logs.FilterMessage("playbook task applied").All()
	if len(entries) != 2 {
		t.Fatalf("got %d task events, want 2 (one per task)", len(entries))
	}
	type wantHost struct {
		host   string
		status string
		diff   string
		err    string
		items  int
	}
	wants := []struct {
		task    string
		hosts   []wantHost
		wantErr bool
	}{
		{
			task: "Ensure nginx",
			hosts: []wantHost{
				{host: "web1", status: "ok", items: 2},
				{host: "web2", status: "changed", diff: "+ version", items: 2},
			},
		},
		{
			task:    "Write config",
			hosts:   []wantHost{{host: "web2", status: "failed", err: "boom"}},
			wantErr: true,
		},
	}
	for i, want := range wants {
		entry := entries[i]
		fields := entry.ContextMap()
		if got := fields["run"]; got != uint64(42) {
			t.Errorf("task event %d: run = %v, want 42", i, got)
		}
		if got := fields[logging.ComponentKey]; got != logging.ComponentAnsibleRunner {
			t.Errorf("task event %d: component = %v, want %q", i, got, logging.ComponentAnsibleRunner)
		}
		if got := fields["playbook"]; got != "site" {
			t.Errorf("task event %d: playbook = %v, want site", i, got)
		}
		if got := fields["playbook_file"]; got != wantPlaybookFile {
			t.Errorf("task event %d: playbook_file = %v, want %q", i, got, wantPlaybookFile)
		}
		if got := fields["inventory"]; got != wantInventory {
			t.Errorf("task event %d: inventory = %v, want %q", i, got, wantInventory)
		}
		if !filepath.IsAbs(wantInventory) || !filepath.IsAbs(wantPlaybookFile) {
			t.Fatalf("test setup: expected absolute paths, got %q and %q", wantInventory, wantPlaybookFile)
		}
		if got := fields["task"]; got != want.task {
			t.Errorf("task event %d: task = %v, want %q", i, got, want.task)
		}
		if _, ok := fields["host"]; ok {
			t.Errorf("task event %d: unexpected top-level host field", i)
		}
		if _, ok := fields["status"]; ok {
			t.Errorf("task event %d: unexpected top-level status field", i)
		}

		hosts, ok := fields["hosts"].([]interface{})
		if !ok || len(hosts) != len(want.hosts) {
			t.Fatalf("task event %d: hosts = %v, want %d host objects", i, fields["hosts"], len(want.hosts))
		}
		for j, raw := range hosts {
			host, ok := raw.(map[string]interface{})
			if !ok {
				t.Fatalf("task event %d: host %d = %v, want an object", i, j, raw)
			}
			expected := want.hosts[j]
			if got := host["host"]; got != expected.host {
				t.Errorf("task event %d: host %d = %v, want %q", i, j, got, expected.host)
			}
			if got := host["status"]; got != expected.status {
				t.Errorf("task event %d: status for %s = %v, want %q", i, expected.host, got, expected.status)
			}
			if expected.diff != "" && host["diff"] != expected.diff {
				t.Errorf("task event %d: diff for %s = %v, want %q", i, expected.host, host["diff"], expected.diff)
			}
			if expected.err != "" && host["error"] != expected.err {
				t.Errorf("task event %d: error for %s = %v, want %q", i, expected.host, host["error"], expected.err)
			}
			if expected.items > 1 {
				if got := host["items"]; got != expected.items {
					t.Errorf("task event %d: items for %s = %v, want %d", i, expected.host, got, expected.items)
				}
			} else if _, ok := host["items"]; ok {
				t.Errorf("task event %d: unexpected items count for %s", i, expected.host)
			}
		}

		if want.wantErr {
			if entry.Level != zap.ErrorLevel {
				t.Errorf("failed task event level = %v, want error", entry.Level)
			}
			if _, ok := fields["error_logs"]; !ok {
				t.Error("failed task event has no error_logs field")
			}
		} else if entry.Level != zap.InfoLevel {
			t.Errorf("successful task event level = %v, want info", entry.Level)
		}
	}

	errEntries := logs.FilterMessage("playbook error log").All()
	if len(errEntries) != 1 {
		t.Fatalf("got %d playbook error log entries, want 1", len(errEntries))
	}
	if got := errEntries[0].ContextMap()["message"]; got != "Task failed: boom" {
		t.Errorf("playbook error log message = %v, want %q", got, "Task failed: boom")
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

package ansible_playbook_wrapper

import (
	"encoding/json"
	"os"
	"reflect"
	"runtime"
	"testing"

	cpy "go.nhat.io/cpy/v3"

	"github.com/kakwa/strangle/model"
)

// Each test acquires the GIL with PyGILState_Ensure, so it may run on a
// different OS thread from the one that initialized the interpreter.
func TestMain(m *testing.M) {
	runtime.LockOSThread()
	cpy.Py_InitializeEx(false)
	if rc := cpy.PyRun_SimpleString(setupScript); rc != 0 {
		_, _ = os.Stderr.WriteString(pythonError("python setup").Error() + "\n")
		cpy.Py_Finalize()
		os.Exit(1)
	}
	// Release the GIL held by the initializing thread so the tests can take it.
	tstate := cpy.PyEval_SaveThread()
	code := m.Run()
	cpy.PyEval_RestoreThread(tstate)
	cpy.Py_Finalize()
	os.Exit(code)
}

func acquirePython(t *testing.T) {
	t.Helper()
	state := cpy.PyGILState_Ensure()
	t.Cleanup(func() { cpy.PyGILState_Release(state) })
}

func runPython(t *testing.T, script string) {
	t.Helper()
	if rc := cpy.PyRun_SimpleString(script); rc != 0 {
		t.Fatal(pythonError("python script"))
	}
}

func TestReadResultsMapsPythonObjects(t *testing.T) {
	acquirePython(t)
	runPython(t, `
import sys
m = sys.modules['strangle_results_store']
m.results = [
    {'task': 'Say hello', 'host': 'web1', 'status': 'ok', 'diff': '', 'error': ''},
    {'task': 'Write marker', 'host': 'web1', 'status': 'changed',
     'diff': '--- before\n+++ after\n+new', 'error': ''},
    {'task': 'Fail on purpose', 'host': 'web2', 'status': 'failed',
     'diff': '', 'error': 'boom'},
]
m.summary = [
    {'host': 'web1', 'ok': 1, 'changed': 1, 'unreachable': 0,
     'failed': 0, 'skipped': 0, 'rescued': 0, 'ignored': 0},
    {'host': 'web2', 'ok': 0, 'changed': 0, 'unreachable': 0,
     'failed': 1, 'skipped': 0, 'rescued': 0, 'ignored': 0},
]
m.logs = [
    {'event': 'play_start', 'message': 'Bootstrap hosts'},
    {'event': 'warning', 'message': 'deprecated module'},
]
m.errors = [
    {'event': 'error', 'message': 'Task failed: boom'},
]
`)

	hosts, tasks, logs, errs := readResults()
	wantHosts := []HostSummary{
		{Host: "web1", TaskCounters: store.TaskCounters{Ok: 1, Changed: 1}},
		{Host: "web2", TaskCounters: store.TaskCounters{Failed: 1}},
	}
	if !reflect.DeepEqual(hosts, wantHosts) {
		t.Errorf("hosts = %+v, want %+v", hosts, wantHosts)
	}
	wantTasks := []TaskResult{
		{Task: "Say hello", Host: "web1", Status: "ok"},
		{Task: "Write marker", Host: "web1", Status: "changed", Diff: "--- before\n+++ after\n+new"},
		{Task: "Fail on purpose", Host: "web2", Status: "failed", Error: "boom"},
	}
	if !reflect.DeepEqual(tasks, wantTasks) {
		t.Errorf("tasks = %+v, want %+v", tasks, wantTasks)
	}
	wantLogs := []store.PlaybookLog{
		{Event: "play_start", Message: "Bootstrap hosts"},
		{Event: "warning", Message: "deprecated module"},
	}
	if !reflect.DeepEqual(logs, wantLogs) {
		t.Errorf("logs = %+v, want %+v", logs, wantLogs)
	}
	wantErrs := []store.PlaybookLog{{Event: "error", Message: "Task failed: boom"}}
	if !reflect.DeepEqual(errs, wantErrs) {
		t.Errorf("errors = %+v, want %+v", errs, wantErrs)
	}
	if got := hostStatus(hosts[0]); got != "changed" {
		t.Errorf("hostStatus(web1) = %q, want changed", got)
	}
	if got := hostStatus(hosts[1]); got != "failed" {
		t.Errorf("hostStatus(web2) = %q, want failed", got)
	}
}

func TestReadResultsEmpty(t *testing.T) {
	acquirePython(t)
	runPython(t, `
import sys
m = sys.modules['strangle_results_store']
m.results = []
m.summary = []
m.logs = []
m.errors = []
`)
	hosts, tasks, logs, errs := readResults()
	if len(hosts) != 0 || len(tasks) != 0 || len(logs) != 0 || len(errs) != 0 {
		t.Errorf("results = (%v, %v, %v, %v), want no hosts, tasks, logs or errors", hosts, tasks, logs, errs)
	}
}

func TestReadFactsMapsPythonObjects(t *testing.T) {
	acquirePython(t)
	runPython(t, `
import sys
class Custom:
    def __str__(self):
        return 'custom-value'
m = sys.modules['strangle_facts_store']
m.facts = {
    'web1': {
        'hostname': 'web1',
        'uptime': 42,
        'ratio': 1.5,
        'ready': True,
        'missing': None,
        'interfaces': ['eth0', 'lo'],
        'nested': {'address': '10.0.0.1'},
        'weird': Custom(),
    },
}
`)

	facts := readFacts()
	raw, ok := facts["web1"]
	if !ok {
		t.Fatalf("facts = %v, want web1", facts)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal facts: %v", err)
	}
	want := map[string]any{
		"hostname":   "web1",
		"uptime":     float64(42),
		"ratio":      1.5,
		"ready":      true,
		"missing":    nil,
		"interfaces": []any{"eth0", "lo"},
		"nested":     map[string]any{"address": "10.0.0.1"},
		"weird":      "custom-value",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("facts = %v, want %v", got, want)
	}
}

func TestReadFactsMissingAttribute(t *testing.T) {
	acquirePython(t)
	runPython(t, `
import sys
sys.modules['strangle_facts_store'].facts = None
`)
	if facts := readFacts(); len(facts) != 0 {
		t.Errorf("facts = %v, want none", facts)
	}
}

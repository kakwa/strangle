package jobmanager

import (
	"context"
	"errors"
	"fmt"
	"net/rpc"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/common/sandboxing"
	"github.com/kakwa/strangle/controller/jobworker"
	"github.com/kakwa/strangle/model"
)

// TestMain lets the test binary double as the fake worker process: the
// manager spawns "binPath worker --socket ...", so the tests pass the test
// binary itself as binPath and intercept the "worker" argument here.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "worker" {
		os.Exit(runFakeWorker(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// runFakeWorker serves the worker JSON-RPC API on the given socket. It runs
// until SIGTERM, or for FAKE_WORKER_LIFETIME when set (crash-loop tests).
// With FAKE_WORKER_HUNG no service is registered, so Ping fails while the
// socket stays open (a hung worker).
func runFakeWorker(args []string) int {
	var socket string
	var workerID int
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			continue
		}
		switch args[i] {
		case "--socket":
			socket = args[i+1]
		case "--worker-id":
			workerID, _ = strconv.Atoi(args[i+1])
		}
	}
	if socket == "" {
		return 1
	}
	defer os.Remove(socket)
	// Record what the manager told this process about itself, so the parent
	// can check that slot ids and pids line up across the process boundary.
	info := fmt.Sprintf("%d %d\n", workerID, os.Getpid())
	if err := os.WriteFile(socket+".info", []byte(info), 0o600); err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}

	srv := rpc.NewServer()
	if os.Getenv("FAKE_WORKER_HUNG") == "" {
		srv = jobworker.NewRPCServer(fakeHandler{})
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
		var lifetime <-chan time.Time
		if v := os.Getenv("FAKE_WORKER_LIFETIME"); v != "" {
			d, err := time.ParseDuration(v)
			if err == nil {
				lifetime = time.After(d)
			}
		}
		select {
		case <-sig:
		case <-lifetime:
		}
		cancel()
		close(done)
	}()

	if err := jobworker.Serve(ctx, socket, srv, zap.NewNop(), 0); err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	<-done
	return 0
}

// fakeHandler answers Worker.RunPlaybook with a canned result.
type fakeHandler struct{}

func (fakeHandler) RunPlaybook(RunArgs) RunReply {
	return RunReply{
		Hosts: []HostCounters{{Host: "web1", TaskCounters: store.TaskCounters{Ok: 1}}},
		Tasks: []TaskOutcome{{Task: "Say hello", Host: "web1", Status: "ok"}},
	}
}

// newFakeManager starts a manager whose workers are fake (this test binary).
// env sets environment variables for the worker child processes.
func newFakeManager(t *testing.T, n int, env map[string]string) *Manager {
	t.Helper()
	for k, v := range env {
		t.Setenv(k, v)
	}
	m, err := NewManager(context.Background(), os.Args[0], "/dev/null", "/dev/null", n, zap.NewNop(),
		WithWorkdir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop() })
	return m
}

// withFastSupervision shortens the supervision intervals for the duration of
// the test.
func withFastSupervision(t *testing.T) {
	t.Helper()
	oldHealth := healthInterval
	oldBase := restartBackoffBase
	oldMax := maxConsecutiveFailures
	oldReset := failureReset
	healthInterval = 100 * time.Millisecond
	restartBackoffBase = 10 * time.Millisecond
	maxConsecutiveFailures = 3
	failureReset = time.Minute
	t.Cleanup(func() {
		healthInterval = oldHealth
		restartBackoffBase = oldBase
		maxConsecutiveFailures = oldMax
		failureReset = oldReset
	})
}

// waitFor polls f until it is true or the timeout elapses.
func waitFor(t *testing.T, what string, f func() bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// pidOf returns the PID of the manager's single worker.
func pidOf(t *testing.T, m *Manager) int {
	t.Helper()
	for _, st := range m.WorkerStatuses(context.Background()) {
		return st.PID
	}
	t.Fatal("no worker slot found")
	return 0
}

func TestSlotWorkerLog(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	(&slot{id: 4}).workerLog(zap.New(core).Sugar()).Infow("entry")

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if got := entries[0].ContextMap()[logging.WorkerIDKey]; got != int64(4) {
		t.Errorf("%s = %v, want 4", logging.WorkerIDKey, got)
	}
}

func TestRestartDelay(t *testing.T) {
	oldBase, oldMax := restartBackoffBase, restartBackoffMax
	restartBackoffBase, restartBackoffMax = 100*time.Millisecond, 1*time.Second
	defer func() { restartBackoffBase, restartBackoffMax = oldBase, oldMax }()

	cases := []struct {
		fails int
		want  time.Duration
	}{
		{0, 0},
		{1, 100 * time.Millisecond},
		{2, 200 * time.Millisecond},
		{3, 400 * time.Millisecond},
		{4, 800 * time.Millisecond},
		{5, 1 * time.Second}, // capped
		{10, 1 * time.Second},
	}
	for _, tc := range cases {
		if got := restartDelay(tc.fails); got != tc.want {
			t.Errorf("restartDelay(%d) = %v, want %v", tc.fails, got, tc.want)
		}
	}
}

func TestNewManager(t *testing.T) {
	m := newFakeManager(t, 2, nil)
	ctx := context.Background()

	sts := m.WorkerStatuses(ctx)
	if len(sts) != 2 {
		t.Fatalf("workers = %d, want 2", len(sts))
	}
	for _, st := range sts {
		if st.PID == 0 {
			t.Errorf("worker %d: pid = 0, want a live process", st.ID)
		}
		if !st.Alive {
			t.Errorf("worker %d: alive = false, want true", st.ID)
		}
		if st.Socket == "" {
			t.Errorf("worker %d: empty socket path", st.ID)
			continue
		}
		data, err := os.ReadFile(st.Socket + ".info")
		if err != nil {
			t.Errorf("worker %d: read worker info: %v", st.ID, err)
			continue
		}
		var id, pid int
		if _, err := fmt.Sscanf(string(data), "%d %d", &id, &pid); err != nil {
			t.Errorf("worker %d: parse worker info %q: %v", st.ID, data, err)
			continue
		}
		if id != st.ID {
			t.Errorf("worker id passed to child = %d, want %d", id, st.ID)
		}
		if pid != st.PID {
			t.Errorf("worker pid in child = %d, want %d", pid, st.PID)
		}
	}

	if _, err := os.Stat(m.dir); err != nil {
		t.Errorf("socket dir %q: %v", m.dir, err)
	}
}

func TestNewManagerSpawnFailure(t *testing.T) {
	_, err := NewManager(context.Background(), "/nonexistent/strangle", "/dev/null", "/dev/null", 1, zap.NewNop(),
		WithWorkdir(t.TempDir()))
	if err == nil {
		t.Fatal("NewManager() error = nil, want an error")
	}
}

func TestManagerRunPlaybook(t *testing.T) {
	m := newFakeManager(t, 2, nil)
	ctx := context.Background()

	for i := 0; i < 4; i++ {
		result, err := m.RunPlaybook(ctx, "", "", ".", nil, false, "-m", "debug")
		if err != nil {
			t.Fatalf("RunPlaybook() error: %v", err)
		}
		if result.ExitCode != 0 {
			t.Errorf("RunPlaybook() exit code = %d, want 0", result.ExitCode)
		}
		if len(result.Hosts) != 1 || result.Hosts[0].Host != "web1" || result.Hosts[0].Ok != 1 {
			t.Errorf("RunPlaybook() hosts = %+v, want web1 with ok=1", result.Hosts)
		}
		if len(result.Tasks) != 1 || result.Tasks[0].Status != "ok" {
			t.Errorf("RunPlaybook() tasks = %+v, want one ok task", result.Tasks)
		}
	}

	// No run is in flight anymore.
	for _, st := range m.WorkerStatuses(ctx) {
		if st.Jobs != 0 {
			t.Errorf("worker %d: jobs = %d, want 0", st.ID, st.Jobs)
		}
	}
}

func TestManagerRoutesSandboxedRunsByProject(t *testing.T) {
	manifests := map[string]sandboxing.Manifest{
		"home": {Project: "home"},
		"edge": {Project: "edge"},
	}
	m, err := NewManager(context.Background(), os.Args[0], "/dev/null", "/dev/null", 1, zap.NewNop(),
		WithWorkdir(t.TempDir()),
		WithSandbox(manifests))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop() })
	ctx := context.Background()

	statuses := m.WorkerStatuses(ctx)
	if len(statuses) != 2 {
		t.Fatalf("worker slots = %d, want one per project", len(statuses))
	}
	seen := map[string]bool{}
	for _, st := range statuses {
		seen[st.Project] = true
		if st.Socket == "" {
			t.Error("sandboxed worker has no socket")
		}
	}
	if !seen["home"] || !seen["edge"] {
		t.Errorf("projects = %v, want home and edge", seen)
	}

	for _, coll := range []string{"home", "edge"} {
		if _, err := m.RunPlaybook(ctx, coll, "", ".", nil, false, "-m", "debug"); err != nil {
			t.Errorf("RunPlaybook(%q) error: %v", coll, err)
		}
	}
	if _, err := m.RunPlaybook(ctx, "unknown", "", ".", nil, false, "-m", "debug"); err == nil {
		t.Error("RunPlaybook(unknown) error = nil, want an error")
	}
}

func TestManagerRunPlaybookAfterStop(t *testing.T) {
	m := newFakeManager(t, 1, nil)
	_ = m.Stop()

	_, err := m.RunPlaybook(context.Background(), "", "", ".", nil, false, "-m", "debug")
	if err == nil || err.Error() != "no workers available" {
		t.Errorf("RunPlaybook() error = %v, want \"no workers available\"", err)
	}
}

func TestManagerRestartsDeadWorker(t *testing.T) {
	withFastSupervision(t)
	m := newFakeManager(t, 1, nil)
	ctx := context.Background()

	orig := pidOf(t, m)
	_ = syscall.Kill(orig, syscall.SIGKILL)

	waitFor(t, "worker to be restarted", func() bool {
		pid := pidOf(t, m)
		return pid != 0 && pid != orig
	}, 15*time.Second)

	st := m.WorkerStatuses(ctx)[0]
	if st.Restarts != 1 {
		t.Errorf("restarts = %d, want 1", st.Restarts)
	}
	if !st.Alive {
		t.Errorf("restarted worker: alive = false, want true")
	}
}

func TestManagerKillsUnresponsiveWorker(t *testing.T) {
	withFastSupervision(t)
	m := newFakeManager(t, 1, map[string]string{"FAKE_WORKER_HUNG": "1"})
	ctx := context.Background()

	orig := pidOf(t, m)
	st := m.WorkerStatuses(ctx)[0]
	if st.PID == 0 {
		t.Fatal("hung worker: pid = 0, want a live process")
	}
	if st.Alive {
		t.Fatal("hung worker: alive = true, want false (Ping must fail)")
	}

	// One failed ping is tolerated; the second kills the process.
	m.checkHealth()
	m.checkHealth()

	waitFor(t, "hung worker to be restarted", func() bool {
		pid := pidOf(t, m)
		return pid != 0 && pid != orig
	}, 15*time.Second)

	// The replacement is also hung, so it is not alive either.
	if st := m.WorkerStatuses(ctx)[0]; st.Alive {
		t.Errorf("replacement worker: alive = true, want false")
	}
}

func TestManagerSupervisorKillsUnresponsiveWorker(t *testing.T) {
	withFastSupervision(t)
	m := newFakeManager(t, 1, map[string]string{"FAKE_WORKER_HUNG": "1"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)

	orig := pidOf(t, m)

	// The supervisor pings every 100ms and kills after two failures.
	waitFor(t, "supervisor to restart the hung worker", func() bool {
		pid := pidOf(t, m)
		return pid != 0 && pid != orig
	}, 15*time.Second)
}

func TestManagerGivesUpOnCrashLoop(t *testing.T) {
	withFastSupervision(t)
	// The workers die 100ms after coming up, so the slot exhausts its
	// maxConsecutiveFailures (3) restarts quickly.
	m := newFakeManager(t, 1, map[string]string{"FAKE_WORKER_LIFETIME": "100ms"})

	select {
	case <-m.Down():
	case <-time.After(30 * time.Second):
		t.Fatal("Down() was not closed after the worker crash-looped")
	}

	sts := m.WorkerStatuses(context.Background())
	if len(sts) != 1 || sts[0].PID != 0 {
		t.Errorf("workers = %+v, want one dead slot (pid 0)", sts)
	}
	if sts[0].Restarts < 1 {
		t.Errorf("restarts = %d, want at least 1", sts[0].Restarts)
	}
}

func TestManagerStopIsIdempotent(t *testing.T) {
	m := newFakeManager(t, 1, nil)

	if err := m.Stop(); err != nil {
		t.Fatalf("first Stop() error: %v", err)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("second Stop() error: %v", err)
	}
	if _, err := os.Stat(m.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket dir %q still exists after Stop (stat err = %v)", m.dir, err)
	}
}

package jobworker

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kakwa/strangle/controller/jobmanager"
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap"
)

// Client is the manager-side RPC client used to exercise this server.
type Client = jobmanager.Client

type testHandler struct {
	run func(RunArgs) RunReply
}

func (h testHandler) RunPlaybook(args RunArgs) RunReply {
	return h.run(args)
}

// startServer serves a protocol handler on a private unix socket and returns
// a client connected to it.
func startServer(t *testing.T, h Handler) *Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "worker.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := Serve(ctx, path, NewRPCServer(h), zap.NewNop(), time.Second); err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	cli, err := jobmanager.Dial(ctx, path)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = cli.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	return cli
}

func TestClientServerRoundTrip(t *testing.T) {
	var got RunArgs
	cli := startServer(t, testHandler{run: func(args RunArgs) RunReply {
		got = args
		return RunReply{
			ExitCode: 7,
			Facts:    map[string]json.RawMessage{"host": json.RawMessage(`{"ok":true}`)},
			Hosts:    []HostCounters{{Host: "web1", TaskCounters: store.TaskCounters{Changed: 1}}},
			Tasks:    []TaskOutcome{{Task: "Write marker", Host: "web1", Status: "changed", Diff: "+new"}},
		}
	}})

	if err := cli.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	result, err := cli.RunPlaybook(context.Background(), "home", "home/ping", "/work", nil, false, "-m", "debug")
	if err != nil {
		t.Fatalf("RunPlaybook: %v", err)
	}
	wantArgs := RunArgs{
		Project:    "home",
		Scope:      "home/ping",
		WorkingDir: "/work",
		Args:       []string{"-m", "debug"},
	}
	if !reflect.DeepEqual(got, wantArgs) {
		t.Errorf("args = %+v, want %+v", got, wantArgs)
	}
	if result.ExitCode != 7 {
		t.Errorf("result.ExitCode = %d, want 7", result.ExitCode)
	}
	if string(result.Facts["host"]) != `{"ok":true}` {
		t.Errorf("facts = %v, want host facts", result.Facts)
	}
	if len(result.Hosts) != 1 || result.Hosts[0].Host != "web1" || result.Hosts[0].Changed != 1 {
		t.Errorf("hosts = %+v, want web1 with changed=1", result.Hosts)
	}
	if len(result.Tasks) != 1 || result.Tasks[0].Status != "changed" || result.Tasks[0].Diff != "+new" {
		t.Errorf("tasks = %+v, want one changed task with a diff", result.Tasks)
	}
}

func TestRunPlaybookErrorPropagation(t *testing.T) {
	cli := startServer(t, testHandler{run: func(RunArgs) RunReply {
		return RunReply{ExitCode: 3, Error: "setup failed"}
	}})

	result, err := cli.RunPlaybook(context.Background(), "", "", ".", nil, false)
	if err == nil || err.Error() != "setup failed" {
		t.Fatalf("RunPlaybook error = %v, want %q", err, "setup failed")
	}
	if result.ExitCode != 3 {
		t.Errorf("result.ExitCode = %d, want 3", result.ExitCode)
	}
}

func TestRunPlaybookCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	cli := startServer(t, testHandler{run: func(RunArgs) RunReply {
		close(started)
		<-release
		return RunReply{}
	}})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := cli.RunPlaybook(ctx, "", "", ".", nil, false)
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("RunPlaybook error = nil, want a cancellation error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunPlaybook did not return after cancellation")
	}

	close(release)
	// The late reply is discarded by net/rpc; the connection stays usable.
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := cli.Ping(context.Background())
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Ping after cancellation: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConcurrentCalls(t *testing.T) {
	bothStarted := make(chan struct{})
	var mu sync.Mutex
	started := 0
	cli := startServer(t, testHandler{run: func(RunArgs) RunReply {
		mu.Lock()
		started++
		n := started
		mu.Unlock()
		if n == 2 {
			close(bothStarted)
		}
		<-bothStarted
		return RunReply{}
	}})

	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := cli.RunPlaybook(context.Background(), "", "", ".", nil, false)
			errs <- err
		}()
	}
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Errorf("concurrent RunPlaybook: %v", err)
		}
	}
}

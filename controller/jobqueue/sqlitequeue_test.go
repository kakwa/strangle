package jobqueue

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestOpenSQLiteWorksRuns(t *testing.T) {
	t.Parallel()

	dsn := "sqlite://" + filepath.Join(t.TempDir(), "river.db")
	type worked struct {
		target, playbook string
		runID            uint64
		check            bool
	}
	got := make(chan worked, 1)
	client, err := Open(context.Background(), dsn, 1, func(_ context.Context, target, playbook string, runID uint64, check bool) error {
		got <- worked{target, playbook, runID, check}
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
		if job.target != "demo" || job.playbook != "demo" || job.runID != 42 || job.check {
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

func TestSQLiteDriverDSN(t *testing.T) {
	t.Parallel()

	got := sqliteDriverDSN("sqlite://river.db")
	if want := "file:river.db?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate"; got != want {
		t.Fatalf("sqliteDriverDSN() = %q, want %q", got, want)
	}
}

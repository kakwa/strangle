package jobqueue

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/riverqueue/river"
	"go.uber.org/zap"
)

type stubBackend struct {
	enqueued  []string
	canceled  []string
	staleMax  time.Duration
	staleCall int
}

func (b *stubBackend) EnqueueRun(_ context.Context, project, playbook string, _ uint64, _ bool) (string, error) {
	b.enqueued = append(b.enqueued, project+"/"+playbook)
	return "1", nil
}

func (b *stubBackend) CancelRun(_ context.Context, jobID string) error {
	b.canceled = append(b.canceled, jobID)
	return nil
}

func (b *stubBackend) CancelStale(_ context.Context, maxAge time.Duration) (int64, error) {
	b.staleCall++
	b.staleMax = maxAge
	return 0, nil
}

func (b *stubBackend) Start(context.Context) error { return nil }
func (b *stubBackend) Stop(context.Context) error  { return nil }
func (b *stubBackend) Close()                      {}

func TestScheduledRunAllowedUsesSSHBackoff(t *testing.T) {
	c := newClient(&stubBackend{}, zap.NewNop().Sugar())

	if !c.ScheduledRunAllowed("demo", "bootstrap") {
		t.Fatal("fresh run should be allowed")
	}
	c.recordSSHFailure("demo", "bootstrap")
	if c.ScheduledRunAllowed("demo", "bootstrap") {
		t.Fatal("scheduled run should be paused after an SSH failure")
	}
	if !c.ScheduledRunAllowed("other", "bootstrap") {
		t.Fatal("backoff must be scoped to one project/playbook pair")
	}

	c.clearSSHBackoff("demo", "bootstrap")
	if !c.ScheduledRunAllowed("demo", "bootstrap") {
		t.Fatal("scheduled run should resume after SSH recovery")
	}
}

func TestSSHBackoffDuration(t *testing.T) {
	tests := []struct {
		failures int
		want     time.Duration
	}{
		{0, 0},
		{1, time.Minute},
		{2, 2 * time.Minute},
		{3, 4 * time.Minute},
		{20, sshBackoffMax},
	}
	for _, tt := range tests {
		if got := sshBackoffDuration(tt.failures); got != tt.want {
			t.Errorf("sshBackoffDuration(%d) = %v, want %v", tt.failures, got, tt.want)
		}
	}
}

func TestSSHConnectionErrorHandlerCancelsOnlySSHFailures(t *testing.T) {
	h := sshConnectionErrorHandler{}
	ctx := context.Background()

	res := h.HandleError(ctx, nil, fmt.Errorf("run failed: %w", ansible_playbook_wrapper.ErrSSHConnection))
	if res == nil || !res.SetCancelled {
		t.Fatalf("SSH failure must be canceled, got %+v", res)
	}
	if res := h.HandleError(ctx, nil, errors.New("ordinary playbook failure")); res != nil {
		t.Fatalf("ordinary failure should use River's retry policy, got %+v", res)
	}
	if res := h.HandlePanic(ctx, nil, "boom", ""); res != nil {
		t.Fatalf("panic should use River's retry policy, got %+v", res)
	}
}

func TestCancelStaleRunsDelegatesToBackend(t *testing.T) {
	b := &stubBackend{}
	c := newClient(b, zap.NewNop().Sugar())

	if _, err := c.CancelStaleRuns(context.Background(), 3*time.Minute); err != nil {
		t.Fatalf("CancelStaleRuns: %v", err)
	}
	if b.staleCall != 1 || b.staleMax != 3*time.Minute {
		t.Fatalf("backend got %d calls, max age %v", b.staleCall, b.staleMax)
	}
}

// Keep the handler interface assertion here so signature changes are caught.
var _ river.ErrorHandler = sshConnectionErrorHandler{}

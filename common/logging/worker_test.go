package logging

import (
	"os"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestWithWorker(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	WithWorker(zap.New(core), 7).Sugar().Infow("entry")

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	fields := entries[0].ContextMap()
	if got := fields[WorkerIDKey]; got != int64(7) {
		t.Errorf("%s = %v, want 7", WorkerIDKey, got)
	}
	if got := fields[PIDKey]; got != int64(os.Getpid()) {
		t.Errorf("%s = %v, want %d", PIDKey, got, os.Getpid())
	}
}

func TestWithWorkerKeepsComponentField(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	worker := WithWorker(zap.New(core), 3)
	WithComponent(worker, ComponentWorker).Infow("entry")

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	fields := entries[0].ContextMap()
	if got := fields[ComponentKey]; got != ComponentWorker {
		t.Errorf("%s = %v, want %q", ComponentKey, got, ComponentWorker)
	}
	if got := fields[WorkerIDKey]; got != int64(3) {
		t.Errorf("%s = %v, want 3", WorkerIDKey, got)
	}
}

func TestWithWorkerNilLogger(t *testing.T) {
	logger := WithWorker(nil, 0)
	if logger == nil {
		t.Fatal("WithWorker(nil, ...) returned a nil logger")
	}
	logger.Sugar().Infow("entry")
}

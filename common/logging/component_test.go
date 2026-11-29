package logging

import (
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestWithComponent(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	logger := WithComponent(zap.New(core), ComponentAPI)
	logger.Infow("entry")

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	fields := entries[0].ContextMap()
	if got := fields[ComponentKey]; got != ComponentAPI {
		t.Fatalf("%s = %v, want %q", ComponentKey, got, ComponentAPI)
	}
}

func TestWithComponentNilLogger(t *testing.T) {
	logger := WithComponent(nil, ComponentWorker)
	if logger == nil {
		t.Fatal("WithComponent(nil, ...) returned a nil logger")
	}
	// A no-op logger must not panic on use.
	logger.Infow("entry")
}

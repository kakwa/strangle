package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

// observeGorm builds a zap-backed gorm logger whose entries are captured by an
// observer core at the given level (the minimum level recorded).
func observeGorm(t *testing.T, level zapcore.Level) (*zapGormLogger, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(level)
	return newZapGormLogger(zap.New(core)), logs
}

func TestZapGormLoggerTrace(t *testing.T) {
	ctx := context.Background()

	t.Run("error is logged at error level", func(t *testing.T) {
		lg, logs := observeGorm(t, zapcore.DebugLevel)
		err := errors.New("boom")
		lg.Trace(ctx, time.Now().Add(-time.Millisecond), func() (string, int64) {
			return "SELECT * FROM runs", 3
		}, err)

		if logs.Len() != 1 {
			t.Fatalf("expected 1 entry, got %d", logs.Len())
		}
		e := logs.All()[0]
		if e.Level != zapcore.ErrorLevel {
			t.Fatalf("level = %v, want error", e.Level)
		}
		fields := e.ContextMap()
		if got := fields["sql"]; got != "SELECT * FROM runs" {
			t.Errorf("sql = %v, want the statement", got)
		}
		if got := fields["rows"]; got != int64(3) {
			t.Errorf("rows = %v, want 3", got)
		}
		if fields["error"] == nil {
			t.Error("expected an error field")
		}
	})

	t.Run("record not found is not logged as an error", func(t *testing.T) {
		// At error level nothing should be recorded for a not-found result.
		lg, logs := observeGorm(t, zapcore.ErrorLevel)
		lg.Trace(ctx, time.Now(), func() (string, int64) {
			return "SELECT * FROM runs WHERE id = 1", 0
		}, gorm.ErrRecordNotFound)

		if logs.Len() != 0 {
			t.Fatalf("expected 0 entries at error level, got %d", logs.Len())
		}
	})

	t.Run("slow query is logged at warn level", func(t *testing.T) {
		lg, logs := observeGorm(t, zapcore.DebugLevel)
		begin := time.Now().Add(-300 * time.Millisecond) // > slowQueryThreshold
		lg.Trace(ctx, begin, func() (string, int64) {
			return "SELECT slow", 0
		}, nil)

		if logs.Len() != 1 {
			t.Fatalf("expected 1 entry, got %d", logs.Len())
		}
		if e := logs.All()[0]; e.Level != zapcore.WarnLevel {
			t.Fatalf("level = %v, want warn", e.Level)
		}
	})

	t.Run("fast query is logged at debug level", func(t *testing.T) {
		lg, logs := observeGorm(t, zapcore.DebugLevel)
		lg.Trace(ctx, time.Now(), func() (string, int64) {
			return "SELECT fast", 1
		}, nil)

		if logs.Len() != 1 {
			t.Fatalf("expected 1 entry, got %d", logs.Len())
		}
		if e := logs.All()[0]; e.Level != zapcore.DebugLevel {
			t.Fatalf("level = %v, want debug", e.Level)
		}
	})

	t.Run("fast query is suppressed above debug", func(t *testing.T) {
		lg, logs := observeGorm(t, zapcore.InfoLevel)
		lg.Trace(ctx, time.Now(), func() (string, int64) {
			return "SELECT fast", 1
		}, nil)

		if logs.Len() != 0 {
			t.Fatalf("expected 0 entries at info level, got %d", logs.Len())
		}
	})
}

func TestZapGormLoggerLevels(t *testing.T) {
	ctx := context.Background()

	t.Run("info/warn/error forward to zap", func(t *testing.T) {
		lg, logs := observeGorm(t, zapcore.DebugLevel)
		lg.Info(ctx, "an info")
		lg.Warn(ctx, "a warn")
		lg.Error(ctx, "an error")

		if logs.Len() != 3 {
			t.Fatalf("expected 3 entries, got %d", logs.Len())
		}
		levels := []zapcore.Level{logs.All()[0].Level, logs.All()[1].Level, logs.All()[2].Level}
		want := []zapcore.Level{zapcore.InfoLevel, zapcore.WarnLevel, zapcore.ErrorLevel}
		for i := range want {
			if levels[i] != want[i] {
				t.Errorf("entry %d level = %v, want %v", i, levels[i], want[i])
			}
		}
	})

	t.Run("info with data folds the data into the message", func(t *testing.T) {
		lg, logs := observeGorm(t, zapcore.DebugLevel)
		lg.Info(ctx, "msg", "key", "val")

		if logs.Len() != 1 {
			t.Fatalf("expected 1 entry, got %d", logs.Len())
		}
		if got := logs.All()[0].Message; got != "msg: [key val]" {
			t.Errorf("message = %q, want the folded data", got)
		}
	})
}

func TestZapGormLoggerNilIsNoOp(t *testing.T) {
	lg := newZapGormLogger(nil)
	// Must not panic and must record nothing.
	lg.Trace(context.Background(), time.Now(), func() (string, int64) { return "x", 0 }, errors.New("e"))
	lg.Info(context.Background(), "x")
	lg.Warn(context.Background(), "x")
	lg.Error(context.Background(), "x")
}

// TestOpenRoutesSQLThroughQueryLogger proves WithQueryLogger installs the
// zap-backed logger on the gorm handle: opening a store (which migrates the
// schema) must emit SQL entries into the buffer the logger writes to.
func TestOpenRoutesSQLThroughQueryLogger(t *testing.T) {
	var buf bytes.Buffer
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&buf), zapcore.DebugLevel)
	lg := zap.New(core)

	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "strangle.db"), WithQueryLogger(lg))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	out := buf.String()
	if !strings.Contains(out, "CREATE TABLE") && !strings.Contains(out, "SELECT") {
		t.Fatalf("expected SQL statements in the query log, got:\n%s", out)
	}
}

// TestOpenIsSilentWithoutQueryLogger guards the default: a store opened without
// a query logger must not log SQL (the legacy silent behavior tests rely on).
func TestOpenIsSilentWithoutQueryLogger(t *testing.T) {
	// A no-op component logger keeps Open's own messages quiet; the query
	// logger is left unset so gorm falls back to its silent default.
	var buf bytes.Buffer
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&buf), zapcore.DebugLevel)
	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "strangle.db"), WithLogger(zap.New(core)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	if got := strings.ToLower(buf.String()); strings.Contains(got, "create table") || strings.Contains(got, "select") {
		t.Fatalf("expected no SQL in the component log when no query logger is set, got:\n%s", buf.String())
	}
}

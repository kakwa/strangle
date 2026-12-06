package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

// observeGorm builds a zap-backed gorm logger whose entries are captured by an
// observer core at the given level (the minimum level recorded).
func observeGorm(t GinkgoTInterface, level zapcore.Level) (*zapGormLogger, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(level)
	return newZapGormLogger(zap.New(core)), logs
}

var _ = Describe("zapGormLogger.Trace", func() {
	ctx := context.Background()

	It("error is logged at error level", func() {
		lg, logs := observeGorm(GinkgoT(), zapcore.DebugLevel)
		err := errors.New("boom")
		lg.Trace(ctx, time.Now().Add(-time.Millisecond), func() (string, int64) {
			return "SELECT * FROM runs", 3
		}, err)

		Expect(logs.Len()).To(Equal(1))
		e := logs.All()[0]
		Expect(e.Level).To(Equal(zapcore.ErrorLevel))
		fields := e.ContextMap()
		Expect(fields["sql"]).To(Equal("SELECT * FROM runs"))
		Expect(fields["rows"]).To(Equal(int64(3)))
		Expect(fields["error"]).ToNot(BeNil())
	})

	It("record not found is not logged as an error", func() {
		// At error level nothing should be recorded for a not-found result.
		lg, logs := observeGorm(GinkgoT(), zapcore.ErrorLevel)
		lg.Trace(ctx, time.Now(), func() (string, int64) {
			return "SELECT * FROM runs WHERE id = 1", 0
		}, gorm.ErrRecordNotFound)

		Expect(logs.Len()).To(Equal(0))
	})

	It("slow query is logged at warn level", func() {
		lg, logs := observeGorm(GinkgoT(), zapcore.DebugLevel)
		begin := time.Now().Add(-300 * time.Millisecond) // > slowQueryThreshold
		lg.Trace(ctx, begin, func() (string, int64) {
			return "SELECT slow", 0
		}, nil)

		Expect(logs.Len()).To(Equal(1))
		Expect(logs.All()[0].Level).To(Equal(zapcore.WarnLevel))
	})

	It("fast query is logged at debug level", func() {
		lg, logs := observeGorm(GinkgoT(), zapcore.DebugLevel)
		lg.Trace(ctx, time.Now(), func() (string, int64) {
			return "SELECT fast", 1
		}, nil)

		Expect(logs.Len()).To(Equal(1))
		Expect(logs.All()[0].Level).To(Equal(zapcore.DebugLevel))
	})

	It("fast query is suppressed above debug", func() {
		lg, logs := observeGorm(GinkgoT(), zapcore.InfoLevel)
		lg.Trace(ctx, time.Now(), func() (string, int64) {
			return "SELECT fast", 1
		}, nil)

		Expect(logs.Len()).To(Equal(0))
	})
})

var _ = Describe("zapGormLogger levels", func() {
	ctx := context.Background()

	It("info/warn/error forward to zap", func() {
		lg, logs := observeGorm(GinkgoT(), zapcore.DebugLevel)
		lg.Info(ctx, "an info")
		lg.Warn(ctx, "a warn")
		lg.Error(ctx, "an error")

		Expect(logs.Len()).To(Equal(3))
		levels := []zapcore.Level{logs.All()[0].Level, logs.All()[1].Level, logs.All()[2].Level}
		want := []zapcore.Level{zapcore.InfoLevel, zapcore.WarnLevel, zapcore.ErrorLevel}
		Expect(levels).To(Equal(want))
	})

	It("info with data folds the data into the message", func() {
		lg, logs := observeGorm(GinkgoT(), zapcore.DebugLevel)
		lg.Info(ctx, "msg", "key", "val")

		Expect(logs.Len()).To(Equal(1))
		Expect(logs.All()[0].Message).To(Equal("msg: [key val]"))
	})
})

var _ = Describe("nil zapGormLogger", func() {
	It("is a no-op", func() {
		lg := newZapGormLogger(nil)
		// Must not panic and must record nothing.
		lg.Trace(context.Background(), time.Now(), func() (string, int64) { return "x", 0 }, errors.New("e"))
		lg.Info(context.Background(), "x")
		lg.Warn(context.Background(), "x")
		lg.Error(context.Background(), "x")
	})
})

var _ = Describe("Open", func() {
	// WithQueryLogger installs the zap-backed logger on the gorm handle:
	// opening a store (which migrates the schema) must emit SQL entries into
	// the buffer the logger writes to.
	It("routes SQL through the query logger", func() {
		var buf bytes.Buffer
		core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&buf), zapcore.DebugLevel)
		lg := zap.New(core)

		d, err := Open(context.Background(), filepath.Join(GinkgoT().TempDir(), "strangle.db"), WithQueryLogger(lg))
		Expect(err).ToNot(HaveOccurred())
		defer d.Close()

		out := buf.String()
		Expect(out).To(Or(ContainSubstring("CREATE TABLE"), ContainSubstring("SELECT")))
	})

	// A store opened without a query logger must not log SQL (the legacy
	// silent behavior tests rely on).
	It("is silent without a query logger", func() {
		// A no-op component logger keeps Open's own messages quiet; the query
		// logger is left unset so gorm falls back to its silent default.
		var buf bytes.Buffer
		core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&buf), zapcore.DebugLevel)
		d, err := Open(context.Background(), filepath.Join(GinkgoT().TempDir(), "strangle.db"), WithLogger(zap.New(core)))
		Expect(err).ToNot(HaveOccurred())
		defer d.Close()

		got := strings.ToLower(buf.String())
		Expect(got).ToNot(Or(ContainSubstring("create table"), ContainSubstring("select")))
	})
})

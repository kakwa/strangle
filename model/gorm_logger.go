package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// slowQueryThreshold is the duration above which a query is reported at warn
// level, mirroring the threshold gorm's own logger uses for slow SQL.
const slowQueryThreshold = 200 * time.Millisecond

// zapGormLogger adapts a zap logger to gorm's logging interface so SQL
// statements and errors are emitted as structured entries. The verbosity is
// controlled by the level the zap logger was built with (see the
// database_logs configuration block): debug logs every statement, while warn
// and above log only errors and slow queries.
type zapGormLogger struct {
	logger *zap.Logger
}

// newZapGormLogger returns a gorm logger backed by lg. A nil logger yields a
// logger that discards everything, matching gorm's silent mode.
func newZapGormLogger(lg *zap.Logger) *zapGormLogger {
	if lg == nil {
		lg = zap.NewNop()
	}
	return &zapGormLogger{logger: lg}
}

// LogMode is a no-op: the level is fixed when the zap logger is built, so the
// mode gorm asks for is ignored.
func (l *zapGormLogger) LogMode(gormlogger.LogLevel) gormlogger.Interface { return l }

func (l *zapGormLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	l.log(zap.InfoLevel, msg, data...)
}

func (l *zapGormLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	l.log(zap.WarnLevel, msg, data...)
}

func (l *zapGormLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	l.log(zap.ErrorLevel, msg, data...)
}

// log forwards one of gorm's Info/Warn/Error calls to zap. Gorm passes its
// context values positionally, so they are folded into the message rather than
// treated as key/value fields.
func (l *zapGormLogger) log(level zapcore.Level, msg string, data ...interface{}) {
	if !l.logger.Core().Enabled(level) {
		return
	}
	if len(data) == 0 {
		l.logger.Log(level, msg)
		return
	}
	l.logger.Log(level, fmt.Sprintf("%s: %v", msg, data))
}

// Trace is called by gorm after every statement. Errors (except the expected
// "record not found") are logged at error, slow statements at warn, and the
// rest at debug so they only appear when the configured level is debug. The
// statement is only fetched when it will actually be logged.
func (l *zapGormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	elapsed := time.Since(begin)
	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		sql, rows := fc()
		l.logger.Error("gorm query failed",
			zap.String("sql", sql), zap.Int64("rows", rows),
			zap.Duration("elapsed", elapsed), zap.Error(err))
	case elapsed > slowQueryThreshold:
		sql, rows := fc()
		l.logger.Warn("slow gorm query",
			zap.String("sql", sql), zap.Int64("rows", rows),
			zap.Duration("elapsed", elapsed))
	case l.logger.Core().Enabled(zap.DebugLevel):
		sql, rows := fc()
		l.logger.Debug("gorm query",
			zap.String("sql", sql), zap.Int64("rows", rows),
			zap.Duration("elapsed", elapsed))
	}
}

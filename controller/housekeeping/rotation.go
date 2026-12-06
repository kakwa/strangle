package housekeeping

import (
	"context"
	"time"

	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap"
)

// NewRotation returns a task that performs the automatic secret-rotation pass
// and the silence check, or nil when rotation is disabled. The pass rotates
// every versioned secret whose next scheduled rotation is due and raises the
// secret.silent alert for versioned secrets that have gone quiet. Events are
// structured log entries with an "event" field: there is no separate
// notification system in the codebase.
func NewRotation(st store.Store, conf cfg.RotationConfig, logger *zap.Logger) *Task {
	sugar := logging.Sugar(logger)
	return newTask(conf.Interval, conf.Enabled(), func(ctx context.Context) {
		now := time.Now().UTC()

		// --- rotation pass -------------------------------------------------
		due, err := st.ListDueRotations(ctx, now)
		if err != nil {
			sugar.Warnw("rotation scan failed", "error", err)
		} else {
			for _, r := range due {
				res, err := st.RotateSecret(ctx, r.ProjectID, r.Name, store.RotateOptions{})
				if err != nil {
					sugar.Warnw("secret rotation failed", "secret", r.Name, "error", err)
					continue
				}
				proj, _ := st.ProjectName(ctx, r.ProjectID)
				switch res.Status {
				case store.RotateApplied:
					kv := []any{"project", proj, "secret", r.Name, "version", res.UUID}
					if res.Evicted != "" {
						kv = append(kv, "evicted", res.Evicted)
					}
					if res.Forced {
						// max_defer elapsed: the in-use version was evicted
						// anyway.
						sugar.Warnw("event", eventKV("rotation.forced", kv...)...)
					}
					sugar.Infow("event", eventKV("secret.rotated", kv...)...)
				case store.RotateDeferred:
					sugar.Infow("event", "event", "rotation.deferred",
						"project", proj, "secret", r.Name,
						"deferred", res.Deferred.String())
				}
			}
		}

		// --- silence pass --------------------------------------------------
		if conf.Silence <= 0 {
			return
		}
		quiet, err := st.CheckSilence(ctx, conf.Silence, now)
		if err != nil {
			sugar.Warnw("silence scan failed", "error", err)
			return
		}
		for _, q := range quiet {
			proj, _ := st.ProjectName(ctx, q.ProjectID)
			sugar.Warnw("event", "event", "secret.silent",
				"project", proj, "secret", q.Name, "quiet_for", conf.Silence.String())
		}
	})
}

// eventKV builds the key/value list for one event log entry: the "event"
// field carries the event name, followed by the given pairs. The list is
// returned whole and expanded at the call site, so the entry's fields stay
// flat.
func eventKV(name string, pairs ...any) []any {
	out := make([]any, 0, len(pairs)+2)
	out = append(out, "event", name)
	out = append(out, pairs...)
	return out
}

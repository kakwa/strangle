package housekeeping

import (
	"context"

	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap"
)

// NewRetention returns a task that prunes old runs, or nil when retention is
// disabled. targets is a provider rather than a snapshot so a git-backed
// collection's reloaded policy is picked up on the next pass.
func NewRetention(st store.Store, conf cfg.RetentionConfig, targets func() []cfg.TargetConfig, logger *zap.Logger) *Task {
	sugar := logging.Sugar(logger)
	enabled := conf.Enabled()
	for _, t := range targets() {
		if t.Retention.Enabled() {
			enabled = true
			break
		}
	}
	return newTask(conf.Interval, enabled, func(ctx context.Context) {
		for _, target := range targets() {
			policy := store.RetentionPolicy{
				MaxAge:   conf.MaxAge,
				MaxCount: conf.MaxCount,
			}
			if target.Retention.Enabled() {
				policy.MaxAge = target.Retention.MaxAge
				policy.MaxCount = target.Retention.MaxCount
			}
			if !policy.Enabled() {
				continue
			}
			res, err := st.PruneRuns(ctx, target.Name, policy)
			if err != nil {
				sugar.Warnw("run retention failed", "collection", target.Name, "error", err)
				continue
			}
			if res.Runs > 0 {
				sugar.Infow("purged old runs",
					"collection", target.Name,
					"runs", res.Runs,
					"host_runs", res.HostRuns,
					"task_results", res.TaskResults)
			}
		}
	})
}

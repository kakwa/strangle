package ansible_playbook_wrapper_test

import (
	"context"
	"testing"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

// openDBWithDSN opens a private PostgreSQL database and also returns its DSN,
// so a test can inspect the GORM tables directly.
func openDBWithDSN(t *testing.T, label string) (*store.DB, string) {
	t.Helper()
	dsn := testutil.TestDSN(t, label)
	d, err := store.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("store.Open() error: %v", err)
	}
	return d, dsn
}

// TestResultsUseGormTables verifies that an applier run persists its outcome
// through store.Store into the existing run-history tables. River is not
// involved here and never owns job results.
func TestResultsUseGormTables(t *testing.T) {
	result := ansible_playbook_wrapper.Result{
		Hosts: []ansible_playbook_wrapper.HostSummary{{
			Host:         "web1",
			TaskCounters: store.TaskCounters{Changed: 1},
		}},
		Tasks: []ansible_playbook_wrapper.TaskResult{{
			Task:   "Install nginx",
			Host:   "web1",
			Status: "changed",
			Diff:   "--- before\n+++ after\n@@ -1 +1 @@\n-old\n+new",
		}},
	}
	st, dsn := openDBWithDSN(t, "applier-results")
	defer st.Close()
	ctx := context.Background()
	sqlDB := testutil.SQLDB(t, dsn)

	apr := ansible_playbook_wrapper.NewAnsible(
		[]cfg.ProjectConfig{testTarget(t.TempDir())},
		executorFunc(func(context.Context, string, string, string, []string, bool, ...string) (ansible_playbook_wrapper.Result, error) {
			return result, nil
		}),
		st, zap.NewNop(),
	)
	if err := apr.Trigger(ctx, "prod", "site"); err != nil {
		t.Fatalf("Trigger() error: %v", err)
	}

	var runID uint64
	if err := sqlDB.QueryRowContext(ctx, `SELECT id FROM runs WHERE project = $1 AND playbook = $2`, "prod", "site").Scan(&runID); err != nil {
		t.Fatalf("read run: %v", err)
	}
	for _, tc := range []struct {
		table string
		where string
	}{
		{"host_runs", "run_id"},
		{"task_run_results", "run_id"},
		{"task_states", "last_run_id"},
	} {
		var count int
		if err := sqlDB.QueryRowContext(ctx,
			`SELECT count(*) FROM `+tc.table+` WHERE `+tc.where+` = $1`, runID).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", tc.table, err)
		}
		if count != 1 {
			t.Errorf("%s has %d rows for run %d, want 1", tc.table, count, runID)
		}
	}
}

package store_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

// TestRunLogsOnUpdatedRun covers the queue worker's path: a run row is created
// when the job is enqueued, then UpdateRun/SaveRun write the playbook logs to
// that existing row. The map-based UPDATE must serialize the jsonb columns;
// otherwise pgx sends a Go slice as a composite/record and PostgreSQL rejects
// it with SQLSTATE 42804.
func TestRunLogsOnUpdatedRun(t *testing.T) {
	st := testutil.OpenDB(t, "run-logs-update")
	defer st.Close()
	ctx := context.Background()

	logs := []store.PlaybookLog{{Event: "play_start", Message: "Bootstrap hosts"}}
	errs := []store.PlaybookLog{{Event: "error", Message: "Task failed: boom"}}

	rec := store.RunRecord{Target: "home", Playbook: "site"}
	if err := st.CreateRun(ctx, &rec); err != nil {
		t.Fatalf("CreateRun(): %v", err)
	}
	rec.Logs, rec.Errors = logs, errs
	if err := st.UpdateRun(ctx, rec); err != nil {
		t.Fatalf("UpdateRun(): %v", err)
	}

	got, err := st.Run(ctx, rec.ID)
	if err != nil {
		t.Fatalf("Run(): %v", err)
	}
	if !reflect.DeepEqual(got.Logs, logs) || !reflect.DeepEqual(got.Errors, errs) {
		t.Fatalf("Run().Logs/Errors = %+v / %+v, want %+v / %+v",
			got.Logs, got.Errors, logs, errs)
	}

	// SaveRun finalizes the same row through its own UPDATE branch and must
	// replace the earlier attempt's logs on a retried job.
	logs[0].Message = "Retry hosts"
	if err := st.SaveRun(ctx, store.RunInput{Run: store.RunRecord{
		ID: rec.ID, Target: rec.Target, Playbook: rec.Playbook,
		Logs: logs, Errors: errs,
	}}); err != nil {
		t.Fatalf("SaveRun(): %v", err)
	}
	got, err = st.Run(ctx, rec.ID)
	if err != nil {
		t.Fatalf("Run() after SaveRun: %v", err)
	}
	if !reflect.DeepEqual(got.Logs, logs) {
		t.Fatalf("Run().Logs after SaveRun = %+v, want %+v", got.Logs, logs)
	}
}

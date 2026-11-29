package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

func TestCollectionRunsExposePlaybookLogsAndErrors(t *testing.T) {
	st := testutil.OpenDB(t, "api-runs")
	defer st.Close()
	ctx := context.Background()
	logs := []store.PlaybookLog{{Event: "play_start", Message: "Bootstrap hosts"}}
	errs := []store.PlaybookLog{{Event: "error", Message: "Task failed: boom"}}
	if err := st.SaveRun(ctx, store.RunInput{Run: store.RunRecord{
		Target: "home", Playbook: "site", Success: false,
		Logs: logs, Errors: errs,
	}}); err != nil {
		t.Fatalf("SaveRun(): %v", err)
	}
	s := newOrgServer(st)

	list := doGet(t, s, "/api/v1/orgs/default/collections/home/runs")
	if list.Code != http.StatusOK {
		t.Fatalf("GET runs: status = %d, body %s", list.Code, list.Body.String())
	}
	var runs []struct {
		ID     uint64              `json:"id"`
		Logs   []store.PlaybookLog `json:"logs"`
		Errors []store.PlaybookLog `json:"errors"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &runs); err != nil {
		t.Fatalf("decode runs: %v", err)
	}
	if len(runs) != 1 || len(runs[0].Logs) != 1 || runs[0].Logs[0].Message != "Bootstrap hosts" {
		t.Fatalf("runs = %+v, want one run with its playbook log", runs)
	}

	detail := doGet(t, s, "/api/v1/orgs/default/collections/home/runs/"+strconv.FormatUint(runs[0].ID, 10))
	if detail.Code != http.StatusOK {
		t.Fatalf("GET run: status = %d, body %s", detail.Code, detail.Body.String())
	}
	var run store.RunRecord
	if err := json.Unmarshal(detail.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}
	if len(run.Errors) != 1 || run.Errors[0].Message != "Task failed: boom" {
		t.Errorf("run.Errors = %+v, want the playbook error", run.Errors)
	}

	// A run of another collection is not reachable through this one.
	other := doGet(t, s, "/api/v1/orgs/default/collections/home/runs/999999")
	if other.Code != http.StatusNotFound {
		t.Errorf("unknown run status = %d, want 404", other.Code)
	}
}

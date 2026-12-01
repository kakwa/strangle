package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

func TestCollectionRunDetailExposesTaskResults(t *testing.T) {
	st := testutil.OpenDB(t, "api-runs")
	defer st.Close()
	ctx := context.Background()
	if err := st.SaveRun(ctx, store.RunInput{
		Run: store.RunRecord{
			Target: "home", Playbook: "site", Success: false, Hosts: 2, FailedHosts: 1,
		},
		Hosts: []store.HostRunRecord{
			{Host: "web1", Status: "changed", Changed: 1},
			{Host: "db1", Status: "failed", Failed: 1},
		},
		Tasks: []store.TaskStateRecord{
			{Host: "web1", Task: "Install nginx", Status: "changed", LastDiff: "+nginx"},
			{Host: "db1", Task: "Install nginx", Status: "failed", LastError: "boom"},
		},
	}); err != nil {
		t.Fatalf("SaveRun(): %v", err)
	}
	s := newOrgServer(st)

	list := doGet(t, s, "/api/v1/orgs/default/collections/home/runs")
	if list.Code != http.StatusOK {
		t.Fatalf("GET runs: status = %d, body %s", list.Code, list.Body.String())
	}
	runs, _ := decodeList[struct {
		ID          uint64 `json:"id"`
		FailedHosts int    `json:"failed_hosts"`
	}](t, list.Body.Bytes())
	if len(runs) != 1 || runs[0].FailedHosts != 1 {
		t.Fatalf("runs = %+v, want one run with its host counts", runs)
	}

	detail := doGet(t, s, "/api/v1/orgs/default/collections/home/runs/"+strconv.FormatUint(runs[0].ID, 10))
	if detail.Code != http.StatusOK {
		t.Fatalf("GET run: status = %d, body %s", detail.Code, detail.Body.String())
	}
	var run struct {
		ID      uint64 `json:"id"`
		Success bool   `json:"success"`
		Tasks   []struct {
			Host   string `json:"host"`
			Task   string `json:"task"`
			Status string `json:"status"`
			Diff   string `json:"diff"`
			Error  string `json:"error"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}
	if run.ID != runs[0].ID || run.Success {
		t.Fatalf("run = %+v, want the failed home/site run", run)
	}
	if len(run.Tasks) != 2 {
		t.Fatalf("run.Tasks = %+v, want the two per-task results", run.Tasks)
	}
	if run.Tasks[0].Host != "web1" || run.Tasks[0].Status != "changed" || run.Tasks[0].Diff == "" {
		t.Errorf("run.Tasks[0] = %+v, want web1 changed with a diff", run.Tasks[0])
	}
	if run.Tasks[1].Host != "db1" || run.Tasks[1].Status != "failed" || run.Tasks[1].Error == "" {
		t.Errorf("run.Tasks[1] = %+v, want db1 failed with an error", run.Tasks[1])
	}

	// A run of another collection is not reachable through this one.
	other := doGet(t, s, "/api/v1/orgs/default/collections/home/runs/999999")
	if other.Code != http.StatusNotFound {
		t.Errorf("unknown run status = %d, want 404", other.Code)
	}
}

type enqueueCall struct {
	target   string
	playbook string
	runID    uint64
	check    bool
}

type recordingEnqueuer struct {
	calls []enqueueCall
	err   error
}

func (e *recordingEnqueuer) EnqueueRun(_ context.Context, target, playbook string, runID uint64, check bool) (string, error) {
	e.calls = append(e.calls, enqueueCall{target, playbook, runID, check})
	if e.err != nil {
		return "", e.err
	}
	return "job-1", nil
}

func newRunTestServer(t *testing.T, st store.Store, enq api.RunEnqueuer) *api.Server {
	t.Helper()
	apr := ansible_playbook_wrapper.NewAnsible(orgTargets, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, enq, nil, nil, nil, "", zap.NewNop())
}

const siteRunsPath = "/api/v1/orgs/default/collections/home/playbooks/site/runs"

func TestTriggerPlaybookRunQueuesCommentedRun(t *testing.T) {
	st := testutil.OpenDB(t, "api-trigger-run")
	defer st.Close()
	enq := &recordingEnqueuer{}
	s := newRunTestServer(t, st, enq)

	// An older run of the same playbook, so the list below has a next page.
	if err := st.SaveRun(context.Background(), store.RunInput{Run: store.RunRecord{
		Target: "home", Playbook: "site",
	}}); err != nil {
		t.Fatal(err)
	}

	rec := postJSON(t, s, siteRunsPath,
		`{"comment":"deploy hotfix","check":true,"limit":"web1"}`, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST runs: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Status   string `json:"status"`
		RunID    uint64 `json:"run_id"`
		Target   string `json:"target"`
		Playbook string `json:"playbook"`
		Check    bool   `json:"check"`
		Comment  string `json:"comment"`
		Limit    string `json:"limit"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode queued response: %v", err)
	}
	if out.Status != store.RunStateQueued || out.RunID == 0 || out.Target != "home" || out.Playbook != "site" {
		t.Fatalf("response = %+v, want a queued home/site run", out)
	}
	if !out.Check || out.Comment != "deploy hotfix" || out.Limit != "web1" {
		t.Errorf("response = %+v, want the comment, check flag and host limit", out)
	}
	if len(enq.calls) != 1 || enq.calls[0].runID != out.RunID ||
		enq.calls[0].target != "home" || enq.calls[0].playbook != "site" || !enq.calls[0].check {
		t.Fatalf("enqueue calls = %+v, want one home/site call for run %d with check", enq.calls, out.RunID)
	}

	record, err := st.Run(context.Background(), out.RunID)
	if err != nil {
		t.Fatalf("Run(%d): %v", out.RunID, err)
	}
	if record.Comment != "deploy hotfix" || record.Limit != "web1" || record.JobID != "job-1" ||
		record.State != store.RunStateQueued || !record.Check {
		t.Errorf("stored run = %+v, want comment, limit, job ID and queued state", record)
	}

	// The new playbook-scoped list is an envelope and carries the trigger
	// metadata; a run of another playbook is filtered out.
	if err := st.SaveRun(context.Background(), store.RunInput{Run: store.RunRecord{
		Target: "home", Playbook: "other",
	}}); err != nil {
		t.Fatal(err)
	}
	list := doGet(t, s, siteRunsPath+"?limit=1")
	if list.Code != http.StatusOK {
		t.Fatalf("GET playbook runs: status = %d, body %s", list.Code, list.Body.String())
	}
	runs, links := decodeList[struct {
		ID      uint64 `json:"id"`
		Comment string `json:"comment"`
		Limit   string `json:"limit"`
	}](t, list.Body.Bytes())
	if len(runs) != 1 || runs[0].ID != out.RunID || runs[0].Comment != "deploy hotfix" || runs[0].Limit != "web1" {
		t.Fatalf("playbook runs = %+v, want just the triggered run", runs)
	}
	if links.Limit != 1 || !links.HasMore || links.Next == "" {
		t.Errorf("pagination links = %+v, want a next page", links)
	}

	detailPath := siteRunsPath + "/" + strconv.FormatUint(out.RunID, 10)
	detail := doGet(t, s, detailPath)
	if detail.Code != http.StatusOK {
		t.Fatalf("GET playbook run: status = %d, body %s", detail.Code, detail.Body.String())
	}
	var detailRun struct {
		Comment string                `json:"comment"`
		Limit   string                `json:"limit"`
		Tasks   []store.TaskRunRecord `json:"tasks"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &detailRun); err != nil {
		t.Fatalf("decode run detail: %v", err)
	}
	if detailRun.Comment != "deploy hotfix" || detailRun.Limit != "web1" {
		t.Errorf("detail = %+v, want the trigger metadata", detailRun)
	}
	if detailRun.Tasks == nil || len(detailRun.Tasks) != 0 {
		t.Errorf("detail.Tasks = %v, want an empty task list for a queued run", detailRun.Tasks)
	}
	if rec := doGet(t, s, siteRunsPath+"/999999"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown playbook run status = %d, want 404", rec.Code)
	}
	if rec := doGet(t, s,
		"/api/v1/orgs/default/collections/home/playbooks/other/runs/"+strconv.FormatUint(out.RunID, 10)); rec.Code != http.StatusNotFound {
		t.Errorf("run through wrong playbook status = %d, want 404", rec.Code)
	}
}

func TestTriggerHostRunUsesURLHostAsLimit(t *testing.T) {
	st := testutil.OpenDB(t, "api-trigger-host-run")
	defer st.Close()
	enq := &recordingEnqueuer{}
	s := newRunTestServer(t, st, enq)
	path := "/api/v1/orgs/default/collections/home/playbooks/site/hosts/web1/runs"

	rec := postJSON(t, s, path, `{"comment":"one host","limit":"ignored"}`, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST host runs: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		RunID   uint64 `json:"run_id"`
		Comment string `json:"comment"`
		Limit   string `json:"limit"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Limit != "web1" || out.Comment != "one host" {
		t.Fatalf("response = %+v, want the URL host as limit", out)
	}

	// A queued host run is readable immediately, before any recap exists.
	id := strconv.FormatUint(out.RunID, 10)
	queued := doGet(t, s, path+"/"+id)
	if queued.Code != http.StatusOK {
		t.Fatalf("GET queued host run: status = %d, body %s", queued.Code, queued.Body.String())
	}
	var queuedRun struct {
		State string `json:"state"`
		Limit string `json:"limit"`
		Tasks []any  `json:"tasks"`
	}
	if err := json.Unmarshal(queued.Body.Bytes(), &queuedRun); err != nil {
		t.Fatalf("decode queued host run: %v", err)
	}
	if queuedRun.State != store.RunStateQueued || queuedRun.Limit != "web1" {
		t.Errorf("queued run = %+v, want queued state and web1 limit", queuedRun)
	}
	if queuedRun.Tasks == nil || len(queuedRun.Tasks) != 0 {
		t.Errorf("queued run tasks = %v, want an empty task list", queuedRun.Tasks)
	}
	hostList := doGet(t, s, path+"?limit=10")
	if hostList.Code != http.StatusOK {
		t.Fatalf("GET host runs: status = %d, body %s", hostList.Code, hostList.Body.String())
	}
	listed, _ := decodeList[struct {
		RunID  uint64 `json:"run_id"`
		Status string `json:"status"`
	}](t, hostList.Body.Bytes())
	if len(listed) != 1 || listed[0].RunID != out.RunID || listed[0].Status != store.RunStateQueued {
		t.Errorf("host runs = %+v, want the queued web1 run", listed)
	}

	// Finalize the record with a host recap so the host-scoped detail can
	// verify that this run really happened on web1.
	if err := st.SaveRun(context.Background(), store.RunInput{
		Run: store.RunRecord{
			ID: out.RunID, Target: "home", Playbook: "site",
			Success: true, Hosts: 1,
		},
		Hosts: []store.HostRunRecord{{Host: "web1", Status: "ok", Ok: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	record, err := st.Run(context.Background(), out.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if record.Limit != "web1" || record.Comment != "one host" {
		t.Errorf("stored run = %+v, want the original limit and comment preserved", record)
	}

	detail := doGet(t, s, path+"/"+id)
	if detail.Code != http.StatusOK {
		t.Fatalf("GET host run: status = %d, body %s", detail.Code, detail.Body.String())
	}
	var detailRun struct {
		ID    uint64 `json:"id"`
		Limit string `json:"limit"`
		Tasks []struct {
			Host   string `json:"host"`
			Status string `json:"status"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &detailRun); err != nil {
		t.Fatalf("decode host run detail: %v", err)
	}
	if detailRun.ID != out.RunID || detailRun.Limit != "web1" {
		t.Errorf("host run detail = %+v, want the web1 run", detailRun)
	}
	if len(detailRun.Tasks) != 0 {
		t.Errorf("host run tasks = %+v, want none for a recap-only run", detailRun.Tasks)
	}
	if rec := doGet(t, s,
		"/api/v1/orgs/default/collections/home/playbooks/site/hosts/web2/runs/"+id); rec.Code != http.StatusNotFound {
		t.Errorf("host run through wrong host status = %d, want 404", rec.Code)
	}
}

func TestRunTasksAreListedWithEnvelope(t *testing.T) {
	st := testutil.OpenDB(t, "api-run-tasks")
	defer st.Close()
	ctx := context.Background()
	record := store.RunRecord{Target: "home", Playbook: "site"}
	if err := st.CreateRun(ctx, &record); err != nil {
		t.Fatal(err)
	}
	// The run touches two hosts. A host-scoped tasks URL must return only that
	// host's results; the playbook-scoped URL still returns all of them.
	if err := st.SaveRun(ctx, store.RunInput{
		Run: record,
		Hosts: []store.HostRunRecord{
			{Host: "web1", Status: "changed", TaskCounters: store.TaskCounters{Changed: 1}},
			{Host: "web2", Status: "ok", TaskCounters: store.TaskCounters{Ok: 1}},
		},
		Tasks: []store.TaskStateRecord{
			{Target: "home", Host: "web1", Task: "Install nginx", Status: "changed",
				LastDiff: "--- before\n+++ after", LastRunAt: record.StartedAt},
			{Target: "home", Host: "web2", Task: "Install nginx", Status: "ok",
				LastRunAt: record.StartedAt},
		},
	}); err != nil {
		t.Fatal(err)
	}
	s := newRunTestServer(t, st, &recordingEnqueuer{})
	id := strconv.FormatUint(record.ID, 10)

	type taskRow struct {
		ID     uint64 `json:"id"`
		Host   string `json:"host"`
		Task   string `json:"task"`
		Status string `json:"status"`
		Diff   string `json:"diff"`
	}
	getTasks := func(path string) ([]taskRow, testLinks) {
		t.Helper()
		rec := doGet(t, s, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body %s", path, rec.Code, rec.Body.String())
		}
		return decodeList[taskRow](t, rec.Body.Bytes())
	}

	hostPath := "/api/v1/orgs/default/collections/home/playbooks/site/hosts/web1/runs/" + id + "/tasks"
	tasks, links := getTasks(hostPath + "?limit=1")
	if len(tasks) != 1 || tasks[0].Host != "web1" || tasks[0].Task != "Install nginx" ||
		tasks[0].Status != "changed" || tasks[0].Diff == "" {
		t.Fatalf("host tasks = %+v, want only the web1 nginx task with a diff", tasks)
	}
	if links.Limit != 1 || links.Self == "" {
		t.Errorf("pagination links = %+v, want an envelope", links)
	}

	allTasks, _ := getTasks(siteRunsPath + "/" + id + "/tasks")
	if len(allTasks) != 2 {
		t.Fatalf("playbook tasks = %+v, want both hosts' results", allTasks)
	}

	wrongHost := "/api/v1/orgs/default/collections/home/playbooks/site/hosts/web3/runs/" + id + "/tasks"
	if rec := doGet(t, s, wrongHost); rec.Code != http.StatusNotFound {
		t.Errorf("tasks through wrong host status = %d, want 404", rec.Code)
	}
}

func TestTriggerRunErrors(t *testing.T) {
	st := testutil.OpenDB(t, "api-trigger-run-errors")
	defer st.Close()

	// A malformed body must be rejected before a run record is created.
	bad := newRunTestServer(t, st, &recordingEnqueuer{})
	if rec := postJSON(t, bad, siteRunsPath, `{"comment":`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body status = %d, want 400", rec.Code)
	}
	if rec := postJSON(t, bad,
		"/api/v1/orgs/default/collections/home/playbooks/ghost/runs", `{}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown playbook status = %d, want 404", rec.Code)
	}

	// Without an enqueuer, trigger endpoints report that they are unavailable.
	none := newRunTestServer(t, st, nil)
	if rec := postJSON(t, none, siteRunsPath, `{}`, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no enqueuer status = %d, want 503", rec.Code)
	}

	// A queue failure still returns the queue error.
	failing := newRunTestServer(t, st, &recordingEnqueuer{err: errors.New("river down")})
	if rec := postJSON(t, failing, siteRunsPath, `{}`, nil); rec.Code != http.StatusInternalServerError {
		t.Errorf("enqueue failure status = %d, want 500", rec.Code)
	}
}

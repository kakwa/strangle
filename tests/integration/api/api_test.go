package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

// testProjects is the standard test configuration: two server-global
// projects, "home" and "edge". Several tests check that their data does not
// leak into each other.
var testProjects = []cfg.ProjectConfig{
	{
		Name: "home",
		Playbooks: []cfg.PlaybookConfig{
			{Name: "site", Playbook: "site.yml", Inventory: "inventory.ini"},
			{Name: "other", Playbook: "other.yml", Inventory: "inventory.ini"},
		},
	},
	{
		Name: "edge",
		Playbooks: []cfg.PlaybookConfig{
			{Name: "site", Playbook: "site.yml", Inventory: "inventory.ini"},
		},
	},
}

// newProjectServer builds a server with both test projects over the store.
func newProjectServer(st store.Store) *api.Server {
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop())
}

// seedRunAt persists one successful run for a project/playbook/host triple.
func seedRunAt(t *testing.T, st store.Store, project, playbook, host string, started time.Time) {
	t.Helper()
	if err := st.SaveRun(context.Background(), store.RunInput{
		Run: store.RunRecord{
			Project: project, Playbook: playbook, StartedAt: started,
			FinishedAt: started.Add(time.Second), Success: true, Hosts: 1,
		},
		Hosts: []store.HostRunRecord{{Host: host, Status: "ok", Ok: 1}},
	}); err != nil {
		t.Fatalf("SaveRun() error: %v", err)
	}
}

func TestVersionedRoutesAndFlatAliases(t *testing.T) {
	// This test needs no database: it only exercises routing and public docs.
	s := api.New("test", nil, nil, nil, nil, nil, nil, nil, "", zap.NewNop())

	rec := doGet(t, s, "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/health: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var health map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || health["status"] != "ok" {
		t.Fatalf("health = %q (%v), want status ok", rec.Body.String(), err)
	}

	rec = doGet(t, s, "/api/v1/openapi.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/openapi.json: status = %d, body %s", rec.Code, rec.Body.String())
	}

	// Every flat alias of a versioned endpoint, every org-era route and
	// every removed endpoint must fall through to the SPA instead of
	// answering as an API route.
	for _, path := range []string{
		"/api/health", "/api/me", "/api/login", "/api/logout",
		"/api/runs", "/api/v1/runs", "/api/run", "/api/v1/run",
		"/api/stats", "/api/v1/stats", "/api/hosts", "/api/v1/hosts",
		"/api/playbooks", "/api/workers", "/api/sync", "/api/v1/sync",
		"/api/hostkeys", "/api/v1/hostkeys", "/api/ssh/stats", "/api/hostkeys/accept",
		"/api/v1/orgs",
		"/api/v1/orgs/default/projects/home/runs",
		"/api/v1/orgs/default/projects/home/stats",
		"/api/v1/orgs/default/projects/home/ssh/stats",
	} {
		assertAPIGone(t, doGet(t, s, path), "GET "+path)
	}
	for _, path := range []string{
		"/api/run", "/api/v1/run", "/api/sync", "/api/v1/sync",
		"/api/v1/orgs",
		"/api/v1/orgs/default/projects/home/run",
		"/api/v1/orgs/default/projects/home/sync",
		"/api/v1/orgs/default/projects/home/hostkeys/accept",
		"/api/v1/orgs/default/projects/home/hostkeys/reject",
	} {
		assertAPIGone(t, postJSON(t, s, path, `{}`, nil), "POST "+path)
	}
	assertAPIGone(t, deleteWith(t, s, "/api/tokens/ci", nil), "DELETE /api/tokens/ci")
}

func TestOpenAPISpecIsVersionedOnly(t *testing.T) {
	s := api.New("test", nil, nil, nil, nil, nil, nil, nil, "", zap.NewNop())
	rec := doGet(t, s, "/api/v1/openapi.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q, want application/json", ct)
	}
	var doc struct {
		OpenAPI string                     `json:"openapi"`
		Paths   map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") {
		t.Errorf("openapi = %q, want an OpenAPI 3 document", doc.OpenAPI)
	}
	for _, path := range []string{
		"/api/v1/health", "/api/v1/login",
		"/api/v1/projects", "/api/v1/projects/{project}",
		"/api/v1/projects/{project}/hook",
	} {
		if _, ok := doc.Paths[path]; !ok {
			t.Errorf("spec is missing %s", path)
		}
	}
	for _, path := range []string{"/api/health", "/api/runs", "/api/stats", "/api/v1/orgs"} {
		if _, ok := doc.Paths[path]; ok {
			t.Errorf("spec still advertises removed path %s", path)
		}
	}
}

func TestProjectResources(t *testing.T) {
	st := testutil.OpenDB(t, "server")
	s := newProjectServer(st)

	// Both projects are server-global: one flat list, in name order.
	rec := doGet(t, s, "/api/v1/projects")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/projects: status = %d, body %s", rec.Code, rec.Body.String())
	}
	projects, _ := decodeList[projectInfo](t, rec.Body.Bytes())
	if len(projects) != 2 || projects[0].Name != "edge" || projects[1].Name != "home" {
		t.Fatalf("projects = %+v, want edge and home in order", projects)
	}
	if len(projects[1].Playbooks) != 2 {
		t.Errorf("home playbooks = %+v, want two", projects[1].Playbooks)
	}

	// The project detail carries its playbooks and its sub-resource links.
	rec = doGet(t, s, "/api/v1/projects/edge")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET project: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Name      string            `json:"name"`
		Playbooks []playbookInfo    `json:"playbooks"`
		Links     map[string]string `json:"links"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode project: %v", err)
	}
	if detail.Name != "edge" || len(detail.Playbooks) != 1 {
		t.Errorf("project = %+v, want edge with one playbook", detail)
	}
	wantLinks := map[string]string{
		"hosts":     "/api/v1/projects/edge/hosts",
		"playbooks": "/api/v1/projects/edge/playbooks",
		"tokens":    "/api/v1/projects/edge/tokens",
		"secrets":   "/api/v1/projects/edge/secrets",
		"hook":      "/api/v1/projects/edge/hook",
	}
	if len(detail.Links) != len(wantLinks) {
		t.Fatalf("links = %+v, want exactly %+v", detail.Links, wantLinks)
	}
	for name, want := range wantLinks {
		if detail.Links[name] != want {
			t.Errorf("link %q = %q, want %q", name, detail.Links[name], want)
		}
	}

	for _, path := range []string{
		"/api/v1/projects/nope",
		"/api/v1/projects/nope/hosts",
	} {
		if rec := doGet(t, s, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404 (body %s)", path, rec.Code, rec.Body.String())
		}
	}
}

func TestProjectScopedResources(t *testing.T) {
	st := testutil.OpenDB(t, "server")
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	seedRunAt(t, st, "edge", "site", "web1", base)
	seedRunAt(t, st, "home", "site", "web1", base.Add(time.Hour))
	seedRunAt(t, st, "home", "site", "web1", base.Add(2*time.Hour))
	seedRunAt(t, st, "home", "other", "db1", base.Add(3*time.Hour))
	// A newer run in a different project must not consume the scoped
	// endpoint's limit.
	seedRunAt(t, st, "edge", "site", "web1", base.Add(4*time.Hour))
	s := newProjectServer(st)

	hostNames := func(path string) []string {
		t.Helper()
		rec := doGet(t, s, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body %s", path, rec.Code, rec.Body.String())
		}
		hosts, _ := decodeList[store.HostRecord](t, rec.Body.Bytes())
		names := make([]string, 0, len(hosts))
		for _, h := range hosts {
			if h.Project != "home" && h.Project != "edge" {
				t.Errorf("host %+v has an unexpected project", h)
			}
			names = append(names, h.Project+"/"+h.Name)
		}
		return names
	}

	homeHosts := hostNames("/api/v1/projects/home/hosts")
	if len(homeHosts) != 2 {
		t.Errorf("home hosts = %v, want web1 and db1", homeHosts)
	}
	edgeHosts := hostNames("/api/v1/projects/edge/hosts")
	if len(edgeHosts) != 1 || edgeHosts[0] != "edge/web1" {
		t.Errorf("edge hosts = %v, want only edge/web1", edgeHosts)
	}

	rec := doGet(t, s, "/api/v1/projects/home/playbooks")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET playbooks: status = %d, body %s", rec.Code, rec.Body.String())
	}
	pbs, _ := decodeList[playbookInfo](t, rec.Body.Bytes())
	if len(pbs) != 2 {
		t.Fatalf("playbooks = %+v, want two home playbooks and no other project", pbs)
	}
	byName := map[string]playbookInfo{}
	for _, pb := range pbs {
		byName[pb.Name] = pb
	}
	if byName["site"].LastStatus != "ok" || byName["site"].LastRunAt == nil || byName["site"].LastRunID == 0 {
		t.Errorf("site playbook = %+v, want last_status ok with a run time", byName["site"])
	}
	if byName["site"].Hosts != 1 || byName["site"].FailedHosts != 0 {
		t.Errorf("site playbook = %+v, want host counts from the latest run", byName["site"])
	}
	if byName["other"].LastStatus != "ok" {
		t.Errorf("other playbook = %+v, want last_status ok", byName["other"])
	}

	hostRuns := func(path string) []store.HostRunRecord {
		t.Helper()
		rec := doGet(t, s, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body %s", path, rec.Code, rec.Body.String())
		}
		runs, _ := decodeList[store.HostRunRecord](t, rec.Body.Bytes())
		return runs
	}
	homeRuns := hostRuns("/api/v1/projects/home/playbooks/site/hosts/web1/runs")
	if len(homeRuns) != 2 {
		t.Fatalf("home site/web1 runs = %+v, want two", homeRuns)
	}
	for _, run := range homeRuns {
		if run.Project != "home" || run.Playbook != "site" || run.Host != "web1" {
			t.Errorf("host run = %+v, want home/site/web1", run)
		}
	}
	if got := hostRuns("/api/v1/projects/home/playbooks/site/hosts/web1/runs?limit=1"); len(got) != 1 {
		t.Errorf("limit=1: got %d runs, want 1", len(got))
	}
	if got := hostRuns("/api/v1/projects/home/playbooks/site/hosts/db1/runs"); len(got) != 0 {
		t.Errorf("db1 under site = %+v, want no runs", got)
	}
	edgeRuns := hostRuns("/api/v1/projects/edge/playbooks/site/hosts/web1/runs")
	if len(edgeRuns) != 2 {
		t.Fatalf("edge site/web1 runs = %+v, want two", edgeRuns)
	}
	for _, run := range edgeRuns {
		if run.Project != "edge" || run.Playbook != "site" || run.Host != "web1" {
			t.Errorf("edge host run = %+v, want edge/site/web1", run)
		}
	}

	for _, path := range []string{
		"/api/v1/projects/home/playbooks/nope/hosts/web1/runs",
		"/api/v1/projects/nope/playbooks/site/hosts/web1/runs",
	} {
		if rec := doGet(t, s, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404 (body %s)", path, rec.Code, rec.Body.String())
		}
	}
}

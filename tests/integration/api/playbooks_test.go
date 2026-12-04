package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

func newPlaybookFileServer(t *testing.T, dir string) *api.Server {
	t.Helper()
	projects := []cfg.ProjectConfig{{
		Name: "home",
		Playbooks: []cfg.PlaybookConfig{{
			Name:       "site",
			Playbook:   "site.yml",
			Inventory:  "inventory.ini",
			WorkingDir: dir,
		}},
	}}
	st := testutil.OpenDB(t, "playbook-files")
	apr := ansible_playbook_wrapper.NewAnsible(projects, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop())
}

func TestProjectPlaybooksHostCounts(t *testing.T) {
	st := testutil.OpenDB(t, "playbook-host-counts")
	finished := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	if err := st.SaveRun(context.Background(), store.RunInput{
		Run: store.RunRecord{
			Project: "home", Playbook: "site", StartedAt: finished.Add(-time.Minute),
			FinishedAt: finished, Success: false, Hosts: 5, FailedHosts: 2,
		},
	}); err != nil {
		t.Fatal(err)
	}
	s := newProjectServer(st)

	rec := doGet(t, s, "/api/v1/projects/home/playbooks")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET playbooks: status = %d, body %s", rec.Code, rec.Body.String())
	}
	pbs, _ := decodeList[playbookInfo](t, rec.Body.Bytes())
	byName := map[string]playbookInfo{}
	for _, pb := range pbs {
		byName[pb.Name] = pb
	}
	if got := byName["site"]; got.Hosts != 5 || got.FailedHosts != 2 {
		t.Errorf("site playbook = %+v, want 2 failed out of 5 hosts", got)
	}
	if got := byName["other"]; got.Hosts != 0 || got.FailedHosts != 0 {
		t.Errorf("other playbook = %+v, want no run counts", got)
	}
}

// TestProjectPlaybooksUnreachableStatus pins the status the playbooks list
// reports for a run whose hosts ansible could not reach at all: it is
// "unreachable", not "failed", and the unreachable count is exposed so the
// UI can show "0 of N hosts reachable" instead of a green OK badge.
func TestProjectPlaybooksUnreachableStatus(t *testing.T) {
	st := testutil.OpenDB(t, "playbook-unreachable-status")
	finished := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	runs := []store.RunRecord{
		// Every host unreachable: the whole run failed before any task ran.
		{Project: "home", Playbook: "site", StartedAt: finished.Add(-time.Minute),
			FinishedAt: finished, ExitCode: 4, Success: false,
			Hosts: 1, FailedHosts: 0, UnreachableHosts: 1},
		// Mixed outcome: some hosts failed, some unreachable. The run is
		// "failed"; the unreachable count is still reported.
		{Project: "home", Playbook: "other", StartedAt: finished.Add(-2 * time.Minute),
			FinishedAt: finished, ExitCode: 4, Success: false,
			Hosts: 3, FailedHosts: 1, UnreachableHosts: 1},
	}
	for _, r := range runs {
		if err := st.SaveRun(context.Background(), store.RunInput{Run: r}); err != nil {
			t.Fatal(err)
		}
	}
	s := newProjectServer(st)

	rec := doGet(t, s, "/api/v1/projects/home/playbooks")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET playbooks: status = %d, body %s", rec.Code, rec.Body.String())
	}
	pbs, _ := decodeList[playbookInfo](t, rec.Body.Bytes())
	byName := map[string]playbookInfo{}
	for _, pb := range pbs {
		byName[pb.Name] = pb
	}
	if got := byName["site"]; got.LastStatus != "unreachable" || got.UnreachableHosts != 1 || got.FailedHosts != 0 {
		t.Errorf("site playbook = %+v, want last_status=unreachable with 1 of 1 hosts unreachable", got)
	}
	if got := byName["other"]; got.LastStatus != "failed" || got.UnreachableHosts != 1 || got.FailedHosts != 1 {
		t.Errorf("other playbook = %+v, want last_status=failed with 1 failed and 1 unreachable host", got)
	}
}

func TestPlaybookFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "site.yml"), []byte("- name: Configure site\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "inventory.ini"), []byte("[web]\nweb-01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newPlaybookFileServer(t, dir)

	const base = "/api/v1/projects/home/playbooks/site/files/"
	for _, tc := range []struct {
		name, path, wantContent string
	}{
		{name: "playbook", path: "playbook", wantContent: "- name: Configure site\n"},
		{name: "inventory", path: "inventory", wantContent: "[web]\nweb-01\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doGet(t, s, base+tc.path)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
			}
			var got struct {
				Playbook string `json:"playbook"`
				Kind     string `json:"kind"`
				Path     string `json:"path"`
				Content  string `json:"content"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Playbook != "site" || got.Kind != tc.path {
				t.Errorf("identity = %q/%q, want site/%s", got.Playbook, got.Kind, tc.path)
			}
			if got.Path != map[string]string{
				"playbook": "site.yml", "inventory": "inventory.ini",
			}[tc.path] {
				t.Errorf("path = %q", got.Path)
			}
			if got.Content != tc.wantContent {
				t.Errorf("content = %q, want %q", got.Content, tc.wantContent)
			}
		})
	}

	t.Run("unknown kind", func(t *testing.T) {
		if rec := doGet(t, s, base+"secrets"); rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("unknown playbook", func(t *testing.T) {
		rec := doGet(t, s, "/api/v1/projects/home/playbooks/ghost/files/playbook")
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404", rec.Code)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		if err := os.Remove(filepath.Join(dir, "site.yml")); err != nil {
			t.Fatal(err)
		}
		if rec := doGet(t, s, base+"playbook"); rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404", rec.Code)
		}
	})
}

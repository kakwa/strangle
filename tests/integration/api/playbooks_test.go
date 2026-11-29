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
	targets := []cfg.TargetConfig{{
		Name: "home",
		Playbooks: []cfg.PlaybookConfig{{
			Name:       "site",
			Playbook:   "site.yml",
			Inventory:  "inventory.ini",
			WorkingDir: dir,
		}},
	}}
	st := testutil.OpenDB(t, "playbook-files")
	apr := ansible_playbook_wrapper.NewAnsible(targets, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop())
}

func TestCollectionPlaybooksHostCounts(t *testing.T) {
	st := testutil.OpenDB(t, "playbook-host-counts")
	finished := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	if err := st.SaveRun(context.Background(), store.RunInput{
		Run: store.RunRecord{
			Target: "home", Playbook: "site", StartedAt: finished.Add(-time.Minute),
			FinishedAt: finished, Success: false, Hosts: 5, FailedHosts: 2,
		},
	}); err != nil {
		t.Fatal(err)
	}
	s := newOrgServer(st)

	rec := doGet(t, s, "/api/v1/orgs/default/collections/home/playbooks")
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

func TestPlaybookFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "site.yml"), []byte("- name: Configure site\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "inventory.ini"), []byte("[web]\nweb-01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newPlaybookFileServer(t, dir)

	const base = "/api/v1/orgs/default/collections/home/playbooks/site/files/"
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
		rec := doGet(t, s, "/api/v1/orgs/default/collections/home/playbooks/ghost/files/playbook")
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

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

// newAccessTestServer builds an authenticated server with the two
// server-global test projects and the supplied membership store.
func newAccessTestServer(st store.Store, users auth.UserStore, tokens auth.TokenStore, access auth.ProjectAccess, opts ...api.Option) *api.Server {
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	opts = append([]api.Option{api.WithProjectAccess(access)}, opts...)
	return api.New("test", apr, st, nil, nil, nil, users, tokens, "", zap.NewNop(), opts...)
}

func TestProjectRestrictions(t *testing.T) {
	st := testutil.OpenDB(t, "server")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	seedRunAt(t, st, "home", "site", "web1", base)
	seedRunAt(t, st, "edge", "site", "web1", base.Add(time.Hour))
	seedUser(t, st.Users(), "alice", "pw")
	access := st.Access()
	if err := access.Add(context.Background(), "alice", "edge"); err != nil {
		t.Fatalf("Add(): %v", err)
	}
	s := newAccessTestServer(st, st.Users(), st.Tokens(), access)
	cookie := loginCookie(t, s, "alice", "pw")
	h := map[string]string{"Cookie": cookie.String()}

	// Only the project alice belongs to is listed.
	rec := getWith(t, s, "/api/v1/projects", h)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET projects: status = %d, body %s", rec.Code, rec.Body.String())
	}
	projects, _ := decodeList[projectInfo](t, rec.Body.Bytes())
	if len(projects) != 1 || projects[0].Name != "edge" {
		t.Fatalf("visible projects = %+v, want only edge", projects)
	}

	// Scoped resources follow the same membership rules.
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/api/v1/projects/home", http.StatusForbidden},
		{"/api/v1/projects/edge", http.StatusOK},
		{"/api/v1/projects/home/hosts", http.StatusForbidden},
		{"/api/v1/projects/edge/hosts", http.StatusOK},
		{"/api/v1/projects/home/playbooks", http.StatusForbidden},
		{"/api/v1/projects/edge/playbooks", http.StatusOK},
		{"/api/v1/projects/home/playbooks/site/hosts/web1/runs", http.StatusForbidden},
		{"/api/v1/projects/edge/playbooks/site/hosts/web1/runs", http.StatusOK},
		{"/api/v1/projects/home/hostkeys", http.StatusForbidden},
		{"/api/v1/projects/edge/hostkeys", http.StatusOK},
	} {
		if rec := getWith(t, s, tc.path, h); rec.Code != tc.code {
			t.Errorf("GET %s: status = %d, want %d (body %s)", tc.path, rec.Code, tc.code, rec.Body.String())
		}
	}

	// Even a project the user may see cannot expose another project's
	// data: the data query is filtered by the project in the URL.
	rec = getWith(t, s, "/api/v1/projects/edge/hosts", h)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "home") {
		t.Errorf("edge hosts = %s, want only edge hosts", rec.Body.String())
	}
	rec = getWith(t, s, "/api/v1/projects/edge/playbooks/site/hosts/web1/runs", h)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "home") {
		t.Errorf("edge host runs = %s, want only edge runs", rec.Body.String())
	}

	// Host-key decisions are scoped too. The access check runs before SSH
	// availability checks, so a foreign project is denied with 403.
	patch := `[{"op":"replace","path":"/status","value":"approved"}]`
	foreign := "/api/v1/projects/home/hosts/web1"
	if rec := patchJSON(t, s, foreign, patch, h); rec.Code != http.StatusForbidden {
		t.Errorf("PATCH foreign host = %d, want %d", rec.Code, http.StatusForbidden)
	}
	allowed := "/api/v1/projects/edge/hosts/web1"
	if rec := patchJSON(t, s, allowed, patch, h); rec.Code != http.StatusBadRequest {
		t.Errorf("PATCH allowed host without SSH = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestScopedTokenCannotEscapeMemberships(t *testing.T) {
	st := testutil.OpenDB(t, "server")
	seedUser(t, st.Users(), "alice", "pw")
	access := st.Access()
	if err := access.Add(context.Background(), "alice", "edge"); err != nil {
		t.Fatalf("Add(): %v", err)
	}
	s := newAccessTestServer(st, st.Users(), st.Tokens(), access)

	homeRaw, _, err := st.Tokens().Create(context.Background(), "alice", "home", "home-token", 0)
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	edgeRaw, _, err := st.Tokens().Create(context.Background(), "alice", "edge", "edge-token", 0)
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	homeH := map[string]string{"Authorization": "Bearer " + homeRaw}
	edgeH := map[string]string{"Authorization": "Bearer " + edgeRaw}

	// A token scoped to a project the user is not a member of is useless,
	// and a valid scope cannot be used to reach a sibling project.
	for _, tc := range []struct {
		path    string
		headers map[string]string
	}{
		{"/api/v1/projects/home/hosts", homeH},
		{"/api/v1/projects/home/hosts", edgeH},
		{"/api/v1/projects/edge/hosts", homeH},
	} {
		if rec := getWith(t, s, tc.path, tc.headers); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with scoped token: status = %d, want %d (body %s)", tc.path, rec.Code, http.StatusForbidden, rec.Body.String())
		}
	}
	if rec := getWith(t, s, "/api/v1/projects/edge/hosts", edgeH); rec.Code != http.StatusOK {
		t.Errorf("GET edge hosts with edge token = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestNoMembershipsMeansUnrestricted(t *testing.T) {
	st := testutil.OpenDB(t, "server")
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	seedRunAt(t, st, "home", "site", "web1", base)
	seedRunAt(t, st, "edge", "site", "web1", base.Add(time.Hour))
	seedUser(t, st.Users(), "bob", "pw")
	s := newAccessTestServer(st, st.Users(), st.Tokens(), st.Access())
	cookie := loginCookie(t, s, "bob", "pw")
	h := map[string]string{"Cookie": cookie.String()}

	rec := getWith(t, s, "/api/v1/projects", h)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET projects: status = %d, body %s", rec.Code, rec.Body.String())
	}
	projects, _ := decodeList[projectInfo](t, rec.Body.Bytes())
	if len(projects) != 2 {
		t.Errorf("projects = %+v, want both projects while no membership is configured", projects)
	}
	for _, path := range []string{
		"/api/v1/projects/home/hosts",
		"/api/v1/projects/edge/hosts",
	} {
		if rec := getWith(t, s, path, h); rec.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want %d", path, rec.Code, http.StatusOK)
		}
	}
}

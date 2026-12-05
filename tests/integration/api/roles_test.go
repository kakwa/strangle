package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

// newRolesTestServer builds an auth-on server with the given role settings
// over the standard test projects. The users table carries alice (admin),
// bob (user), carol (viewer default), dave (secret-manager) and bot
// (machine); the role settings decide what each of them may do.
func newRolesTestServer(t *testing.T, rs *auth.RoleSettings) *api.Server {
	t.Helper()
	st := testutil.OpenDB(t, "roles")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	seedUser(t, st.Users(), "alice", "s3cret")
	seedUser(t, st.Users(), "bob", "s3cret")
	seedUser(t, st.Users(), "carol", "s3cret")
	seedUser(t, st.Users(), "dave", "s3cret")
	seedUser(t, st.Users(), "bot", "s3cret")
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, st.Users(), st.Tokens(), "", zap.NewNop(),
		api.WithRoles(rs))
}

// meRole fetches /api/v1/me with the cookie and returns the reported role.
func meRole(t *testing.T, s *api.Server, c *http.Cookie) string {
	t.Helper()
	rec := getWith(t, s, "/api/v1/me", map[string]string{"Cookie": c.String()})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var me struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&me); err != nil {
		t.Fatalf("decode /api/v1/me: %v", err)
	}
	return me.Role
}

// TestRoleSettingsGateRoutes walks the route table with one identity per
// role and checks that each role reaches exactly its own tier: viewer reads
// everything but writes nothing, machine reaches the ticker and the sync
// hook but nothing user-gated, user triggers runs and edits hosts,
// secret-manager manages secrets and SSH keys, and admin additionally
// manages tokens.
func TestRoleSettingsGateRoutes(t *testing.T) {
	rs, err := auth.NewRoleSettings("viewer",
		map[string]string{"alice": "admin", "bob": "user",
			"dave": "secret-manager", "bot": "machine"}, nil)
	if err != nil {
		t.Fatalf("NewRoleSettings() error: %v", err)
	}
	s := newRolesTestServer(t, rs)

	cookies := map[string]*http.Cookie{}
	for _, user := range []string{"alice", "bob", "carol", "dave", "bot"} {
		cookies[user] = loginCookie(t, s, user, "s3cret")
	}
	if got := meRole(t, s, cookies["alice"]); got != "admin" {
		t.Errorf("alice role = %q, want admin", got)
	}
	if got := meRole(t, s, cookies["bob"]); got != "user" {
		t.Errorf("bob role = %q, want user", got)
	}
	if got := meRole(t, s, cookies["carol"]); got != "viewer" {
		t.Errorf("carol role = %q, want viewer (the default)", got)
	}
	if got := meRole(t, s, cookies["dave"]); got != "secret-manager" {
		t.Errorf("dave role = %q, want secret-manager", got)
	}
	if got := meRole(t, s, cookies["bot"]); got != "machine" {
		t.Errorf("bot role = %q, want machine", got)
	}

	// Read routes stay open to every authenticated role.
	for user, c := range cookies {
		if rec := getWith(t, s, "/api/v1/projects", map[string]string{"Cookie": c.String()}); rec.Code != http.StatusOK {
			t.Errorf("%s: GET projects = %d, want %d", user, rec.Code, http.StatusOK)
		}
	}

	// Viewer: the user-gated and admin-gated writes are refused with 403.
	carol := map[string]string{"Cookie": cookies["carol"].String()}
	for _, tc := range []struct {
		method, path string
		body         string
	}{
		{"POST", "/api/v1/projects/home/playbooks/site/runs", `{}`},
		{"PATCH", "/api/v1/projects/home/hosts/web1", `{"comment":"hi"}`},
		{"POST", "/api/v1/projects/home/hook", `{}`},
		{"POST", "/api/v1/projects/home/secrets", `{"name":"db_password","value":"x"}`},
		{"PUT", "/api/v1/projects/home/secrets/db_password", `{"value":"x"}`},
		{"POST", "/api/v1/projects/home/secrets/db_password/rotate", `{}`},
		{"POST", "/api/v1/projects/home/tokens", `{"name":"ci"}`},
		{"DELETE", "/api/v1/projects/home/tokens/ci", ""},
		{"POST", "/api/v1/projects/home/ssh-keys", `{"name":"k","private_key":"x"}`},
		{"DELETE", "/api/v1/projects/home/ssh-keys/k", ""},
	} {
		rec := request(t, s, tc.method, tc.path, tc.body, carol)
		if rec.Code != http.StatusForbidden {
			t.Errorf("carol %s %s: status = %d, want %d (body %s)",
				tc.method, tc.path, rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "insufficient role") {
			t.Errorf("carol %s %s: body %q should name the insufficient-role gate",
				tc.method, tc.path, rec.Body.String())
		}
	}

	// The hook gate's 403 names both admitted roles.
	rec := postJSON(t, s, "/api/v1/projects/home/hook", `{}`, carol)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "user or machine") {
		t.Errorf("carol POST hook: status = %d, body %q, want 403 naming 'user or machine'",
			rec.Code, rec.Body.String())
	}

	// Machine: reads like a viewer, reaches the ticker and the sync hook,
	// but nothing user-gated.
	bot := map[string]string{"Cookie": cookies["bot"].String()}
	if rec := getWith(t, s, "/api/v1/projects", bot); rec.Code != http.StatusOK {
		t.Errorf("bot GET projects: status = %d, want %d", rec.Code, http.StatusOK)
	}
	// The hook passes the role gate: with no syncer wired the handler then
	// answers 404, not 403.
	if rec := postJSON(t, s, "/api/v1/projects/home/hook", `{}`, bot); rec.Code != http.StatusNotFound {
		t.Errorf("bot POST hook: status = %d, want %d past the role gate (body %s)",
			rec.Code, http.StatusNotFound, rec.Body.String())
	}
	// The ticker passes the gates: an unknown UUID is a 404 from the
	// handler, not a 403 from a gate.
	if rec := postJSON(t, s, "/api/v1/ticker/00000000-0000-0000-0000-000000000000", `{"client":"bot"}`, bot); rec.Code != http.StatusNotFound {
		t.Errorf("bot POST ticker: status = %d, want %d past the gates (body %s)",
			rec.Code, http.StatusNotFound, rec.Body.String())
	}
	for _, tc := range []struct {
		method, path string
		body         string
	}{
		{"POST", "/api/v1/projects/home/playbooks/site/runs", `{}`},
		{"PATCH", "/api/v1/projects/home/hosts/web1", `{"comment":"hi"}`},
		{"POST", "/api/v1/projects/home/secrets", `{"name":"x","value":"y"}`},
	} {
		rec := request(t, s, tc.method, tc.path, tc.body, bot)
		if rec.Code != http.StatusForbidden {
			t.Errorf("bot %s %s: status = %d, want %d (body %s)",
				tc.method, tc.path, rec.Code, http.StatusForbidden, rec.Body.String())
		}
	}

	// User: run triggers pass the gate (the server then reports that run
	// triggering is unavailable because no enqueuer is wired), but secret,
	// token and SSH key management still needs secret-manager or admin.
	bob := map[string]string{"Cookie": cookies["bob"].String()}
	rec = postJSON(t, s, "/api/v1/projects/home/playbooks/site/runs", `{}`, bob)
	if rec.Code == http.StatusForbidden {
		t.Errorf("bob POST runs: status = %d, want past the role gate (body %s)",
			rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("bob POST runs: status = %d, want %d (no enqueuer in tests, body %s)",
			rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	rec = patchJSON(t, s, "/api/v1/projects/home/hosts/web1", `{"comment":"hi"}`, bob)
	if rec.Code == http.StatusForbidden {
		t.Errorf("bob PATCH host: status = %d, want past the role gate (body %s)",
			rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		method, path string
		body         string
	}{
		{"POST", "/api/v1/projects/home/secrets", `{"name":"db_password","value":"x"}`},
		{"POST", "/api/v1/projects/home/tokens", `{"name":"ci"}`},
		{"POST", "/api/v1/projects/home/ssh-keys", `{"name":"k","private_key":"x"}`},
	} {
		rec := request(t, s, tc.method, tc.path, tc.body, bob)
		if rec.Code != http.StatusForbidden {
			t.Errorf("bob %s %s: status = %d, want %d (body %s)",
				tc.method, tc.path, rec.Code, http.StatusForbidden, rec.Body.String())
		}
	}

	// Secret-manager: secrets and SSH keys pass the gate; tokens do not.
	dave := map[string]string{"Cookie": cookies["dave"].String()}
	rec = postJSON(t, s, "/api/v1/projects/home/secrets",
		`{"name":"db_password","value":"hunter2"}`, dave)
	if rec.Code != http.StatusCreated {
		t.Errorf("dave POST secrets: status = %d, want %d (body %s)",
			rec.Code, http.StatusCreated, rec.Body.String())
	}
	// Unparseable key material is rejected by the handler (400) — the
	// request already passed the role gate.
	rec = postJSON(t, s, "/api/v1/projects/home/ssh-keys",
		`{"name":"k","private_key":"not-a-key"}`, dave)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("dave POST ssh-keys: status = %d, want %d past the role gate (body %s)",
			rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	rec = postJSON(t, s, "/api/v1/projects/home/tokens", `{"name":"ci"}`, dave)
	if rec.Code != http.StatusForbidden {
		t.Errorf("dave POST tokens: status = %d, want %d (body %s)",
			rec.Code, http.StatusForbidden, rec.Body.String())
	}

	// Admin: the gated writes succeed.
	alice := map[string]string{"Cookie": cookies["alice"].String()}
	rec = postJSON(t, s, "/api/v1/projects/home/secrets",
		`{"name":"other_secret","value":"hunter2"}`, alice)
	if rec.Code != http.StatusCreated {
		t.Errorf("alice POST secrets: status = %d, want %d (body %s)",
			rec.Code, http.StatusCreated, rec.Body.String())
	}
	rec = postJSON(t, s, "/api/v1/projects/home/tokens", `{"name":"ci"}`, alice)
	if rec.Code != http.StatusCreated {
		t.Errorf("alice POST tokens: status = %d, want %d (body %s)",
			rec.Code, http.StatusCreated, rec.Body.String())
	}
}

// TestRolesNotConfiguredStaysUnrestricted documents the pre-role behavior:
// authentication is on, but without role settings every identity is admin.
func TestRolesNotConfiguredStaysUnrestricted(t *testing.T) {
	st := testutil.OpenDB(t, "roles")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	seedUser(t, st.Users(), "carol", "s3cret")
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	s := api.New("test", apr, st, nil, nil, nil, st.Users(), st.Tokens(), "", zap.NewNop())

	c := loginCookie(t, s, "carol", "s3cret")
	if got := meRole(t, s, c); got != "admin" {
		t.Errorf("carol role = %q, want admin (roles not configured)", got)
	}
	rec := postJSON(t, s, "/api/v1/projects/home/secrets",
		`{"name":"db_password","value":"hunter2"}`, map[string]string{"Cookie": c.String()})
	if rec.Code != http.StatusCreated {
		t.Errorf("carol POST secrets without role settings: status = %d, want %d (body %s)",
			rec.Code, http.StatusCreated, rec.Body.String())
	}
}

// TestOpenModeStaysAdmin checks the auth-off fallback: with no users the
// server runs open and every request is admin, so the role gates never
// restrict an open deployment.
func TestOpenModeStaysAdmin(t *testing.T) {
	st := testutil.OpenDB(t, "roles")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rs, err := auth.NewRoleSettings("viewer", nil, nil)
	if err != nil {
		t.Fatalf("NewRoleSettings() error: %v", err)
	}
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	s := api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop(), api.WithRoles(rs))

	rec := postJSON(t, s, "/api/v1/projects/home/secrets",
		`{"name":"db_password","value":"hunter2"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Errorf("open-mode POST secrets: status = %d, want %d (body %s)",
			rec.Code, http.StatusCreated, rec.Body.String())
	}
}

// TestBearerTokenRoleResolvesOwner checks that a user token carries the
// owner's role on every request, as resolved by the settings: bob's token
// passes the user gate but is refused at the admin gate.
func TestBearerTokenRoleResolvesOwner(t *testing.T) {
	rs, err := auth.NewRoleSettings("viewer", map[string]string{"bob": "user"}, nil)
	if err != nil {
		t.Fatalf("NewRoleSettings() error: %v", err)
	}
	st := testutil.OpenDB(t, "roles")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// Seed bob as a user so the server turns authentication on (with an empty
	// user store it runs open and forces every identity to admin).
	seedUser(t, st.Users(), "bob", "s3cret")
	// Seed bob's token directly: creating one through the API needs the
	// admin role, which is exactly the gate under test.
	raw, _, err := st.Tokens().Create(context.Background(), "bob", "home", "bob-ci", time.Hour)
	if err != nil {
		t.Fatalf("Tokens().Create() error: %v", err)
	}
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	s := api.New("test", apr, st, nil, nil, nil, st.Users(), st.Tokens(), "", zap.NewNop(),
		api.WithRoles(rs))

	authz := map[string]string{"Authorization": "Bearer " + raw}
	rec := postJSON(t, s, "/api/v1/projects/home/playbooks/site/runs", `{}`, authz)
	if rec.Code == http.StatusForbidden {
		t.Errorf("bob token POST runs: status = %d, want past the role gate (body %s)",
			rec.Code, rec.Body.String())
	}
	rec = postJSON(t, s, "/api/v1/projects/home/secrets", `{"name":"x","value":"y"}`, authz)
	if rec.Code != http.StatusForbidden {
		t.Errorf("bob token POST secrets: status = %d, want %d (body %s)",
			rec.Code, http.StatusForbidden, rec.Body.String())
	}
}

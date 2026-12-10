package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/auth"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/tests/testutil"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

// newRolesTestServer builds an auth-on server with the given role settings
// over the standard test projects. The users table carries alice (admin),
// bob (user), carol (viewer default), dave (secret-manager) and bot
// (machine); the roles are stored with each account, and the role settings
// supply the default everyone else gets.
func newRolesTestServer(t GinkgoTInterface, rs *auth.RoleSettings) *api.Server {
	t.Helper()
	st := testutil.OpenDB(t, "roles")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	seedUser(t, st.Users(), "alice", "s3cret", "admin")
	seedUser(t, st.Users(), "bob", "s3cret", "user")
	seedUser(t, st.Users(), "carol", "s3cret")
	seedUser(t, st.Users(), "dave", "s3cret", "secret-manager")
	seedUser(t, st.Users(), "bot", "s3cret", "machine")
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New(&cfg.ServerConfig{Auth: cfg.AuthConfig{Local: cfg.LocalAuthConfig{Enabled: true}}},
		&controller.Controller{Applier: apr, Store: st},
		&api.Authenticator{Users: st.Users(), Tokens: st.Tokens(), Sessions: st.Sessions(), Roles: rs}, zap.NewNop())
}

// meRole fetches /api/v1/me with the cookie and returns the reported role.
func meRole(t GinkgoTInterface, s *api.Server, c *http.Cookie) string {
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

// Role Settings Route Gating walks the route table with one identity per
// role and checks that each role reaches exactly its own tier: viewer reads
// everything but writes nothing, machine reaches the ticker and the sync
// hook but nothing user-gated, user triggers runs and edits hosts,
// secret-manager manages secrets and SSH keys, and admin additionally
// manages tokens.
var _ = Describe("Role Settings Route Gating", func() {
	var s *api.Server
	var cookies map[string]*http.Cookie

	BeforeEach(func() {
		// The per-account roles live with the users; the settings only set
		// the default role for identities with no stored roles.
		rs, err := auth.NewRoleSettings("viewer", nil)
		Expect(err).ToNot(HaveOccurred())
		s = newRolesTestServer(GinkgoT(), rs)
		cookies = map[string]*http.Cookie{}
		for _, user := range []string{"alice", "bob", "carol", "dave", "bot"} {
			cookies[user] = loginCookie(GinkgoT(), s, user, "s3cret")
		}
	})

	It("reports each user's resolved role", func() {
		Expect(meRole(GinkgoT(), s, cookies["alice"])).To(Equal("admin"))
		Expect(meRole(GinkgoT(), s, cookies["bob"])).To(Equal("user"))
		Expect(meRole(GinkgoT(), s, cookies["carol"])).To(Equal("viewer"))
		Expect(meRole(GinkgoT(), s, cookies["dave"])).To(Equal("secret-manager"))
		Expect(meRole(GinkgoT(), s, cookies["bot"])).To(Equal("machine"))
	})

	It("keeps read routes open to every authenticated role", func() {
		for user, c := range cookies {
			rec := getWith(GinkgoT(), s, "/api/v1/projects", map[string]string{"Cookie": c.String()})
			Expect(rec.Code).To(Equal(http.StatusOK), "%s: GET projects", user)
		}
	})

	for _, tc := range []struct {
		method, path, body string
	}{
		{"POST", "/api/v1/projects/home/playbooks/site/runs", `{}`},
		{"PATCH", "/api/v1/projects/home/hosts/web1", `{"comment":"hi"}`},
		{"POST", "/api/v1/projects/home/hook", `{}`},
		{"POST", "/api/v1/projects/home/secrets", `{"name":"db_password","value":"x"}`},
		{"PUT", "/api/v1/projects/home/secrets/db_password", `{"value":"x"}`},
		{"POST", "/api/v1/projects/home/secrets/db_password/rotate", `{}`},
		{"POST", "/api/v1/tokens", `{"name":"ci"}`},
		{"DELETE", "/api/v1/tokens/ci", ""},
		{"POST", "/api/v1/projects/home/ssh-keys", `{"name":"k","private_key":"x"}`},
		{"DELETE", "/api/v1/projects/home/ssh-keys/k", ""},
	} {
		It("refuses carol's "+tc.method+" "+tc.path+" with 403 insufficient role", func() {
			carol := map[string]string{"Cookie": cookies["carol"].String()}
			rec := request(GinkgoT(), s, tc.method, tc.path, tc.body, carol)
			Expect(rec.Code).To(Equal(http.StatusForbidden), "body %s", rec.Body.String())
			Expect(rec.Body.String()).To(ContainSubstring("insufficient role"), tc.method+" "+tc.path)
		})
	}

	It("names the admitted roles in the hook gate's 403", func() {
		carol := map[string]string{"Cookie": cookies["carol"].String()}
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/hook", `{}`, carol)
		Expect(rec.Code).To(Equal(http.StatusForbidden))
		Expect(rec.Body.String()).To(ContainSubstring("user, secret-manager, admin or machine"))
	})

	It("lets machine read, and reach the ticker and sync hook", func() {
		bot := map[string]string{"Cookie": cookies["bot"].String()}
		Expect(getWith(GinkgoT(), s, "/api/v1/projects", bot).Code).To(Equal(http.StatusOK))
		// The hook passes the role gate: with no syncer wired the handler then
		// answers 404, not 403.
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/hook", `{}`, bot)
		Expect(rec.Code).To(Equal(http.StatusNotFound), "past the role gate: %s", rec.Body.String())
		// The ticker passes the gates: an unknown UUID is a 404 from the
		// handler, not a 403 from a gate.
		rec = postJSON(GinkgoT(), s, "/api/v1/projects/home/secret-tickers/00000000-0000-0000-0000-000000000000", `{"client":"bot"}`, bot)
		Expect(rec.Code).To(Equal(http.StatusNotFound), "past the gates: %s", rec.Body.String())
	})

	for _, tc := range []struct {
		method, path, body string
	}{
		{"POST", "/api/v1/projects/home/playbooks/site/runs", `{}`},
		{"PATCH", "/api/v1/projects/home/hosts/web1", `{"comment":"hi"}`},
		{"POST", "/api/v1/projects/home/secrets", `{"name":"x","value":"y"}`},
	} {
		It("refuses bot's "+tc.method+" "+tc.path+" with 403", func() {
			bot := map[string]string{"Cookie": cookies["bot"].String()}
			rec := request(GinkgoT(), s, tc.method, tc.path, tc.body, bot)
			Expect(rec.Code).To(Equal(http.StatusForbidden), "body %s", rec.Body.String())
		})
	}

	It("lets user trigger runs and edit hosts, but not manage secrets, tokens, or SSH keys", func() {
		bob := map[string]string{"Cookie": cookies["bob"].String()}
		// The run trigger passes the gate (the server then reports that run
		// triggering is unavailable because no enqueuer is wired).
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/playbooks/site/runs", `{}`, bob)
		Expect(rec.Code).ToNot(Equal(http.StatusForbidden))
		Expect(rec.Code).To(Equal(http.StatusServiceUnavailable), "body %s", rec.Body.String())
		rec = patchJSON(GinkgoT(), s, "/api/v1/projects/home/hosts/web1", `{"comment":"hi"}`, bob)
		Expect(rec.Code).ToNot(Equal(http.StatusForbidden))
	})

	for _, tc := range []struct {
		method, path, body string
	}{
		{"POST", "/api/v1/projects/home/secrets", `{"name":"db_password","value":"x"}`},
		{"POST", "/api/v1/tokens", `{"name":"ci"}`},
		{"POST", "/api/v1/projects/home/ssh-keys", `{"name":"k","private_key":"x"}`},
	} {
		It("refuses bob's "+tc.method+" "+tc.path+" with 403", func() {
			bob := map[string]string{"Cookie": cookies["bob"].String()}
			rec := request(GinkgoT(), s, tc.method, tc.path, tc.body, bob)
			Expect(rec.Code).To(Equal(http.StatusForbidden), "body %s", rec.Body.String())
		})
	}

	It("lets secret-manager manage secrets and SSH keys, but not tokens", func() {
		dave := map[string]string{"Cookie": cookies["dave"].String()}
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/secrets",
			`{"name":"db_password","value":"hunter2"}`, dave)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
		// Unparseable key material is rejected by the handler (400) — the
		// request already passed the role gate.
		rec = postJSON(GinkgoT(), s, "/api/v1/projects/home/ssh-keys",
			`{"name":"k","private_key":"not-a-key"}`, dave)
		Expect(rec.Code).To(Equal(http.StatusBadRequest), "past the role gate: %s", rec.Body.String())
		rec = postJSON(GinkgoT(), s, "/api/v1/tokens", `{"name":"ci"}`, dave)
		Expect(rec.Code).To(Equal(http.StatusForbidden), "body %s", rec.Body.String())
	})

	It("lets admin write secrets and tokens", func() {
		alice := map[string]string{"Cookie": cookies["alice"].String()}
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/secrets",
			`{"name":"other_secret","value":"hunter2"}`, alice)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
		rec = postJSON(GinkgoT(), s, "/api/v1/tokens", `{"name":"ci"}`, alice)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
	})
})

var _ = Describe("Roles Not Configured", func() {
	It("treats every identity as admin when roles are unset", func() {
		// Authentication is on, but without role settings every identity is
		// admin (the pre-role behavior).
		st := testutil.OpenDB(GinkgoT(), "roles")
		Expect(st.SyncProjects(context.Background(), testProjects)).To(Succeed())
		GinkgoT().Cleanup(func() { _ = st.Close() })
		seedUser(GinkgoT(), st.Users(), "carol", "s3cret")
		apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
		s := api.New(&cfg.ServerConfig{Auth: cfg.AuthConfig{Local: cfg.LocalAuthConfig{Enabled: true}}},
			&controller.Controller{Applier: apr, Store: st},
			&api.Authenticator{Users: st.Users(), Tokens: st.Tokens(), Sessions: st.Sessions()}, zap.NewNop())

		c := loginCookie(GinkgoT(), s, "carol", "s3cret")
		Expect(meRole(GinkgoT(), s, c)).To(Equal("admin"))
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/secrets",
			`{"name":"db_password","value":"hunter2"}`, map[string]string{"Cookie": c.String()})
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
	})
})

var _ = Describe("Open Mode", func() {
	It("runs admin when auth is off and roles are configured", func() {
		// auth_disable runs the server open and every request is admin, so
		// the role gates never restrict an open deployment.
		st := testutil.OpenDB(GinkgoT(), "roles")
		Expect(st.SyncProjects(context.Background(), testProjects)).To(Succeed())
		GinkgoT().Cleanup(func() { _ = st.Close() })
		rs, err := auth.NewRoleSettings("viewer", nil)
		Expect(err).ToNot(HaveOccurred())
		apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
		s := api.New(&cfg.ServerConfig{AuthDisable: true}, &controller.Controller{Applier: apr, Store: st},
			&api.Authenticator{Roles: rs}, zap.NewNop())

		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/secrets",
			`{"name":"db_password","value":"hunter2"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
	})
})

var _ = Describe("Bearer Token Role Resolution", func() {
	It("resolves the owner's role on every request", func() {
		// bob's token passes the user gate but is refused at the admin gate.
		rs, err := auth.NewRoleSettings("viewer", nil)
		Expect(err).ToNot(HaveOccurred())
		st := testutil.OpenDB(GinkgoT(), "roles")
		Expect(st.SyncProjects(context.Background(), testProjects)).To(Succeed())
		GinkgoT().Cleanup(func() { _ = st.Close() })
		// Seed bob as a user with the user role stored on the account: local
		// login is enabled, so the token resolves against the user store and
		// picks up the stored roles.
		seedUser(GinkgoT(), st.Users(), "bob", "s3cret", "user")
		// Seed bob's token directly: creating one through the API needs the
		// admin role, which is exactly the gate under test.
		raw, _, err := st.Tokens().Create(context.Background(), "bob", "bob-ci", time.Hour)
		Expect(err).ToNot(HaveOccurred())
		apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
		s := api.New(&cfg.ServerConfig{Auth: cfg.AuthConfig{Local: cfg.LocalAuthConfig{Enabled: true}}},
			&controller.Controller{Applier: apr, Store: st},
			&api.Authenticator{Users: st.Users(), Tokens: st.Tokens(), Sessions: st.Sessions(), Roles: rs}, zap.NewNop())

		authz := map[string]string{"Authorization": "Bearer " + raw}
		rec := postJSON(GinkgoT(), s, "/api/v1/projects/home/playbooks/site/runs", `{}`, authz)
		Expect(rec.Code).ToNot(Equal(http.StatusForbidden))
		rec = postJSON(GinkgoT(), s, "/api/v1/projects/home/secrets", `{"name":"x","value":"y"}`, authz)
		Expect(rec.Code).To(Equal(http.StatusForbidden), "body %s", rec.Body.String())
	})
})

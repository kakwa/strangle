package api_test

import (
	"context"
	"net/http"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

// newAccessTestServer builds an authenticated server with the two
// server-global test projects and the supplied membership store.
func newAccessTestServer(st store.Store, users auth.UserStore, tokens auth.TokenStore, access auth.ProjectAccess) *api.Server {
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New(&cfg.ServerConfig{Auth: cfg.AuthConfig{Local: cfg.LocalAuthConfig{Enabled: true}}},
		&controller.Controller{Applier: apr, Store: st},
		&api.Authenticator{Users: users, Tokens: tokens, Access: access}, zap.NewNop())
}

var _ = Describe("Project Membership Restrictions", func() {
	It("shows only the member's projects and enforces membership on scoped routes", func() {
		st := testutil.OpenDB(GinkgoT(), "server")
		Expect(st.SyncProjects(context.Background(), testProjects)).To(Succeed())
		base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
		seedRunAt(GinkgoT(), st, "home", "site", "web1", base)
		seedRunAt(GinkgoT(), st, "edge", "site", "web1", base.Add(time.Hour))
		seedUser(GinkgoT(), st.Users(), "alice", "pw")
		access := st.Access()
		Expect(access.Add(context.Background(), "alice", "edge")).To(Succeed())
		s := newAccessTestServer(st, st.Users(), st.Tokens(), access)
		cookie := loginCookie(GinkgoT(), s, "alice", "pw")
		h := map[string]string{"Cookie": cookie.String()}

		// Only the project alice belongs to is listed.
		rec := getWith(GinkgoT(), s, "/api/v1/projects", h)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		projects, _ := decodeList[projectInfo](GinkgoT(), rec.Body.Bytes())
		Expect(projects).To(HaveLen(1))
		Expect(projects[0].Name).To(Equal("edge"))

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
			rec := getWith(GinkgoT(), s, tc.path, h)
			Expect(rec.Code).To(Equal(tc.code), "GET %s (body %s)", tc.path, rec.Body.String())
		}

		// Even a project the user may see cannot expose another project's
		// data: the data query is filtered by the project in the URL.
		rec = getWith(GinkgoT(), s, "/api/v1/projects/edge/hosts", h)
		Expect(rec.Code).To(Equal(http.StatusOK))
		Expect(rec.Body.String()).ToNot(ContainSubstring("home"))
		rec = getWith(GinkgoT(), s, "/api/v1/projects/edge/playbooks/site/hosts/web1/runs", h)
		Expect(rec.Code).To(Equal(http.StatusOK))
		Expect(rec.Body.String()).ToNot(ContainSubstring("home"))

		// Host-key decisions are scoped too. The access check runs before SSH
		// availability checks, so a foreign project is denied with 403.
		patch := `[{"op":"replace","path":"/status","value":"approved"}]`
		Expect(patchJSON(GinkgoT(), s, "/api/v1/projects/home/hosts/web1", patch, h).Code).
			To(Equal(http.StatusForbidden))
		Expect(patchJSON(GinkgoT(), s, "/api/v1/projects/edge/hosts/web1", patch, h).Code).
			To(Equal(http.StatusBadRequest))
	})
})

var _ = Describe("Scoped Token Membership", func() {
	It("cannot be used to escape the owner's memberships", func() {
		st := testutil.OpenDB(GinkgoT(), "server")
		seedUser(GinkgoT(), st.Users(), "alice", "pw")
		access := st.Access()
		Expect(access.Add(context.Background(), "alice", "edge")).To(Succeed())
		s := newAccessTestServer(st, st.Users(), st.Tokens(), access)

		homeRaw, _, err := st.Tokens().Create(context.Background(), "alice", "home", "home-token", 0)
		Expect(err).ToNot(HaveOccurred())
		edgeRaw, _, err := st.Tokens().Create(context.Background(), "alice", "edge", "edge-token", 0)
		Expect(err).ToNot(HaveOccurred())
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
			rec := getWith(GinkgoT(), s, tc.path, tc.headers)
			Expect(rec.Code).To(Equal(http.StatusForbidden), "GET %s (body %s)", tc.path, rec.Body.String())
		}
		Expect(getWith(GinkgoT(), s, "/api/v1/projects/edge/hosts", edgeH).Code).
			To(Equal(http.StatusOK))
	})
})

var _ = Describe("Unrestricted Access Without Memberships", func() {
	It("lists every project and opens scoped routes when no membership exists", func() {
		st := testutil.OpenDB(GinkgoT(), "server")
		base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
		seedRunAt(GinkgoT(), st, "home", "site", "web1", base)
		seedRunAt(GinkgoT(), st, "edge", "site", "web1", base.Add(time.Hour))
		seedUser(GinkgoT(), st.Users(), "bob", "pw")
		s := newAccessTestServer(st, st.Users(), st.Tokens(), st.Access())
		cookie := loginCookie(GinkgoT(), s, "bob", "pw")
		h := map[string]string{"Cookie": cookie.String()}

		rec := getWith(GinkgoT(), s, "/api/v1/projects", h)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		projects, _ := decodeList[projectInfo](GinkgoT(), rec.Body.Bytes())
		Expect(projects).To(HaveLen(2))
		for _, path := range []string{
			"/api/v1/projects/home/hosts",
			"/api/v1/projects/edge/hosts",
		} {
			Expect(getWith(GinkgoT(), s, path, h).Code).To(Equal(http.StatusOK))
		}
	})
})

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	store "github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

// newVaultSecretsTestServer is newSecretsTestServer with a live Vault client
// attached, so vault-type secrets can be resolved. It is only usable when the
// STRANGLE_TEST_VAULT_* environment is configured; otherwise t is skipped.
// It returns the store as well, for direct lookups and seeding.
func newVaultSecretsTestServer(t GinkgoTInterface) (*api.Server, *store.DB) {
	t.Helper()
	vc := testutil.VaultClient(t)
	st := testutil.OpenDB(t, "vault_api")
	ctx := context.Background()
	if err := st.SyncProjects(ctx, testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	s := api.New(&cfg.ServerConfig{AuthDisable: true},
		&controller.Controller{Applier: apr, Store: st},
		&api.Authenticator{Vault: vc}, zap.NewNop())
	return s, st
}

// A server without a vault block still stores vault-type secret rows (name and
// path only) and updates their path, but reading a value answers 503.
var _ = Describe("Vault Secrets Without Vault Configured", func() {
	It("stores vault rows, updates their path, and answers 503 for values", func() {
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"

		// A vault secret stores only its KV path: no value, no setting.
		rec := postJSON(GinkgoT(), s, base, `{"name":"db","type":"vault","path":"projects/home/db"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
		var created map[string]any
		Expect(json.Unmarshal(rec.Body.Bytes(), &created)).To(Succeed())
		Expect(created["value"]).To(BeEmpty())
		Expect(created["path"]).To(Equal("projects/home/db"))

		// The list shows the type and path, never a value.
		rec = request(GinkgoT(), s, http.MethodGet, base, "", nil)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		var list struct {
			Data []map[string]any `json:"data"`
		}
		Expect(json.Unmarshal(rec.Body.Bytes(), &list)).To(Succeed())
		Expect(list.Data).To(HaveLen(1))
		Expect(list.Data[0]["type"]).To(Equal("vault"))
		Expect(list.Data[0]["path"]).To(Equal("projects/home/db"))

		// Reading the value fails with 503: no vault block on the server.
		rec = request(GinkgoT(), s, http.MethodGet, base+"/db", "", nil)
		Expect(rec.Code).To(Equal(http.StatusServiceUnavailable), "body %s", rec.Body.String())
		rec = request(GinkgoT(), s, http.MethodGet, base+"/export", "", nil)
		Expect(rec.Code).To(Equal(http.StatusServiceUnavailable), "body %s", rec.Body.String())

		// The path is the only updatable field of a vault secret.
		rec = putJSON(GinkgoT(), s, base+"/db", `{"path":"projects/home/db-new"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		var updated map[string]any
		Expect(json.Unmarshal(rec.Body.Bytes(), &updated)).To(Succeed())
		Expect(updated["path"]).To(Equal("projects/home/db-new"))

		// A value on a vault secret is rejected, in both directions.
		rec = putJSON(GinkgoT(), s, base+"/db", `{"value":"x"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusBadRequest), "body %s", rec.Body.String())
		rec = postJSON(GinkgoT(), s, base, `{"name":"other","type":"vault","path":"p","value":"x"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusBadRequest), "body %s", rec.Body.String())

		// Validation: vault type needs a path, a setting is forbidden, unknown
		// types are rejected.
		rec = postJSON(GinkgoT(), s, base, `{"name":"nopath","type":"vault"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusBadRequest), "body %s", rec.Body.String())
		rec = postJSON(GinkgoT(), s, base, `{"name":"settled","type":"vault","path":"p","setting":{"type":"secret","rotation":{"period":"30d"}}}`, nil)
		Expect(rec.Code).To(Equal(http.StatusBadRequest), "body %s", rec.Body.String())
		rec = postJSON(GinkgoT(), s, base, `{"name":"weird","type":"other","value":"v"}`, nil)
		Expect(rec.Code).To(Equal(http.StatusBadRequest), "body %s", rec.Body.String())
	})
})

// Resolves vault-type secrets against a live Vault (or OpenBao) KV store.
// Gated on the STRANGLE_TEST_DSN and STRANGLE_TEST_VAULT_* environment
// variables.
var _ = Describe("Vault Secrets Round Trip", func() {
	It("creates, resolves, re-targets, and reports missing vault secrets", func() {
		s, st := newVaultSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"
		ctx := context.Background()

		project, err := st.ProjectID(ctx, "home")
		Expect(err).ToNot(HaveOccurred())
		path := fmt.Sprintf("projects/vault-api-%d", os.Getpid())
		second := path + "-b"

		// Seed both KV secrets: one key per secret name.
		testutil.SeedKV(GinkgoT(), path, map[string]string{"db": "vault-value", "api_key": "k1"})
		testutil.SeedKV(GinkgoT(), second, map[string]string{"db": "second-value"})

		// Create the vault secrets (no values) and resolve them.
		rec := postJSON(GinkgoT(), s, base, fmt.Sprintf(`{"name":"db","type":"vault","path":"%s"}`, path), nil)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
		rec = postJSON(GinkgoT(), s, base, fmt.Sprintf(`{"name":"api_key","type":"vault","path":"%s"}`, path), nil)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())

		// GET reads the value from Vault under the secret's own key.
		rec = request(GinkgoT(), s, http.MethodGet, base+"/db", "", nil)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		var value struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		Expect(json.Unmarshal(rec.Body.Bytes(), &value)).To(Succeed())
		Expect(value.Name).To(Equal("db"))
		Expect(value.Value).To(Equal("vault-value"))

		// Export resolves every vault secret and mixes them with stored values.
		Expect(st.AddSecret(ctx, store.SecretRecord{ProjectID: project, Name: "plain", Value: "stored-value"})).
			To(Succeed())
		rec = request(GinkgoT(), s, http.MethodGet, base+"/export", "", nil)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		var export struct {
			Secrets map[string]string `json:"secrets"`
		}
		Expect(json.Unmarshal(rec.Body.Bytes(), &export)).To(Succeed())
		Expect(export.Secrets["db"]).To(Equal("vault-value"))
		Expect(export.Secrets["api_key"]).To(Equal("k1"))
		Expect(export.Secrets["plain"]).To(Equal("stored-value"))

		// Moving the path re-targets the secret at the new KV secret.
		rec = putJSON(GinkgoT(), s, base+"/db", fmt.Sprintf(`{"path":"%s"}`, second), nil)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		rec = request(GinkgoT(), s, http.MethodGet, base+"/db", "", nil)
		Expect(rec.Code).To(Equal(http.StatusOK), "body %s", rec.Body.String())
		Expect(json.Unmarshal(rec.Body.Bytes(), &value)).To(Succeed())
		Expect(value.Value).To(Equal("second-value"))

		// A missing key at the path is a 404, like a missing secret.
		rec = postJSON(GinkgoT(), s, base, fmt.Sprintf(`{"name":"ghost","type":"vault","path":"%s"}`, path), nil)
		Expect(rec.Code).To(Equal(http.StatusCreated), "body %s", rec.Body.String())
		rec = request(GinkgoT(), s, http.MethodGet, base+"/ghost", "", nil)
		Expect(rec.Code).To(Equal(http.StatusNotFound), "body %s", rec.Body.String())
	})
})

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

// newVaultSecretsTestServer is newSecretsTestServer with a live Vault client
// attached, so vault-type secrets can be resolved. It is only usable when the
// STRANGLE_TEST_VAULT_* environment is configured; otherwise t is skipped.
// It returns the store as well, for direct lookups and seeding.
func newVaultSecretsTestServer(t *testing.T) (*api.Server, *store.DB) {
	t.Helper()
	vc := testutil.VaultClient(t)
	st := testutil.OpenDB(t, "vault_api")
	ctx := context.Background()
	if err := st.SyncProjects(ctx, testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop(), api.WithVault(vc)), st
}

// TestVaultSecretsUnconfigured always runs: a server without a vault block
// still stores vault-type secret rows (name and path only) and updates their
// path, but reading a value answers 503.
func TestVaultSecretsUnconfigured(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"

	// A vault secret stores only its KV path: no value, no setting.
	rec := postJSON(t, s, base, `{"name":"db","type":"vault","path":"projects/home/db"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create vault secret: status = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if v, _ := created["value"].(string); v != "" {
		t.Errorf("create response value = %q, want empty", v)
	}
	if p, _ := created["path"].(string); p != "projects/home/db" {
		t.Errorf("create response path = %q, want projects/home/db", p)
	}

	// The list shows the type and path, never a value.
	rec = request(t, s, http.MethodGet, base, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Data) != 1 || list.Data[0]["type"] != "vault" || list.Data[0]["path"] != "projects/home/db" {
		t.Errorf("list = %+v, want one vault secret with its path", list.Data)
	}

	// Reading the value fails with 503: no vault block on the server.
	rec = request(t, s, http.MethodGet, base+"/db", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET vault secret: status = %d, want %d (body %s)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	rec = request(t, s, http.MethodGet, base+"/export", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("export: status = %d, want %d (body %s)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}

	// The path is the only updatable field of a vault secret.
	rec = putJSON(t, s, base+"/db", `{"path":"projects/home/db-new"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update path: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	var updated map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if p, _ := updated["path"].(string); p != "projects/home/db-new" {
		t.Errorf("update response path = %q, want projects/home/db-new", p)
	}

	// A value on a vault secret is rejected, in both directions.
	rec = putJSON(t, s, base+"/db", `{"value":"x"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PUT value on vault secret: status = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	rec = postJSON(t, s, base, `{"name":"other","type":"vault","path":"p","value":"x"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("create vault secret with value: status = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	// Validation: vault type needs a path, a setting is forbidden, unknown
	// types are rejected.
	rec = postJSON(t, s, base, `{"name":"nopath","type":"vault"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("create vault secret without path: status = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	rec = postJSON(t, s, base, `{"name":"settled","type":"vault","path":"p","setting":{"type":"secret","rotation":{"period":"30d"}}}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("create vault secret with setting: status = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	rec = postJSON(t, s, base, `{"name":"weird","type":"other","value":"v"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("create secret with unknown type: status = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

// TestVaultSecretsRoundTrip resolves vault-type secrets against a live Vault
// (or OpenBao) KV store. Gated on the STRANGLE_TEST_DSN and
// STRANGLE_TEST_VAULT_* environment variables.
func TestVaultSecretsRoundTrip(t *testing.T) {
	s, st := newVaultSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"
	ctx := context.Background()

	project, err := st.ProjectID(ctx, "home")
	if err != nil {
		t.Fatalf("ProjectID: %v", err)
	}
	path := fmt.Sprintf("projects/vault-api-%d", os.Getpid())
	second := path + "-b"

	// Seed both KV secrets: one key per secret name.
	testutil.SeedKV(t, path, map[string]string{"db": "vault-value", "api_key": "k1"})
	testutil.SeedKV(t, second, map[string]string{"db": "second-value"})

	// Create the vault secrets (no values) and resolve them.
	rec := postJSON(t, s, base, fmt.Sprintf(`{"name":"db","type":"vault","path":"%s"}`, path), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create db: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	rec = postJSON(t, s, base, fmt.Sprintf(`{"name":"api_key","type":"vault","path":"%s"}`, path), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create api_key: status = %d (body %s)", rec.Code, rec.Body.String())
	}

	// GET reads the value from Vault under the secret's own key.
	rec = request(t, s, http.MethodGet, base+"/db", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET db: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	var value struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if value.Name != "db" || value.Value != "vault-value" {
		t.Errorf("GET db = %+v, want name db and value vault-value", value)
	}

	// Export resolves every vault secret and mixes them with stored values.
	if err := st.AddSecret(ctx, store.SecretRecord{ProjectID: project, Name: "plain", Value: "stored-value"}); err != nil {
		t.Fatalf("AddSecret(plain): %v", err)
	}
	rec = request(t, s, http.MethodGet, base+"/export", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("export: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	var export struct {
		Secrets map[string]string `json:"secrets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &export); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if export.Secrets["db"] != "vault-value" || export.Secrets["api_key"] != "k1" || export.Secrets["plain"] != "stored-value" {
		t.Errorf("export = %v, want vault and stored values mixed", export.Secrets)
	}

	// Moving the path re-targets the secret at the new KV secret.
	rec = putJSON(t, s, base+"/db", fmt.Sprintf(`{"path":"%s"}`, second), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update path: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	rec = request(t, s, http.MethodGet, base+"/db", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET after move: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if value.Value != "second-value" {
		t.Errorf("GET db after move = %q, want second-value", value.Value)
	}

	// A missing key at the path is a 404, like a missing secret.
	rec = postJSON(t, s, base, fmt.Sprintf(`{"name":"ghost","type":"vault","path":"%s"}`, path), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create ghost: status = %d (body %s)", rec.Code, rec.Body.String())
	}
	rec = request(t, s, http.MethodGet, base+"/ghost", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET missing key: status = %d, want %d (body %s)", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

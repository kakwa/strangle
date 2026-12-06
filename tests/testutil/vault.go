package testutil

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/openbao/openbao/api/v2"

	"github.com/kakwa/strangle/common/vault"
	"github.com/kakwa/strangle/config"
)

// VaultClient builds a live vault.Client from the test environment for the
// integration tests. It targets the dev Vault of the deps stack (docker-compose/
// docker-compose.yml), which pre-creates the "strangle" AppRole with access
// to the KV v2 mount at "secret" under projects/*, and skips the test when
// the environment is not configured.
//
// All three variables must be set:
//
//	STRANGLE_TEST_VAULT_ADDR      e.g. http://127.0.0.1:8200
//	STRANGLE_TEST_VAULT_ROLE_ID   the AppRole role ID
//	STRANGLE_TEST_VAULT_SECRET_ID the AppRole secret ID
//
// make start-deps prints both IDs; in CI they are derived from the root
// token of the dev Vault before the test step runs.
func VaultClient(t ginkgo.GinkgoTInterface) *vault.Client {
	t.Helper()
	addr := os.Getenv("STRANGLE_TEST_VAULT_ADDR")
	roleID := os.Getenv("STRANGLE_TEST_VAULT_ROLE_ID")
	secretID := os.Getenv("STRANGLE_TEST_VAULT_SECRET_ID")
	if addr == "" || roleID == "" || secretID == "" {
		t.Skip("STRANGLE_TEST_VAULT_ADDR, STRANGLE_TEST_VAULT_ROLE_ID and STRANGLE_TEST_VAULT_SECRET_ID must be set for the live Vault tests")
	}
	vc, err := vault.New(cfg.VaultConfig{
		Addr:      addr,
		KV:        "secret",
		AuthMount: "approle",
		RoleID:    roleID,
		SecretID:  secretID,
	})
	if err != nil {
		t.Fatalf("build vault client: %v", err)
	}
	return vc
}

// SeedKV writes one KV v2 secret at path, relative to the "secret" mount, so
// the read-only vault client tests have something to read. The client itself
// never writes, so this seeds directly over the wire with the same AppRole
// credentials. Gated on the same STRANGLE_TEST_VAULT_* variables as
// VaultClient; skip the test if they are not set.
func SeedKV(t ginkgo.GinkgoTInterface, path string, values map[string]string) {
	t.Helper()
	addr := os.Getenv("STRANGLE_TEST_VAULT_ADDR")
	roleID := os.Getenv("STRANGLE_TEST_VAULT_ROLE_ID")
	secretID := os.Getenv("STRANGLE_TEST_VAULT_SECRET_ID")
	if addr == "" || roleID == "" || secretID == "" {
		t.Skip("STRANGLE_TEST_VAULT_ADDR, STRANGLE_TEST_VAULT_ROLE_ID and STRANGLE_TEST_VAULT_SECRET_ID must be set for the live Vault tests")
	}
	ac, err := api.NewClient(&api.Config{
		Address:            strings.TrimRight(addr, "/"),
		Timeout:            15 * time.Second,
		DisableEnvironment: true,
	})
	if err != nil {
		t.Fatalf("build vault client for seeding: %v", err)
	}
	ctx := context.Background()
	secret, err := ac.Logical().WriteWithContext(ctx, "auth/approle/login", map[string]any{
		"role_id":   roleID,
		"secret_id": secretID,
	})
	if err != nil || secret == nil || secret.Auth == nil || secret.Auth.ClientToken == "" {
		t.Fatalf("vault AppRole login for seeding: %v", err)
	}
	ac.SetToken(secret.Auth.ClientToken)
	if _, err := ac.Logical().WriteWithContext(ctx, "secret/data/"+path, map[string]any{"data": values}); err != nil {
		t.Fatalf("seed KV secret at %s: %v", path, err)
	}
}

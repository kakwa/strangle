package vault

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kakwa/strangle/config"
)

// fakeVault plays the two endpoints the client uses: the AppRole login and
// the KV v2 secret at "secret/demo". It records the requests so tests can
// assert on the headers and bodies.
type fakeVault struct {
	*httptest.Server

	logins     atomic.Int64
	kvToken    atomic.Value // last X-Vault-Token seen on a KV request
	sawNS      atomic.Bool
	sawToken   atomic.Bool
	data       map[string]string
	missing    bool
	failStatus atomic.Int32
}

func newFakeVault(t *testing.T, data map[string]string) *fakeVault {
	t.Helper()
	f := &fakeVault{
		data:    data,
		missing: data == nil,
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/auth/approle/login":
			f.logins.Add(1)
			body, _ := io.ReadAll(r.Body)
			var creds map[string]string
			_ = json.Unmarshal(body, &creds)
			if creds["role_id"] != "role-1" || creds["secret_id"] != "secret-1" {
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `{"errors":["invalid role or secret ID"]}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"auth": map[string]any{"client_token": "tok-1", "lease_duration": 3600},
			})
		case strings.HasPrefix(r.URL.Path, "/v1/secret/data/"):
			if f.failStatus.Load() != 0 {
				w.WriteHeader(int(f.failStatus.Load()))
				io.WriteString(w, `{"errors":["boom"]}`)
				return
			}
			if token := r.Header.Get("X-Vault-Token"); token != "" {
				f.sawToken.Store(true)
				f.kvToken.Store(token)
			}
			if ns := r.Header.Get("X-Vault-Namespace"); ns != "" {
				f.sawNS.Store(true)
			}
			if f.missing {
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"errors":["no secret"]}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"data": f.data, "metadata": map[string]any{"version": 1}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeVault) lastToken() string {
	if v := f.kvToken.Load(); v != nil {
		return v.(string)
	}
	return ""
}

func newTestClient(t *testing.T, f *fakeVault, namespace string) *Client {
	t.Helper()
	v := cfg.VaultConfig{
		Addr:      f.URL,
		Namespace: namespace,
		KV:        "secret",
		AuthMount: "approle",
		RoleID:    "role-1",
		SecretID:  "secret-1",
	}
	c, err := New(v)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestNewResolvesCredentialFiles(t *testing.T) {
	dir := t.TempDir()
	roleFile := filepath.Join(dir, "role_id")
	secretFile := filepath.Join(dir, "secret_id")
	if err := os.WriteFile(roleFile, []byte("file-role\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := New(cfg.VaultConfig{
		Addr: "http://127.0.0.1:8200",
		KV:   "secret", AuthMount: "approle",
		RoleIDFile: roleFile, SecretIDFile: secretFile,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if c.roleID != "file-role" || c.secretID != "file-secret" {
		t.Fatalf("credentials = (%q, %q), want (file-role, file-secret)", c.roleID, c.secretID)
	}
}

func TestNewRejectsMissingCredentials(t *testing.T) {
	_, err := New(cfg.VaultConfig{Addr: "http://127.0.0.1:8200", KV: "secret", AuthMount: "approle"})
	if err == nil || !strings.Contains(err.Error(), "role_id") {
		t.Fatalf("expected role_id error, got %v", err)
	}
}

func TestReadKV(t *testing.T) {
	f := newFakeVault(t, map[string]string{"a": "1", "b": "2"})
	c := newTestClient(t, f, "admin")
	data, err := c.ReadKV(context.Background(), "demo/site")
	if err != nil {
		t.Fatalf("ReadKV: %v", err)
	}
	if data["a"] != "1" || data["b"] != "2" || len(data) != 2 {
		t.Fatalf("data = %v", data)
	}
	if !f.sawToken.Load() || f.lastToken() != "tok-1" {
		t.Error("KV request did not carry the AppRole client token")
	}
	if !f.sawNS.Load() {
		t.Error("KV request did not carry the X-Vault-Namespace header")
	}
	if f.logins.Load() != 1 {
		t.Errorf("logins = %d, want 1", f.logins.Load())
	}
}

func TestReadKVNestedPathEscaped(t *testing.T) {
	f := newFakeVault(t, map[string]string{"a": "1"})
	c := newTestClient(t, f, "")
	if _, err := c.ReadKV(context.Background(), "projects/my project"); err != nil {
		t.Fatalf("ReadKV: %v", err)
	}
}

func TestReadKVNotFound(t *testing.T) {
	f := newFakeVault(t, nil)
	c := newTestClient(t, f, "")
	_, err := c.ReadKV(context.Background(), "absent")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestReadKVUpstreamError(t *testing.T) {
	f := newFakeVault(t, map[string]string{"a": "1"})
	f.failStatus.Store(http.StatusForbidden)
	c := newTestClient(t, f, "")
	_, err := c.ReadKV(context.Background(), "demo")
	if err == nil || !strings.Contains(err.Error(), "Code: 403") {
		t.Fatalf("err = %v, want Code: 403", err)
	}
}

func TestTokenCached(t *testing.T) {
	f := newFakeVault(t, map[string]string{"a": "1"})
	c := newTestClient(t, f, "")
	for i := 0; i < 3; i++ {
		if _, err := c.ReadKV(context.Background(), "demo"); err != nil {
			t.Fatalf("ReadKV %d: %v", i, err)
		}
	}
	if n := f.logins.Load(); n != 1 {
		t.Fatalf("logins = %d, want 1 (token should be cached)", n)
	}
}

func TestLoginFailureSurfaces(t *testing.T) {
	f := newFakeVault(t, map[string]string{})
	c := newTestClient(t, f, "")
	// Replace the role ID so the login is rejected.
	c.roleID = "wrong"
	_, err := c.ReadKV(context.Background(), "demo")
	if err == nil || !strings.Contains(err.Error(), "AppRole login") {
		t.Fatalf("err = %v, want AppRole login failure", err)
	}
}

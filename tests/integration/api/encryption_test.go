package api_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/common/cipher"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	store "github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
	"golang.org/x/crypto/ssh"
)

// newEncryptedStore opens a fresh test database with at-rest encryption on
// and returns the store plus a raw handle for inspecting the stored bytes.
func newEncryptedStore(t *testing.T, label string) (*store.DB, *sql.DB) {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate key: %v", err)
	}
	c, err := cipher.NewFromBase64(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatalf("NewFromBase64() error: %v", err)
	}
	dsn := testutil.TestDSN(t, label)
	st, err := store.Open(context.Background(), dsn, store.WithCipher(c))
	if err != nil {
		t.Fatalf("open encrypted store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, testutil.SQLDB(t, dsn)
}

func encryptedServer(t *testing.T, st *store.DB) *api.Server {
	t.Helper()
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop())
}

// TestSecretsEncryptedAtRest checks the full round trip: the API returns the
// plaintext value, but the database row carries only the prefixed
// ciphertext.
func TestSecretsEncryptedAtRest(t *testing.T) {
	st, db := newEncryptedStore(t, "enc-secrets")
	s := encryptedServer(t, st)

	const value = "hunter2-plaintext"
	rec := postJSON(t, s, "/api/v1/projects/home/secrets",
		`{"name":"db_password","value":"`+value+`"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST secret: status = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}

	// The detail endpoint decrypts on read.
	rec = doGet(t, s, "/api/v1/projects/home/secrets/db_password")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET secret: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var got secretValue
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	if got.Value != value {
		t.Errorf("secret value = %q, want the plaintext %q", got.Value, value)
	}

	// The raw row is encrypted: prefixed and free of the plaintext.
	var raw string
	if err := db.QueryRow("SELECT value FROM secrets WHERE name = $1", "db_password").Scan(&raw); err != nil {
		t.Fatalf("read raw secret row: %v", err)
	}
	if !strings.HasPrefix(raw, "strangle:") {
		t.Errorf("raw secret row = %q, want the strangle: encrypted prefix", raw)
	}
	if strings.Contains(raw, value) {
		t.Error("raw secret row contains the plaintext value")
	}
}

// TestSSHKeysEncryptedAtRest checks that stored private key material is
// encrypted in the database while the API still derives the fingerprint
// from the decrypted key.
func TestSSHKeysEncryptedAtRest(t *testing.T) {
	st, db := newEncryptedStore(t, "enc-ssh")
	s := encryptedServer(t, st)

	// A fresh ed25519 key the CreateSSHKey validation will accept.
	// MarshalPrivateKey type-switches on the concrete key, so pass the
	// private key itself (it implements ssh.Signer), not a wrapped signer.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("MarshalPrivateKey: %v", err)
	}
	keyPEM := string(pem.EncodeToMemory(block))

	rec := postJSON(t, s, "/api/v1/projects/home/ssh-keys",
		`{"name":"deploy","private_key":`+jsonMustMarshal(t, keyPEM)+`}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST ssh key: status = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	var info struct {
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&info); err != nil {
		t.Fatalf("decode ssh key: %v", err)
	}
	if info.Fingerprint == "" {
		t.Error("created key has no fingerprint; the stored material did not decrypt and parse")
	}

	// The raw row is encrypted: prefixed and free of the PEM marker.
	var raw string
	if err := db.QueryRow("SELECT private_key FROM ssh_keys WHERE name = $1", "deploy").Scan(&raw); err != nil {
		t.Fatalf("read raw key row: %v", err)
	}
	if !strings.HasPrefix(raw, "strangle:") {
		t.Errorf("raw key row = %q, want the strangle: encrypted prefix", raw)
	}
	if strings.Contains(raw, "PRIVATE KEY") {
		t.Error("raw key row contains the PEM private key material")
	}
}

// TestLegacyPlaintextRowsPassThrough checks the migration path: rows written
// before encryption was enabled carry no prefix and must keep reading back
// as-is, unmodified.
func TestLegacyPlaintextRowsPassThrough(t *testing.T) {
	st, db := newEncryptedStore(t, "enc-legacy")
	s := encryptedServer(t, st)

	id, err := st.ProjectID(context.Background(), "home")
	if err != nil {
		t.Fatalf("ProjectID(home): %v", err)
	}
	const value = "old-plaintext"
	if _, err := db.Exec("INSERT INTO secrets (project_id, name, type, value) VALUES ($1, $2, 'internal', $3)",
		id, "legacy", value); err != nil {
		t.Fatalf("insert legacy secret row: %v", err)
	}

	rec := doGet(t, s, "/api/v1/projects/home/secrets/legacy")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET legacy secret: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var got secretValue
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode legacy secret: %v", err)
	}
	if got.Value != value {
		t.Errorf("legacy secret value = %q, want the stored plaintext %q", got.Value, value)
	}
}

func jsonMustMarshal(t *testing.T, v string) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %q: %v", v, err)
	}
	return string(b)
}

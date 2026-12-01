package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kakwa/strangle/config"
	store "github.com/kakwa/strangle/model"
	"golang.org/x/crypto/ssh"
)

func testKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	key, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatalf("new public key: %v", err)
	}
	return key
}

func testAddr(host string) net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 22, Zone: host}
}

// newHostKeyTestDB opens a SQLite store with the given collections already
// synced, so host-key stores can resolve their collection ID.
func newHostKeyTestDB(t *testing.T, names ...string) *store.DB {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "hostkeys.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	targets := make([]cfg.TargetConfig, 0, len(names))
	for _, name := range names {
		targets = append(targets, cfg.TargetConfig{Name: name, Org: cfg.DefaultOrg, Path: "/tmp/" + name})
	}
	if err := db.SyncCollections(ctx, targets); err != nil {
		t.Fatalf("SyncCollections: %v", err)
	}
	return db
}

func TestHostKeyStoreAPI(t *testing.T) {
	db := newHostKeyTestDB(t, "home")
	conf := cfg.SSHConfig{HostKeyPolicy: cfg.PolicyAPI}

	keys, err := NewHostKeyStore(conf, db, cfg.DefaultOrg, "home")
	if err != nil {
		t.Fatalf("NewHostKeyStore: %v", err)
	}
	key := testKey(t)
	fingerprint := ssh.FingerprintSHA256(key)

	// First connection: key is pending.
	if err := keys.Callback()("example.com:22", testAddr("example.com"), key); err == nil {
		t.Fatal("first connection succeeded, want pending error")
	}
	pending := keys.Pending()
	if len(pending) != 1 || pending[0].Fingerprint != fingerprint {
		t.Fatalf("Pending() = %v, want 1 key with fingerprint %s", pending, fingerprint)
	}
	if pending[0].Status != store.HostKeyPending {
		t.Fatalf("pending status = %q, want %q", pending[0].Status, store.HostKeyPending)
	}

	// Approve and reconnect.
	if err := keys.Approve("example.com", fingerprint); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if err := keys.Callback()("example.com:22", testAddr("example.com"), key); err != nil {
		t.Fatalf("approved key rejected: %v", err)
	}
	if len(keys.Pending()) != 0 {
		t.Errorf("Pending() after approve = %v, want empty", keys.Pending())
	}

	// Persisted across restarts: a new store on the same database sees it.
	reloaded, err := NewHostKeyStore(conf, db, cfg.DefaultOrg, "home")
	if err != nil {
		t.Fatalf("NewHostKeyStore (reload): %v", err)
	}
	if err := reloaded.Callback()("example.com:22", testAddr("example.com"), key); err != nil {
		t.Fatalf("persisted key rejected: %v", err)
	}

	// Changed key is rejected and queued for approval.
	other := testKey(t)
	err = reloaded.Callback()("example.com:22", testAddr("example.com"), other)
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed key error = %v, want 'changed'", err)
	}
	if pending := reloaded.Pending(); len(pending) != 1 || pending[0].Status != "rejected" {
		t.Fatalf("Pending() after change = %v, want one rejected key", pending)
	}
}

func TestHostKeyStoreAuto(t *testing.T) {
	db := newHostKeyTestDB(t, "home")
	store, err := NewHostKeyStore(cfg.SSHConfig{HostKeyPolicy: cfg.PolicyAuto}, db, cfg.DefaultOrg, "home")
	if err != nil {
		t.Fatalf("NewHostKeyStore: %v", err)
	}
	key := testKey(t)

	if err := store.Callback()("host:22", testAddr("host"), key); err != nil {
		t.Fatalf("first key rejected: %v", err)
	}
	if err := store.Callback()("host:22", testAddr("host"), key); err != nil {
		t.Fatalf("same key rejected: %v", err)
	}
	if len(store.Pending()) != 0 {
		t.Errorf("auto policy created pending keys: %v", store.Pending())
	}
}

func TestHostKeyStoreReject(t *testing.T) {
	db := newHostKeyTestDB(t, "home")
	store, err := NewHostKeyStore(cfg.SSHConfig{HostKeyPolicy: cfg.PolicyAPI}, db, cfg.DefaultOrg, "home")
	if err != nil {
		t.Fatalf("NewHostKeyStore: %v", err)
	}
	_ = store.Callback()("host:22", testAddr("host"), testKey(t))

	if err := store.Reject("host"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if len(store.Pending()) != 0 {
		t.Errorf("Pending() after reject = %v, want empty", store.Pending())
	}
}

func TestHostKeyStorePerCollection(t *testing.T) {
	db := newHostKeyTestDB(t, "home", "lab")
	conf := cfg.SSHConfig{HostKeyPolicy: cfg.PolicyAPI}
	home, err := NewHostKeyStore(conf, db, cfg.DefaultOrg, "home")
	if err != nil {
		t.Fatalf("NewHostKeyStore(home): %v", err)
	}
	lab, err := NewHostKeyStore(conf, db, cfg.DefaultOrg, "lab")
	if err != nil {
		t.Fatalf("NewHostKeyStore(lab): %v", err)
	}
	key := testKey(t)

	// The same host in two collections has independent pending decisions.
	if err := home.Callback()("host:22", testAddr("host"), key); err == nil {
		t.Fatal("home: first connection succeeded")
	}
	if err := lab.Callback()("host:22", testAddr("host"), key); err == nil {
		t.Fatal("lab: first connection succeeded")
	}
	if err := home.Approve("host", ssh.FingerprintSHA256(key)); err != nil {
		t.Fatalf("Approve(home): %v", err)
	}
	if err := home.Callback()("host:22", testAddr("host"), key); err != nil {
		t.Fatalf("home key not approved: %v", err)
	}
	if err := lab.Callback()("host:22", testAddr("host"), key); err == nil {
		t.Fatal("lab key was approved by home's decision")
	}
	if pending := lab.Pending(); len(pending) != 1 {
		t.Fatalf("lab Pending() = %v, want one pending key", pending)
	}
}

func TestHostKeyStorePolicies(t *testing.T) {
	db := newHostKeyTestDB(t, "home")
	for _, policy := range []cfg.HostKeyPolicy{"api", "auto", "insecure"} {
		conf := cfg.SSHConfig{HostKeyPolicy: policy}
		if _, err := NewHostKeyStore(conf, db, cfg.DefaultOrg, "home"); err != nil {
			t.Errorf("policy %q: %v", policy, err)
		}
	}

	// API and auto policies need a store and a collection.
	if _, err := NewHostKeyStore(cfg.SSHConfig{HostKeyPolicy: "api"}, nil, cfg.DefaultOrg, "home"); err == nil {
		t.Error("api policy without a store succeeded, want error")
	}
	if _, err := NewHostKeyStore(cfg.SSHConfig{HostKeyPolicy: "auto"}, db, cfg.DefaultOrg, ""); err == nil {
		t.Error("auto policy without a collection succeeded, want error")
	}

	// CA policy without any CA files is an error.
	conf := cfg.SSHConfig{HostKeyPolicy: "ca"}
	if _, err := NewHostKeyStore(conf, nil, "", ""); err == nil {
		t.Error("ca policy without ca_files succeeded, want error")
	}

	// Unknown policy is an error.
	conf.HostKeyPolicy = "bogus"
	if _, err := NewHostKeyStore(conf, nil, "", ""); err == nil {
		t.Error("unknown policy succeeded, want error")
	}
}

func TestEncodeKey(t *testing.T) {
	key := testKey(t)
	encoded := EncodeKey(key)
	if _, err := base64.StdEncoding.DecodeString(encoded); err != nil {
		t.Fatalf("EncodeKey produced invalid base64: %v", err)
	}
}

func TestManagerStats(t *testing.T) {
	m := &Manager{clients: map[string]*ssh.Client{}}
	stats := m.Stats()
	if stats.ActiveConnections != 0 || stats.TotalDials != 0 {
		t.Errorf("Stats() = %+v, want zeros", stats)
	}

	var nilManager *Manager
	if stats := nilManager.Stats(); stats != (Stats{}) {
		t.Errorf("nil manager Stats() = %+v, want zeros", stats)
	}
}

func TestLoadSigner(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pemBytes, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(pemBytes), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}

	signer, err := loadSigner(path, "")
	if err != nil {
		t.Fatalf("loadSigner: %v", err)
	}
	if signer == nil {
		t.Fatal("loadSigner returned nil signer")
	}
}

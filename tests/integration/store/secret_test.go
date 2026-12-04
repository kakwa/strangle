package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
)

// seedProject makes one project row and returns its ID.
func seedProject(t *testing.T, d *store.DB, name string) uint64 {
	t.Helper()
	if err := d.SyncProjects(context.Background(), []cfg.ProjectConfig{{
		Name: name, Path: "/tmp/" + name,
	}}); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	id, err := d.ProjectID(context.Background(), name)
	if err != nil {
		t.Fatalf("ProjectID: %v", err)
	}
	return id
}

func TestSecretCRUD(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()

	home := seedProject(t, d, "home")

	// Empty at first.
	list, err := d.ListSecrets(ctx, home)
	if err != nil {
		t.Fatalf("ListSecrets() error: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("ListSecrets() = %+v, want empty", list)
	}

	// Add stores the value and fills the timestamps.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "db_creds", Value: "hunter2"}); err != nil {
		t.Fatalf("AddSecret() error: %v", err)
	}
	secret, err := d.Secret(ctx, home, "db_creds")
	if err != nil {
		t.Fatalf("Secret() error: %v", err)
	}
	if secret.Value != "hunter2" || secret.UpdatedAt.IsZero() {
		t.Errorf("Secret() = %+v", secret)
	}

	// A duplicate name within the same project fails; validation rejects a
	// missing project or value.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "db_creds", Value: "other"}); !errors.Is(err, store.ErrSecretExists) {
		t.Errorf("AddSecret(duplicate) error = %v, want store.ErrSecretExists", err)
	}
	if err := d.AddSecret(ctx, store.SecretRecord{Name: "x", Value: "v"}); err == nil {
		t.Error("AddSecret() without a project must fail")
	}
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "x", Value: ""}); err == nil {
		t.Error("AddSecret() with an empty value must fail")
	}

	// Unknown secrets are ErrNotFound.
	if _, err := d.Secret(ctx, home, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Secret(unknown) error = %v, want store.ErrNotFound", err)
	}
	if _, err := d.UpdateSecret(ctx, home, "nope", "v"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("UpdateSecret(unknown) error = %v, want store.ErrNotFound", err)
	}
	if err := d.DeleteSecret(ctx, home, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("DeleteSecret(unknown) error = %v, want store.ErrNotFound", err)
	}

	// Update replaces the value and refreshes the timestamp.
	rotated, err := d.UpdateSecret(ctx, home, "db_creds", "s3cr3t-v2")
	if err != nil {
		t.Fatalf("UpdateSecret() error: %v", err)
	}
	if rotated.Value != "s3cr3t-v2" || rotated.ID != secret.ID {
		t.Errorf("UpdateSecret() = %+v, want the same row with the new value", rotated)
	}
	if _, err := d.UpdateSecret(ctx, home, "db_creds", ""); err == nil {
		t.Error("UpdateSecret() with an empty value must fail")
	}

	// Delete removes the row.
	if err := d.DeleteSecret(ctx, home, "db_creds"); err != nil {
		t.Fatalf("DeleteSecret() error: %v", err)
	}
	if err := d.DeleteSecret(ctx, home, "db_creds"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("DeleteSecret() twice error = %v, want store.ErrNotFound", err)
	}
	if list, err := d.ListSecrets(ctx, home); err != nil || len(list) != 0 {
		t.Errorf("ListSecrets() after delete = %+v, %v; want empty", list, err)
	}
}

// TestSecretScoping checks that the project is part of a secret's identity:
// names may be reused across projects, and lookups only see their own
// project's secrets.
func TestSecretScoping(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()

	// SyncProjects replaces the projects table, so both projects go in one call.
	if err := d.SyncProjects(ctx, []cfg.ProjectConfig{
		{Name: "home", Path: "/tmp/home"},
		{Name: "edge", Path: "/tmp/edge"},
	}); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	home, err := d.ProjectID(ctx, "home")
	if err != nil {
		t.Fatalf("ProjectID(home): %v", err)
	}
	edge, err := d.ProjectID(ctx, "edge")
	if err != nil {
		t.Fatalf("ProjectID(edge): %v", err)
	}

	for _, project := range []uint64{home, edge} {
		if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: project, Name: "db_creds", Value: "shared-name"}); err != nil {
			t.Fatalf("AddSecret(%d) error: %v", project, err)
		}
	}

	// Each project sees exactly its own secret, with its own value.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "db_creds", Value: "dup"}); !errors.Is(err, store.ErrSecretExists) {
		t.Errorf("AddSecret(duplicate in home) error = %v, want store.ErrSecretExists", err)
	}
	if _, err := d.Secret(ctx, home, "edge_only"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Secret(edge_only in home) error = %v, want store.ErrNotFound", err)
	}

	if err := d.DeleteSecret(ctx, home, "db_creds"); err != nil {
		t.Fatalf("DeleteSecret(home) error: %v", err)
	}
	if _, err := d.Secret(ctx, edge, "db_creds"); err != nil {
		t.Errorf("edge secret must survive removing home's: %v", err)
	}

	// List orders by name within the project.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: edge, Name: "aaa", Value: "1"}); err != nil {
		t.Fatalf("AddSecret(aaa) error: %v", err)
	}
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: edge, Name: "zzz", Value: "2"}); err != nil {
		t.Fatalf("AddSecret(zzz) error: %v", err)
	}
	list, err := d.ListSecrets(ctx, edge)
	if err != nil {
		t.Fatalf("ListSecrets(edge) error: %v", err)
	}
	if len(list) != 3 || list[0].Name != "aaa" || list[2].Name != "zzz" {
		t.Errorf("ListSecrets(edge) = %+v, want aaa, db_creds, zzz in name order", list)
	}
}

// TestSecretOldValueHistory checks the __old_values__ companion: every
// rotation pushes the previous value, the history keeps the last
// store.MaxOldValues entries (oldest evicted), and the companion is store-
// internal: not listed, not manageable, and removed with the secret.
func TestSecretOldValueHistory(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()

	home := seedProject(t, d, "home")
	companion := store.OldValuesName("db_password")

	readHistory := func() []string {
		t.Helper()
		secret, err := d.Secret(ctx, home, companion)
		if err != nil {
			t.Fatalf("Secret(%s) error: %v", companion, err)
		}
		var values []string
		if err := json.Unmarshal([]byte(secret.Value), &values); err != nil {
			t.Fatalf("companion value %q is not a JSON array: %v", secret.Value, err)
		}
		return values
	}

	// No history until the first rotation.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "db_password", Value: "oldpwd"}); err != nil {
		t.Fatalf("AddSecret() error: %v", err)
	}
	if _, err := d.Secret(ctx, home, companion); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("companion before rotation: want ErrNotFound, got %v", err)
	}

	// Each rotation pushes the previous value, oldest evicted first.
	if _, err := d.UpdateSecret(ctx, home, "db_password", "new_password"); err != nil {
		t.Fatalf("UpdateSecret() error: %v", err)
	}
	if got := readHistory(); !reflect.DeepEqual(got, []string{"oldpwd"}) {
		t.Errorf("history after first rotation = %v, want [oldpwd]", got)
	}
	for i := 2; i <= 13; i++ {
		if _, err := d.UpdateSecret(ctx, home, "db_password", "v"+strconv.Itoa(i)); err != nil {
			t.Fatalf("UpdateSecret(v%d) error: %v", i, err)
		}
	}
	want := []string{}
	for i := 3; i <= 12; i++ {
		want = append(want, "v"+strconv.Itoa(i))
	}
	if got := readHistory(); !reflect.DeepEqual(got, want) {
		t.Errorf("history after 13 rotations = %v, want %v (last %d, oldest evicted)", got, want, store.MaxOldValues)
	}
	if secret, err := d.Secret(ctx, home, "db_password"); err != nil || secret.Value != "v13" {
		t.Errorf("Secret(db_password) = %+v, %v; want value v13", secret, err)
	}

	// Rotating to the same value does not add a history entry.
	if _, err := d.UpdateSecret(ctx, home, "db_password", "v13"); err != nil {
		t.Fatalf("UpdateSecret(same value) error: %v", err)
	}
	if got := readHistory(); !reflect.DeepEqual(got, want) {
		t.Errorf("history after a no-op rotation = %v, want unchanged %v", got, want)
	}

	// The companion is store-internal: not listed, not manageable.
	list, err := d.ListSecrets(ctx, home)
	if err != nil {
		t.Fatalf("ListSecrets() error: %v", err)
	}
	for _, s := range list {
		if s.Name == companion {
			t.Errorf("ListSecrets() exposes the history companion %q", companion)
		}
	}
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: companion, Value: "x"}); !errors.Is(err, store.ErrReservedSecretName) {
		t.Errorf("AddSecret(companion) error = %v, want store.ErrReservedSecretName", err)
	}
	if _, err := d.UpdateSecret(ctx, home, companion, "x"); !errors.Is(err, store.ErrReservedSecretName) {
		t.Errorf("UpdateSecret(companion) error = %v, want store.ErrReservedSecretName", err)
	}
	if err := d.DeleteSecret(ctx, home, companion); !errors.Is(err, store.ErrReservedSecretName) {
		t.Errorf("DeleteSecret(companion) error = %v, want store.ErrReservedSecretName", err)
	}

	// Deleting the secret removes its history, so no old value outlives it.
	if err := d.DeleteSecret(ctx, home, "db_password"); err != nil {
		t.Fatalf("DeleteSecret() error: %v", err)
	}
	if _, err := d.Secret(ctx, home, companion); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("companion after delete: want ErrNotFound, got %v", err)
	}
}

// TestVaultSecretStore checks the vault secret type: a vault secret stores
// only its KV path (never a value), the path is its only updatable field, and
// the value-management APIs reject it because Vault is externally managed.
func TestVaultSecretStore(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()

	home := seedProject(t, d, "home")

	// AddSecret validates the type: internal (default) needs a value, vault
	// needs a path and must not carry a value, anything else is an error.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "plain", Value: "v"}); err != nil {
		t.Fatalf("AddSecret(plain) error: %v", err)
	}
	plain, err := d.Secret(ctx, home, "plain")
	if err != nil {
		t.Fatalf("Secret(plain) error: %v", err)
	}
	if plain.Type != store.SecretTypeInternal {
		t.Errorf("Secret(plain).Type = %q, want %q", plain.Type, store.SecretTypeInternal)
	}
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "v1", Type: store.SecretTypeVault}); err == nil {
		t.Error("AddSecret(vault) without a path must fail")
	}
	if err := d.AddSecret(ctx, store.SecretRecord{
		ProjectID: home, Name: "v2", Type: store.SecretTypeVault, Path: "projects/x", Value: "leak",
	}); err == nil {
		t.Error("AddSecret(vault) with a stored value must fail")
	}
	if err := d.AddSecret(ctx, store.SecretRecord{
		ProjectID: home, Name: "v3", Type: "other", Value: "v",
	}); err == nil {
		t.Error("AddSecret with an unknown type must fail")
	}
	if err := d.AddSecret(ctx, store.SecretRecord{
		ProjectID: home, Name: "db", Type: store.SecretTypeVault, Path: "projects/home/db",
	}); err != nil {
		t.Fatalf("AddSecret(vault) error: %v", err)
	}
	db, err := d.Secret(ctx, home, "db")
	if err != nil {
		t.Fatalf("Secret(db) error: %v", err)
	}
	if db.Type != store.SecretTypeVault || db.Path != "projects/home/db" || db.Value != "" {
		t.Errorf("Secret(db) = %+v, want vault type, its path and an empty value", db)
	}

	// UpdateSecretPath is the only way to change a vault secret.
	updated, err := d.UpdateSecretPath(ctx, home, "db", "projects/home/db2")
	if err != nil {
		t.Fatalf("UpdateSecretPath() error: %v", err)
	}
	if updated.Path != "projects/home/db2" {
		t.Errorf("UpdateSecretPath() = %+v, want the new path", updated)
	}
	if _, err := d.UpdateSecretPath(ctx, home, "plain", "p"); !errors.Is(err, store.ErrVaultSecretManagedExternally) {
		t.Errorf("UpdateSecretPath(internal) error = %v, want store.ErrVaultSecretManagedExternally", err)
	}
	if _, err := d.UpdateSecretPath(ctx, home, "nope", "p"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("UpdateSecretPath(unknown) error = %v, want store.ErrNotFound", err)
	}
	if _, err := d.UpdateSecretPath(ctx, home, "db", ""); err == nil {
		t.Error("UpdateSecretPath() with an empty path must fail")
	}

	// The value-management APIs reject vault secrets: the value lives in
	// Vault, not in the store, and there is no version state to touch.
	if _, err := d.UpdateSecret(ctx, home, "db", "x"); !errors.Is(err, store.ErrVaultSecretManagedExternally) {
		t.Errorf("UpdateSecret(vault) error = %v, want store.ErrVaultSecretManagedExternally", err)
	}
	if _, _, err := d.ReadSecret(ctx, home, "db"); !errors.Is(err, store.ErrVaultSecretManagedExternally) {
		t.Errorf("ReadSecret(vault) error = %v, want store.ErrVaultSecretManagedExternally", err)
	}
	if err := d.SetSecretSetting(ctx, home, "db", store.Setting{
		Type:      "secret",
		Generator: store.Generator{Kind: "random", Length: 16},
		Rotation:  store.RotationPolicy{Period: store.Duration(30 * 24 * time.Hour)},
	}); !errors.Is(err, store.ErrVaultSecretManagedExternally) {
		t.Errorf("SetSecretSetting(vault) error = %v, want store.ErrVaultSecretManagedExternally", err)
	}

	// Rotation of an internal secret is untouched by the vault type.
	if _, err := d.UpdateSecret(ctx, home, "plain", "v2"); err != nil {
		t.Fatalf("UpdateSecret(plain) error: %v", err)
	}
	// Delete removes the vault secret like any other.
	if err := d.DeleteSecret(ctx, home, "db"); err != nil {
		t.Fatalf("DeleteSecret(db) error: %v", err)
	}
	if _, err := d.Secret(ctx, home, "db"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Secret(db) after delete: want ErrNotFound, got %v", err)
	}
}

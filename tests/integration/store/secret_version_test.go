package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

// versionSetting builds the standard test setting: a random 16-character
// value, a 30-day rotation period, the given coexisting count and max defer.
func versionSetting(coexisting int, maxDefer time.Duration) store.Setting {
	return store.Setting{
		Type:      "secret",
		Generator: store.Generator{Kind: "random", Length: 16},
		Rotation: store.RotationPolicy{
			Period:     store.Duration(30 * 24 * time.Hour),
			Coexisting: coexisting,
			MaxDefer:   store.Duration(maxDefer),
		},
	}
}

// addVersionedSecret stores a secret and gives it a rotation setting.
func addVersionedSecret(t *testing.T, d *store.DB, projectID uint64, name, value string, s store.Setting) {
	t.Helper()
	ctx := context.Background()
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: projectID, Name: name, Value: value}); err != nil {
		t.Fatalf("AddSecret(%s): %v", name, err)
	}
	if err := d.SetSecretSetting(ctx, projectID, name, s); err != nil {
		t.Fatalf("SetSecretSetting(%s): %v", name, err)
	}
}

// secretValue returns the stored value of a secret.
func secretValue(t *testing.T, d *store.DB, projectID uint64, name string) string {
	t.Helper()
	rec, err := d.Secret(context.Background(), projectID, name)
	if err != nil {
		t.Fatalf("Secret(%s): %v", name, err)
	}
	return rec.Value
}

// oldValuesOf returns the parsed __old_values__ companion of a secret, or an
// empty list when the companion does not exist.
func oldValuesOf(t *testing.T, d *store.DB, projectID uint64, name string) []store.OldValue {
	t.Helper()
	rec, err := d.Secret(context.Background(), projectID, store.OldValuesName(name))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return []store.OldValue{}
		}
		t.Fatalf("Secret(%s): %v", store.OldValuesName(name), err)
	}
	var values []store.OldValue
	if err := json.Unmarshal([]byte(rec.Value), &values); err != nil {
		t.Fatalf("%s companion %q is not the versioned format: %v", store.OldValuesName(name), rec.Value, err)
	}
	return values
}

// metadataOf returns the parsed __metadata__ companion, requiring its presence.
func metadataOf(t *testing.T, d *store.DB, projectID uint64, name string) *store.SecretMetadata {
	t.Helper()
	md, found, err := d.SecretMetadata(context.Background(), projectID, name)
	if err != nil || !found {
		t.Fatalf("SecretMetadata(%s): found=%v err=%v", name, found, err)
	}
	return md
}

// rewriteMetadata mutates a secret's __metadata__ companion in place. Tests
// use it to backdate schedule and deferral timestamps beyond what the store
// would reach on its own.
func rewriteMetadata(t *testing.T, d *store.DB, conn *sql.DB, projectID uint64, name string, mutate func(*store.SecretMetadata)) {
	t.Helper()
	ctx := context.Background()
	md, found, err := d.SecretMetadata(ctx, projectID, name)
	if err != nil || !found {
		t.Fatalf("SecretMetadata(%s): found=%v err=%v", name, found, err)
	}
	mutate(md)
	encoded, err := json.Marshal(md)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if _, err := conn.ExecContext(ctx,
		"UPDATE secrets SET value = $1 WHERE project_id = $2 AND name = $3",
		string(encoded), projectID, store.MetadataName(name)); err != nil {
		t.Fatalf("rewrite metadata: %v", err)
	}
}

// TestSecretVersionLifecycle walks the rotation lifecycle: seeding, rotation
// shifting the old version to previous, coexisting eviction, and the ticker
// statuses as a version ages from current to previous to retired.
func TestSecretVersionLifecycle(t *testing.T) {
	ctx := context.Background()
	d, dsn := openTestDB(t)
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "db_password", "v0", versionSetting(3, 7*24*time.Hour))

	// Seeding: one current version, a scheduled next rotation.
	md := metadataOf(t, d, home, "db_password")
	if len(md.Versions) != 1 || md.Current != md.Versions[0].UUID || md.Versions[0].Status != store.VersionCurrent {
		t.Fatalf("seeded metadata = %+v, want one current version", md)
	}
	if md.Created.IsZero() || md.Updated.IsZero() {
		t.Errorf("seeded metadata timestamps are zero: %+v", md)
	}
	if md.NextRotation == nil || time.Until(*md.NextRotation) < 29*24*time.Hour {
		t.Errorf("NextRotation = %v, want ~30d from now", md.NextRotation)
	}

	// ReadSecret returns the value with the current version UUID.
	value, readUUID, err := d.ReadSecret(ctx, home, "db_password")
	if err != nil {
		t.Fatalf("ReadSecret(): %v", err)
	}
	if value != "v0" || readUUID != md.Current {
		t.Errorf("ReadSecret() = %q, %q; want v0 and %q", value, readUUID, md.Current)
	}

	// First rotation: new value and UUID, old version becomes previous, no
	// eviction yet (coexisting 3).
	uuid0 := md.Current
	res, err := d.RotateSecret(ctx, home, "db_password", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	if res.Status != store.RotateApplied || res.Forced || res.Evicted != "" ||
		res.Value == "v0" || res.UUID == uuid0 {
		t.Fatalf("first rotation = %+v, want a new non-forced value", res)
	}
	if got := secretValue(t, d, home, "db_password"); got != res.Value {
		t.Errorf("stored value = %q, want the rotated value %q", got, res.Value)
	}
	md = metadataOf(t, d, home, "db_password")
	if len(md.Versions) != 2 || md.Current != res.UUID ||
		md.Versions[0].Status != store.VersionCurrent ||
		md.Versions[1].UUID != uuid0 || md.Versions[1].Status != store.VersionPrevious {
		t.Fatalf("post-rotation metadata = %+v, want [current, previous]", md)
	}
	if got := oldValuesOf(t, d, home, "db_password"); len(got) != 1 || got[0].UUID != uuid0 || got[0].Value != "v0" {
		t.Errorf("old values = %+v, want [{%s v0}]", got, uuid0)
	}

	// Ticker: current version ticks current; the previous one ticks previous
	// and is reported stale.
	if tr, err := d.Tick(ctx, res.UUID, "worker-1"); err != nil || tr.Status != store.TickCurrent || tr.Current != res.UUID {
		t.Errorf("Tick(current) = %+v, %v; want current", tr, err)
	}
	if tr, err := d.Tick(ctx, uuid0, "worker-1"); err != nil || tr.Status != store.TickPrevious || !tr.Stale || tr.Current != res.UUID {
		t.Errorf("Tick(previous) = %+v, %v; want previous and stale", tr, err)
	}

	// Second rotation keeps both previous versions.
	res2, err := d.RotateSecret(ctx, home, "db_password", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() #2: %v", err)
	}
	if res2.Evicted != "" {
		t.Errorf("second rotation evicted %q, want none yet", res2.Evicted)
	}
	md = metadataOf(t, d, home, "db_password")
	if len(md.Versions) != 3 || md.Current != res2.UUID {
		t.Fatalf("post-2-rotations metadata = %+v, want 3 versions", md)
	}
	if got := oldValuesOf(t, d, home, "db_password"); len(got) != 2 ||
		got[0].UUID != res.UUID || got[0].Value != res.Value ||
		got[1].UUID != uuid0 || got[1].Value != "v0" {
		t.Errorf("old values = %+v, want the two previous values newest first", got)
	}

	// Third rotation evicts the oldest version (v0). Age v0 out of the
	// "last hour" window first, so the rotation evicts it instead of
	// deferring on a recently used version.
	rewriteMetadata(t, d, conn, home, "db_password", func(md *store.SecretMetadata) {
		old := time.Now().UTC().Add(-2 * time.Hour)
		if md.Versions[2].Clients == nil {
			md.Versions[2].Clients = map[string]time.Time{}
		}
		md.Versions[2].LastUsed = old
		md.Versions[2].Clients["worker-1"] = old
	})
	res3, err := d.RotateSecret(ctx, home, "db_password", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() #3: %v", err)
	}
	if res3.Evicted != uuid0 {
		t.Errorf("third rotation evicted %q, want %q", res3.Evicted, uuid0)
	}
	md = metadataOf(t, d, home, "db_password")
	if len(md.Versions) != 3 || md.Current != res3.UUID {
		t.Fatalf("post-3-rotations metadata = %+v", md)
	}
	if got := oldValuesOf(t, d, home, "db_password"); len(got) != 2 ||
		got[0].UUID != res2.UUID || got[0].Value != res2.Value ||
		got[1].UUID != res.UUID || got[1].Value != res.Value {
		t.Errorf("old values = %+v, want the two newest previous values", got)
	}

	// The evicted version stays resolvable by the index and ticks retired.
	pid, name, err := d.VersionOf(ctx, uuid0)
	if err != nil || pid != home || name != "db_password" {
		t.Errorf("VersionOf(evicted) = %d, %q, %v; want the secret", pid, name, err)
	}
	if tr, err := d.Tick(ctx, uuid0, "worker-1"); err != nil || tr.Status != store.TickRetired || tr.Current != res3.UUID {
		t.Errorf("Tick(evicted) = %+v, %v; want retired pointing at %s", tr, err, res3.UUID)
	}

	// Companion records are store internals: never listed.
	list, err := d.ListSecrets(ctx, home)
	if err != nil {
		t.Fatalf("ListSecrets(): %v", err)
	}
	for _, s := range list {
		if strings.HasPrefix(s.Name, "__") {
			t.Errorf("ListSecrets() exposes companion %q", s.Name)
		}
	}
}

// TestSecretRotationDeferAndForce checks the defer gate: a rotation that would
// evict a version ticked within the last hour defers (recording deferred_since),
// and a deferral older than max_defer forces the rotation.
func TestSecretRotationDeferAndForce(t *testing.T) {
	ctx := context.Background()
	d, dsn := openTestDB(t)
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "api_key", "v0", versionSetting(2, 7*24*time.Hour))

	res, err := d.RotateSecret(ctx, home, "api_key", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	uuid0 := metadataOf(t, d, home, "api_key").Versions[1].UUID

	// Tick the previous version so it counts as in use.
	if tr, err := d.Tick(ctx, uuid0, "worker"); err != nil || tr.Status != store.TickPrevious {
		t.Fatalf("Tick(previous) = %+v, %v; want previous", tr, err)
	}

	// The next rotation would evict it: it defers and records when the
	// deferral began.
	res2, err := d.RotateSecret(ctx, home, "api_key", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() deferred: %v", err)
	}
	if res2.Status != store.RotateDeferred || res2.Forced {
		t.Fatalf("rotation = %+v, want deferred", res2)
	}
	if got := secretValue(t, d, home, "api_key"); got != res.Value {
		t.Errorf("value changed during a deferral: %q", got)
	}
	md := metadataOf(t, d, home, "api_key")
	if md.DeferredSince == nil {
		t.Fatal("DeferredSince not set after deferral")
	}
	since1 := *md.DeferredSince

	// A further deferral keeps the original marker, so the deferred duration
	// grows from the first deferral.
	if res3, err := d.RotateSecret(ctx, home, "api_key", store.RotateOptions{}); err != nil || res3.Status != store.RotateDeferred {
		t.Fatalf("second rotation = %+v, %v; want deferred", res3, err)
	}
	md = metadataOf(t, d, home, "api_key")
	if md.DeferredSince == nil || !md.DeferredSince.Equal(since1) {
		t.Errorf("DeferredSince moved from %v to %v; want the original marker", since1, md.DeferredSince)
	}

	// Backdating the marker past max_defer forces the rotation.
	rewriteMetadata(t, d, conn, home, "api_key", func(md *store.SecretMetadata) {
		past := time.Now().UTC().Add(-8 * 24 * time.Hour)
		md.DeferredSince = &past
	})
	res4, err := d.RotateSecret(ctx, home, "api_key", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() forced: %v", err)
	}
	if res4.Status != store.RotateApplied || !res4.Forced || res4.Value == res.Value {
		t.Fatalf("forced rotation = %+v, want a new forced value", res4)
	}
	if res4.Evicted != uuid0 {
		t.Errorf("forced rotation evicted %q, want %q", res4.Evicted, uuid0)
	}
	md = metadataOf(t, d, home, "api_key")
	if md.DeferredSince != nil {
		t.Errorf("DeferredSince = %v after rotation, want cleared", *md.DeferredSince)
	}
	if tr, err := d.Tick(ctx, uuid0, "worker"); err != nil || tr.Status != store.TickRetired {
		t.Errorf("Tick(evicted) = %+v, %v; want retired", tr, err)
	}
}

// TestSecretRotationDeferDisabled checks that defer_if_active: false rotates
// straight through a recently used version.
func TestSecretRotationDeferDisabled(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()
	home := seedProject(t, d, "home")

	s := versionSetting(2, 7*24*time.Hour)
	off := false
	s.Rotation.DeferIfActive = &off
	addVersionedSecret(t, d, home, "tok", "v0", s)

	if _, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{}); err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	uuid0 := metadataOf(t, d, home, "tok").Versions[1].UUID
	if _, err := d.Tick(ctx, uuid0, "worker"); err != nil {
		t.Fatalf("Tick(previous): %v", err)
	}
	res2, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() #2: %v", err)
	}
	if res2.Status != store.RotateApplied || res2.Forced || res2.Evicted != uuid0 {
		t.Errorf("rotation with defer disabled = %+v, want applied, not forced, evicting %s", res2, uuid0)
	}
}

// TestSecretRotationMaxDeferZero checks that max_defer 0 never forces: the
// rotation defers indefinitely while the evicted version is in use.
func TestSecretRotationMaxDeferZero(t *testing.T) {
	ctx := context.Background()
	d, dsn := openTestDB(t)
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "tok", "v0", versionSetting(2, 0))
	if _, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{}); err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	uuid0 := metadataOf(t, d, home, "tok").Versions[1].UUID
	if _, err := d.Tick(ctx, uuid0, "worker"); err != nil {
		t.Fatalf("Tick(previous): %v", err)
	}
	if res2, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{}); err != nil || res2.Status != store.RotateDeferred {
		t.Fatalf("rotation = %+v, %v; want deferred", res2, err)
	}
	rewriteMetadata(t, d, conn, home, "tok", func(md *store.SecretMetadata) {
		past := time.Now().UTC().Add(-100 * 24 * time.Hour)
		md.DeferredSince = &past
	})
	res3, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() past max_defer 0: %v", err)
	}
	if res3.Status != store.RotateDeferred || res3.Forced {
		t.Errorf("rotation with max_defer 0 = %+v, want still deferred", res3)
	}
}

// TestSecretRotationSkipDefer checks that admin actions (SkipDefer) bypass the
// defer gate without being reported as forced.
func TestSecretRotationSkipDefer(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "tok", "v0", versionSetting(2, 7*24*time.Hour))
	if _, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{}); err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	uuid0 := metadataOf(t, d, home, "tok").Versions[1].UUID
	if _, err := d.Tick(ctx, uuid0, "worker"); err != nil {
		t.Fatalf("Tick(previous): %v", err)
	}
	res2, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{SkipDefer: true})
	if err != nil {
		t.Fatalf("RotateSecret() skip-defer: %v", err)
	}
	if res2.Status != store.RotateApplied || res2.Forced || res2.Evicted != uuid0 {
		t.Errorf("skip-defer rotation = %+v, want applied, not forced, evicting %s", res2, uuid0)
	}
}

// TestSecretTicker checks ticker statuses, the per-client debounce, and client
// pruning.
func TestSecretTicker(t *testing.T) {
	ctx := context.Background()
	d, dsn := openTestDB(t)
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "tok", "v0", versionSetting(2, 7*24*time.Hour))
	cur := metadataOf(t, d, home, "tok").Current

	// Ticking the current version records the client.
	if tr, err := d.Tick(ctx, cur, "c1"); err != nil || tr.Status != store.TickCurrent || tr.Current != cur {
		t.Fatalf("Tick(current) = %+v, %v; want current", tr, err)
	}
	// An immediate repeat from the same client is debounced: still current,
	// and the client map is not rewritten.
	md := metadataOf(t, d, home, "tok")
	firstTick := md.Versions[0].Clients["c1"]
	if tr, err := d.Tick(ctx, cur, "c1"); err != nil || tr.Status != store.TickCurrent {
		t.Fatalf("Tick(current) again = %+v, %v; want current", tr, err)
	}
	md = metadataOf(t, d, home, "tok")
	if got := md.Versions[0].Clients["c1"]; !got.Equal(firstTick) {
		t.Errorf("debounced tick moved the client timestamp %v -> %v", firstTick, got)
	}
	// A different client is recorded alongside.
	if _, err := d.Tick(ctx, cur, "c2"); err != nil {
		t.Fatalf("Tick(c2): %v", err)
	}
	md = metadataOf(t, d, home, "tok")
	if _, ok := md.Versions[0].Clients["c1"]; !ok {
		t.Errorf("c1 missing from clients after c2 ticked: %+v", md.Versions[0].Clients)
	}

	// After a rotation the same UUID is previous (and stale).
	res, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	if tr, err := d.Tick(ctx, cur, "c1"); err != nil || tr.Status != store.TickPrevious || !tr.Stale || tr.Current != res.UUID {
		t.Errorf("Tick(previous) = %+v, %v; want previous and stale", tr, err)
	}

	// Age the previous version out of the "last hour" window so the next
	// rotation evicts it instead of deferring on a recently used version.
	rewriteMetadata(t, d, conn, home, "tok", func(md *store.SecretMetadata) {
		old := time.Now().UTC().Add(-2 * time.Hour)
		if md.Versions[1].Clients == nil {
			md.Versions[1].Clients = map[string]time.Time{}
		}
		md.Versions[1].LastUsed = old
		md.Versions[1].Clients["c1"] = old
	})

	// After another rotation (coexisting 2) the UUID is retired.
	res2, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{})
	if err != nil {
		t.Fatalf("RotateSecret() #2: %v", err)
	}
	if res2.Evicted != cur {
		t.Errorf("second rotation evicted %q, want %q", res2.Evicted, cur)
	}
	if tr, err := d.Tick(ctx, cur, "c1"); err != nil || tr.Status != store.TickRetired || tr.Current != res2.UUID {
		t.Errorf("Tick(retired) = %+v, %v; want retired", tr, err)
	}

	// Unknown UUIDs and missing clients are errors.
	if _, err := d.Tick(ctx, uuid.NewString(), "c1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Tick(unknown) error = %v, want store.ErrNotFound", err)
	}
	if _, err := d.Tick(ctx, cur, ""); err == nil {
		t.Error("Tick() without a client must fail")
	}

	// A client idle beyond 30 days is pruned by the next tick.
	rewriteMetadata(t, d, conn, home, "tok", func(md *store.SecretMetadata) {
		idle := time.Now().UTC().Add(-31 * 24 * time.Hour)
		if md.Versions[0].Clients == nil {
			md.Versions[0].Clients = map[string]time.Time{}
		}
		md.Versions[0].Clients["ancient"] = idle
	})
	if _, err := d.Tick(ctx, res2.UUID, "fresh"); err != nil {
		t.Fatalf("Tick(fresh): %v", err)
	}
	md = metadataOf(t, d, home, "tok")
	if _, ok := md.Versions[0].Clients["ancient"]; ok {
		t.Errorf("idle client not pruned: %+v", md.Versions[0].Clients)
	}
}

// TestSecretRotationSchedulingAndSilence checks which secrets the housekeeping
// pass sees: only secrets past their next rotation are due, silence is
// reported but only for secrets with a usage baseline.
func TestSecretRotationSchedulingAndSilence(t *testing.T) {
	ctx := context.Background()
	d, dsn := openTestDB(t)
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "db_password", "v0", versionSetting(2, 7*24*time.Hour))
	// A zero-period secret is never due.
	manual := versionSetting(2, 7 * 24 * time.Hour)
	manual.Rotation.Period = 0
	addVersionedSecret(t, d, home, "manual", "v0", manual)

	now := time.Now().UTC()
	if due, err := d.ListDueRotations(ctx, now); err != nil || len(due) != 0 {
		t.Fatalf("ListDueRotations() = %+v, %v; want none (30d out)", due, err)
	}

	// Backdating next_rotation makes the secret due.
	rewriteMetadata(t, d, conn, home, "db_password", func(md *store.SecretMetadata) {
		past := now.Add(-time.Hour)
		md.NextRotation = &past
	})
	due, err := d.ListDueRotations(ctx, now)
	if err != nil {
		t.Fatalf("ListDueRotations(): %v", err)
	}
	if len(due) != 1 || due[0].ProjectID != home || due[0].Name != "db_password" {
		t.Errorf("ListDueRotations() = %+v, want [db_password]", due)
	}

	// Rotating reschedules it out of the due set.
	if _, err := d.RotateSecret(ctx, home, "db_password", store.RotateOptions{}); err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	if due, err := d.ListDueRotations(ctx, now); err != nil || len(due) != 0 {
		t.Errorf("ListDueRotations() after rotation = %+v, %v; want none", due, err)
	}

	// Silence: never-used secrets have no baseline and are not reported; a
	// secret that was read and then goes quiet is.
	if sil, err := d.CheckSilence(ctx, 24*time.Hour, time.Now().UTC()); err != nil || len(sil) != 0 {
		t.Errorf("CheckSilence() before any use = %+v, %v; want none", sil, err)
	}
	if _, _, err := d.ReadSecret(ctx, home, "db_password"); err != nil {
		t.Fatalf("ReadSecret(): %v", err)
	}
	if sil, err := d.CheckSilence(ctx, 24*time.Hour, time.Now().UTC()); err != nil || len(sil) != 0 {
		t.Errorf("CheckSilence() right after a read = %+v, %v; want none", sil, err)
	}
	sil, err := d.CheckSilence(ctx, 24*time.Hour, time.Now().UTC().Add(25*time.Hour))
	if err != nil {
		t.Fatalf("CheckSilence(): %v", err)
	}
	if len(sil) != 1 || sil[0].ProjectID != home || sil[0].Name != "db_password" {
		t.Errorf("CheckSilence() after 25h quiet = %+v, want [db_password]", sil)
	}
}

// TestSecretDeletionRemovesCompanions checks the deletion invariant: removing
// a secret removes every companion and its version-index rows, so no version
// or previous value outlives the secret.
func TestSecretDeletionRemovesCompanions(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()
	home := seedProject(t, d, "home")

	addVersionedSecret(t, d, home, "tok", "v0", versionSetting(2, 7*24*time.Hour))
	if _, err := d.RotateSecret(ctx, home, "tok", store.RotateOptions{}); err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	md := metadataOf(t, d, home, "tok")
	seen := map[string]bool{}
	for _, v := range md.Versions {
		seen[v.UUID] = true
	}

	if err := d.DeleteSecret(ctx, home, "tok"); err != nil {
		t.Fatalf("DeleteSecret(): %v", err)
	}
	if _, err := d.Secret(ctx, home, "tok"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Secret() after delete = %v, want store.ErrNotFound", err)
	}
	for _, companion := range []string{store.SettingName("tok"), store.MetadataName("tok"), store.OldValuesName("tok")} {
		if _, err := d.Secret(ctx, home, companion); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("companion %s after delete: %v, want store.ErrNotFound", companion, err)
		}
	}
	for u := range seen {
		if _, _, err := d.VersionOf(ctx, u); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("VersionOf(%s) after delete = %v, want store.ErrNotFound", u, err)
		}
	}
	if _, err := d.Tick(ctx, md.Current, "worker"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Tick() after delete = %v, want store.ErrNotFound", err)
	}
}

// TestSecretLegacyHistoryReadAsEmpty checks that a legacy string-array
// __old_values__ companion (written before the secret was versioned) is read
// as an empty history rather than corrupting a rotation.
func TestSecretLegacyHistoryReadAsEmpty(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()
	home := seedProject(t, d, "home")

	// Two legacy rotations leave a plain-string history.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "db_password", Value: "old1"}); err != nil {
		t.Fatalf("AddSecret(): %v", err)
	}
	if _, err := d.UpdateSecret(ctx, home, "db_password", "old2"); err != nil {
		t.Fatalf("UpdateSecret(): %v", err)
	}
	hist, err := d.Secret(ctx, home, store.OldValuesName("db_password"))
	if err != nil {
		t.Fatalf("history companion: %v", err)
	}
	var legacy []string
	if err := json.Unmarshal([]byte(hist.Value), &legacy); err != nil || len(legacy) != 1 || legacy[0] != "old1" {
		t.Fatalf("legacy history = %q, %v; want [\"old1\"]", hist.Value, err)
	}

	// Versioning the secret and rotating replaces the legacy history with the
	// versioned one; the pre-versioning value is not carried over.
	if err := d.SetSecretSetting(ctx, home, "db_password", versionSetting(2, 7*24*time.Hour)); err != nil {
		t.Fatalf("SetSecretSetting(): %v", err)
	}
	md := metadataOf(t, d, home, "db_password")
	prevUUID := md.Current
	if _, err := d.RotateSecret(ctx, home, "db_password", store.RotateOptions{}); err != nil {
		t.Fatalf("RotateSecret(): %v", err)
	}
	if got := oldValuesOf(t, d, home, "db_password"); len(got) != 1 || got[0].UUID != prevUUID || got[0].Value != "old2" {
		t.Errorf("old values after first versioned rotation = %+v, want [{%s old2}]", got, prevUUID)
	}
}

// TestSecretSettingManagement checks SetSecretSetting validation, seeding, and
// rescheduling, and ReadSecret on a never-versioned secret.
func TestSecretSettingManagement(t *testing.T) {
	ctx := context.Background()
	d, _ := openTestDB(t)
	defer d.Close()
	home := seedProject(t, d, "home")

	// A setting is a companion of a secret: it needs the secret to exist.
	bad := store.Setting{Type: "secret", Generator: store.Generator{Kind: "random"}}
	if err := d.SetSecretSetting(ctx, home, "ghost", bad); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetSecretSetting(unknown secret) = %v, want store.ErrNotFound", err)
	}
	if err := d.SetSecretSetting(ctx, home, store.SettingName("x"), bad); !errors.Is(err, store.ErrReservedSecretName) {
		t.Errorf("SetSecretSetting(reserved name) = %v, want store.ErrReservedSecretName", err)
	}
	// Invalid settings are rejected before they are stored.
	if err := d.SetSecretSetting(ctx, home, "x", store.Setting{Type: "wat"}); err == nil {
		t.Error("SetSecretSetting(unknown type) must fail")
	}
	if err := d.SetSecretSetting(ctx, home, "x", store.Setting{Type: "secret", Generator: store.Generator{Kind: "nope"}}); err == nil {
		t.Error("SetSecretSetting(unknown generator) must fail")
	}

	// A never-versioned secret reads without a UUID.
	if err := d.AddSecret(ctx, store.SecretRecord{ProjectID: home, Name: "plain", Value: "v"}); err != nil {
		t.Fatalf("AddSecret(): %v", err)
	}
	if value, u, err := d.ReadSecret(ctx, home, "plain"); err != nil || value != "v" || u != "" {
		t.Errorf("ReadSecret(unversioned) = %q, %q, %v; want v with no UUID", value, u, err)
	}

	// Setting a period schedules the first rotation; replacing it with a
	// zero period unschedules it.
	addVersionedSecret(t, d, home, "tok", "v0", versionSetting(1, 7*24*time.Hour))
	md := metadataOf(t, d, home, "tok")
	if md.NextRotation == nil {
		t.Fatal("NextRotation not scheduled")
	}
	pid, name, err := d.VersionOf(ctx, md.Current)
	if err != nil || pid != home || name != "tok" {
		t.Errorf("VersionOf(seeded) = %d, %q, %v; want the secret", pid, name, err)
	}
	noPeriod := versionSetting(1, 7 * 24 * time.Hour)
	noPeriod.Rotation.Period = 0
	if err := d.SetSecretSetting(ctx, home, "tok", noPeriod); err != nil {
		t.Fatalf("SetSecretSetting(replace): %v", err)
	}
	md = metadataOf(t, d, home, "tok")
	if md.NextRotation != nil {
		t.Errorf("NextRotation = %v after zero period, want nil", *md.NextRotation)
	}
	if setting, found, err := d.SecretSetting(ctx, home, "tok"); err != nil || !found || setting.Rotation.Period.AsDuration() != 0 {
		t.Errorf("SecretSetting() = %+v, %v, %v; want the replaced setting", setting, found, err)
	}
}

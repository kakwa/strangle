package store_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

// TestOrgCollectionSchema checks that collection.yml is mirrored into the
// org/collection tables, that a reload overwrites the previous content and
// that the org/user/group many-to-many tables are migrated.
func TestOrgCollectionSchema(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.TestDSN(t, "schema")
	d, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)

	targets := []cfg.TargetConfig{{
		Name: "home", Org: cfg.DefaultOrg, Path: "/tmp/home", Schedule: "@every 1m",
		Playbooks: []cfg.PlaybookConfig{{Name: "site", Options: cfg.PlaybookOptions{User: "root"}}},
	}}
	if err := d.SyncCollections(ctx, targets); err != nil {
		t.Fatalf("SyncCollections: %v", err)
	}

	var path, options, playbooks, settings string
	if err := conn.QueryRow(`SELECT path, options::text, playbooks::text, settings::text
		FROM collections WHERE name = 'home'`).Scan(&path, &options, &playbooks, &settings); err != nil {
		t.Fatalf("query collection: %v", err)
	}
	if path != "/tmp/home" {
		t.Errorf("collection path = %q, want /tmp/home", path)
	}
	assertContains(t, options, `"User":"root"`)
	assertContains(t, playbooks, `"Name":"site"`)
	assertContains(t, settings, `"path":"/tmp/home"`)

	// A second load overwrites the row rather than appending to it.
	targets[0].Path = "/tmp/other"
	targets[0].Playbooks = nil
	if err := d.SyncCollections(ctx, targets); err != nil {
		t.Fatalf("second SyncCollections: %v", err)
	}
	if err := conn.QueryRow(`SELECT path, playbooks::text FROM collections WHERE name = 'home'`).
		Scan(&path, &playbooks); err != nil {
		t.Fatalf("query reloaded collection: %v", err)
	}
	if path != "/tmp/other" || playbooks != "[]" {
		t.Errorf("reloaded collection = (%q, %s), want (/tmp/other, [])", path, playbooks)
	}

	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM orgs WHERE name = 'default'`).Scan(&count); err != nil || count != 1 {
		t.Errorf("default org count = %d, %v; want 1", count, err)
	}
	for _, table := range []string{"org_users", "org_groups", "group_users"} {
		if err := conn.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Errorf("many-to-many table %s is missing: %v", table, err)
		}
	}

	// Removing a collection from the file removes its database row.
	if err := d.SyncCollections(ctx, []cfg.TargetConfig{{Name: "new", Path: "/tmp/new"}}); err != nil {
		t.Fatalf("third SyncCollections: %v", err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM collections WHERE name = 'home'`).Scan(&count); err != nil || count != 0 {
		t.Errorf("stale collection count = %d, %v; want 0", count, err)
	}
}

// TestHostAndRunSchema checks the context key of hosts, the jsonb facts
// column, the per-host run rows with their recap counters and the append-only
// per-run task results.
func TestHostAndRunSchema(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.TestDSN(t, "schema-runs")
	d, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)

	if err := d.SyncCollections(ctx, []cfg.TargetConfig{{Name: "home", Path: "/tmp/home"}}); err != nil {
		t.Fatalf("SyncCollections: %v", err)
	}

	save := func(playbook string, finished time.Time) {
		t.Helper()
		err := d.SaveRun(ctx, store.RunInput{
			Run: store.RunRecord{
				Target: "home", Playbook: playbook, Inventory: "hosts.ini",
				Check: true, StartedAt: finished.Add(-time.Minute), FinishedAt: finished,
			},
			Hosts: []store.HostRunRecord{{Host: "web1", Status: "changed", Ok: 2, Changed: 1}},
			Tasks: []store.TaskStateRecord{{Host: "web1", Task: "install nginx", Status: "changed"}},
			Facts: map[string]json.RawMessage{"web1": json.RawMessage(`{"os":"linux"}`)},
		})
		if err != nil {
			t.Fatalf("SaveRun(%s): %v", playbook, err)
		}
	}
	now := time.Now().UTC()
	save("site.yml", now)
	save("other.yml", now.Add(time.Hour))

	var contexts, linked, hostRuns int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM hosts WHERE name = 'web1'`).Scan(&contexts); err != nil || contexts != 2 {
		t.Errorf("host contexts = %d, %v; want 2", contexts, err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM hosts h
		JOIN collections c ON c.id = h.collection_id
		JOIN orgs o ON o.id = c.org_id
		WHERE h.name = 'web1' AND c.name = 'home' AND o.name = 'default'`).Scan(&linked); err != nil || linked != 2 {
		t.Errorf("linked hosts = %d, %v; want 2", linked, err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM host_runs hr
		JOIN hosts h ON h.id = hr.host_id
		JOIN runs r ON r.id = hr.run_id
		WHERE h.name = 'web1' AND r."check" = true`).Scan(&hostRuns); err != nil || hostRuns != 2 {
		t.Errorf("host runs = %d, %v; want 2", hostRuns, err)
	}

	// The recap counters are plain columns of host_runs.
	var status, facts string
	var changed int
	if err := conn.QueryRow(`SELECT hr.status, hr.changed, h.facts::text FROM host_runs hr
		JOIN hosts h ON h.id = hr.host_id
		WHERE h.playbook = 'site.yml'`).Scan(&status, &changed, &facts); err != nil {
		t.Fatalf("query host run: %v", err)
	}
	if status != "changed" || changed != 1 {
		t.Errorf("host run = (%q, changed=%d), want (changed, 1)", status, changed)
	}
	testutil.AssertJSONEqual(t, json.RawMessage(facts), json.RawMessage(`{"os":"linux"}`))

	// task_run_results is append-only: the same task name reappears in every
	// run of the host's context.
	var taskRows int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM task_run_results tr
		JOIN hosts h ON h.id = tr.host_id
		WHERE h.name = 'web1' AND tr.task = 'install nginx'`).Scan(&taskRows); err != nil || taskRows != 2 {
		t.Errorf("task run results = %d, %v; want 2", taskRows, err)
	}

	// check is a run-level column on runs, not repeated per host row.
	var checked int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM runs WHERE "check" = true`).Scan(&checked); err != nil || checked != 2 {
		t.Errorf("check runs = %d, %v; want 2", checked, err)
	}
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	// PostgreSQL's jsonb output inserts spaces after colons and commas.
	compact := strings.NewReplacer(": ", ":", ", ", ",").Replace(got)
	if !strings.Contains(compact, want) {
		t.Errorf("json %q does not contain %q", got, want)
	}
}

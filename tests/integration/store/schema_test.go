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
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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

// legacyRunRecord mirrors the runs table written by strangle before the run's
// raw captured output and playbook-level logs/errors were dropped from the
// schema. It exists only to build a pre-upgrade database fixture.
type legacyRunRecord struct {
	ID           uint64 `gorm:"primaryKey"`
	Target       string `gorm:"size:255"`
	Playbook     string `gorm:"size:512"`
	StartedAt    time.Time
	FinishedAt   time.Time
	DurationMS   int64
	ExitCode     int
	Success      bool
	Hosts        int
	ChangedHosts int
	FailedHosts  int
	Output       string `gorm:"type:text"`
	State        string `gorm:"size:32"`
	Canceled     bool
	Check        bool
	Comment      string `gorm:"size:1024"`
	Limit        string `gorm:"column:host_limit;size:512"`
	JobID        string `gorm:"size:64"`
	Inventory    string `gorm:"size:1024"`
	Logs         string `gorm:"type:text"`
	Errors       string `gorm:"type:text"`
}

func (legacyRunRecord) TableName() string { return "runs" }

// TestDropLegacyRunColumns checks that opening a PostgreSQL database created by
// an older version of strangle — where runs still carried the raw output,
// playbook-level logs and errors, and the per-host ansible_runs table existed —
// drops all of that while preserving the stored run rows.
func TestDropLegacyRunColumns(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.TestDSN(t, "schema-legacy")

	raw, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("raw postgres open: %v", err)
	}
	if err := raw.AutoMigrate(&legacyRunRecord{}); err != nil {
		t.Fatalf("AutoMigrate legacy runs: %v", err)
	}
	if err := raw.Exec(`CREATE TABLE ansible_runs (
		id UUID PRIMARY KEY,
		run_id BIGINT NOT NULL,
		host_id BIGINT NOT NULL,
		tasks JSONB,
		stats JSONB)`).Error; err != nil {
		t.Fatalf("create ansible_runs: %v", err)
	}
	now := time.Now().UTC()
	legacyRun := legacyRunRecord{
		ID: 1, Target: "home", Playbook: "site.yml",
		StartedAt: now.Add(-time.Minute), FinishedAt: now,
		ExitCode: 0, Success: true, Hosts: 1,
		Output: "PLAY [all] ***\nok: [web1]",
		Logs:   `[{ "event": "play_start", "message": "Bootstrap hosts" }]`,
	}
	if err := raw.Create(&legacyRun).Error; err != nil {
		t.Fatalf("insert legacy run: %v", err)
	}
	if err := raw.Exec(`INSERT INTO ansible_runs (id, run_id, host_id)
		VALUES ('11111111-1111-1111-1111-111111111111', 1, 1)`).Error; err != nil {
		t.Fatalf("insert legacy ansible_run: %v", err)
	}
	sqlDB, err := raw.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	d, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("store.Open(legacy): %v", err)
	}
	defer d.Close()
	conn := testutil.SQLDB(t, dsn)

	for _, col := range []string{"output", "logs", "errors"} {
		var n int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
			WHERE table_name = 'runs' AND column_name = $1`, col).Scan(&n); err != nil {
			t.Fatalf("inspect runs.%s: %v", col, err)
		}
		if n != 0 {
			t.Errorf("runs.%s still present after upgrade", col)
		}
	}

	var tables int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM information_schema.tables
		WHERE table_name = 'ansible_runs'`).Scan(&tables); err != nil {
		t.Fatalf("inspect ansible_runs: %v", err)
	}
	if tables != 0 {
		t.Errorf("ansible_runs table still present after upgrade")
	}

	run, err := d.Run(ctx, 1)
	if err != nil {
		t.Fatalf("Run(1): %v", err)
	}
	if run.Target != "home" || run.Playbook != "site.yml" || !run.Success {
		t.Errorf("legacy run not preserved: %+v", run)
	}
}

package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDialectorFor(t *testing.T) {
	cases := []struct {
		dsn  string
		name string
		err  string // expected error substring; empty means success
	}{
		{"postgres://user:pass@host:5432/db", "postgres", ""},
		{"postgresql://user@host/db", "postgres", ""},
		{"POSTGRES://host/db", "postgres", ""},
		{"/var/lib/strangle/strangle.db", "sqlite", ""},
		{"./data.db", "sqlite", ""},
		{"file:/var/lib/strangle/strangle.db", "sqlite", ""},
		{"sqlite:///var/lib/strangle/strangle.db", "sqlite", ""},
		{"sqlite3://./data.db", "sqlite", ""},
		{"", "", "empty"},
		{"   ", "", "empty"},
	}
	for _, c := range cases {
		d, err := dialectorFor(c.dsn)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("dialectorFor(%q) = (%q, %v), want error containing %q", c.dsn, d.name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("dialectorFor(%q) error: %v", c.dsn, err)
		}
		if d.name != c.name {
			t.Fatalf("dialectorFor(%q).name = %q, want %q", c.dsn, d.name, c.name)
		}
		if d.open == nil {
			t.Fatalf("dialectorFor(%q) returned a nil dialector", c.dsn)
		}
	}
}

// TestSQLiteRoundTrip exercises the Store surface on a temporary SQLite file,
// the backend a bare file DSN selects. It covers the queries rewritten to be
// dialect-portable (ListHosts, HostRuns), jsonb-as-BLOB columns, the host
// state and pruning paths, and unique-constraint translation to
// gorm.ErrDuplicatedKey.
func TestSQLiteRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "strangle.db")
	d, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer d.Close()

	ctx := context.Background()
	// PruneHosts cuts against the real clock, so the fixtures must be
	// relative to now: every host ends up stale (older than the hour-long
	// delay) by the time the test prunes.
	now := time.Now().UTC()
	t1 := now.Add(-72 * time.Hour)
	t2 := t1.Add(24 * time.Hour)
	t3 := t2.Add(24 * time.Hour)

	// Unique-constraint translation must hold on SQLite as on PostgreSQL.
	if _, err := d.CreateOrg(ctx, "acme"); err != nil {
		t.Fatalf("CreateOrg(acme): %v", err)
	}
	if _, err := d.CreateOrg(ctx, "acme"); !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("CreateOrg(acme) again: want gorm.ErrDuplicatedKey, got %v", err)
	}
	orgs, err := d.ListOrgs(ctx)
	if err != nil {
		t.Fatalf("ListOrgs: %v", err)
	}
	if len(orgs) != 2 {
		t.Fatalf("ListOrgs: want default + acme, got %d orgs", len(orgs))
	}

	save := func(rec RunRecord, hosts []HostRunRecord, tasks []TaskStateRecord,
		facts map[string]json.RawMessage) (uint64, error) {
		// The queue worker finalizes runs; mark them completed so retention
		// may consider them.
		rec.StartedAt = rec.FinishedAt.Add(-10 * time.Second)
		rec.State = RunStateCompleted
		in := RunInput{Run: rec, Hosts: hosts, Tasks: tasks, Facts: facts}
		if err := d.CreateRun(ctx, &in.Run); err != nil {
			return 0, err
		}
		if err := d.SaveRun(ctx, in); err != nil {
			return 0, err
		}
		return in.Run.ID, nil
	}

	// Run 1: two hosts in one context.
	r1, err := save(
		RunRecord{Target: "home", Playbook: "site.yml", Inventory: "inv/one",
			FinishedAt: t1, DurationMS: 10000, ExitCode: 0, Success: true,
			Hosts: 2, ChangedHosts: 1},
		[]HostRunRecord{
			{Target: "home", Host: "web1", Status: "changed", Ok: 10, Changed: 3},
			{Target: "home", Host: "db1", Status: "ok", Ok: 10},
		},
		[]TaskStateRecord{
			{Target: "home", Host: "web1", Task: "install nginx", Status: "changed", LastRunAt: t1, LastDiff: "+nginx"},
			{Target: "home", Host: "db1", Task: "start postgres", Status: "ok", LastRunAt: t1},
		},
		map[string]json.RawMessage{"web1": json.RawMessage(`{"os":"linux"}`)},
	)
	if err != nil {
		t.Fatalf("save run 1: %v", err)
	}

	// Run 2: same hostname, different playbook context, with refreshed facts.
	r2, err := save(
		RunRecord{Target: "home", Playbook: "site2.yml", Inventory: "inv/two",
			FinishedAt: t2, DurationMS: 5000, ExitCode: 0, Success: true, Hosts: 1},
		[]HostRunRecord{{Target: "home", Host: "web1", Status: "ok", Ok: 5}},
		nil,
		map[string]json.RawMessage{"web1": json.RawMessage(`{"os":"linux","kernel":"6.1"}`)},
	)
	if err != nil {
		t.Fatalf("save run 2: %v", err)
	}

	// Run 3: back in run 1's context; only db1 answers the recap, so web1's
	// state is left untouched.
	r3, err := save(
		RunRecord{Target: "home", Playbook: "site.yml", Inventory: "inv/one",
			FinishedAt: t3, DurationMS: 7000, ExitCode: 2, Success: false,
			Hosts: 1, FailedHosts: 1},
		[]HostRunRecord{{Target: "home", Host: "db1", Status: "failed", Ok: 4, Failed: 1}},
		[]TaskStateRecord{
			{Target: "home", Host: "db1", Task: "migrate schema", Status: "failed", LastRunAt: t3, LastError: "boom"},
		},
		nil,
	)
	if err != nil {
		t.Fatalf("save run 3: %v", err)
	}

	runs, err := d.ListRuns(ctx, 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 3 || runs[0].ID != r3 || runs[2].ID != r1 {
		t.Fatalf("ListRuns: want 3 runs newest first (r3..r1), got %v", runs)
	}
	full, err := d.Run(ctx, r1)
	if err != nil || full.ID != r1 {
		t.Fatalf("Run(r1) = %+v, %v; want the stored run", full, err)
	}

	hosts, err := d.ListHosts(ctx)
	if err != nil {
		t.Fatalf("ListHosts: %v", err)
	}
	if len(hosts) != 2 {
		t.Fatalf("ListHosts: want 2 (one row per target+hostname), got %d: %+v", len(hosts), hosts)
	}
	byName := map[string]HostRecord{}
	for _, h := range hosts {
		if h.Target != "home" {
			t.Fatalf("ListHosts: host %s has target %q, want home", h.Name, h.Target)
		}
		byName[h.Name] = h
	}
	web1, ok := byName["web1"]
	if !ok {
		t.Fatalf("ListHosts: web1 missing: %+v", hosts)
	}
	if !web1.LastRunAt.Equal(t2) || web1.LastStatus != "ok" {
		t.Fatalf("ListHosts: web1 should show its latest appearance (run 2), got %+v", web1)
	}
	// Facts live on the latest row, i.e. the one run 2 wrote.
	if string(web1.Facts) != `{"os":"linux","kernel":"6.1"}` {
		t.Fatalf("ListHosts: web1 facts not round-tripped, got %s", web1.Facts)
	}
	db1, ok := byName["db1"]
	if !ok {
		t.Fatalf("ListHosts: db1 missing: %+v", hosts)
	}
	if !db1.LastRunAt.Equal(t3) || db1.LastStatus != "failed" {
		t.Fatalf("ListHosts: db1 should be failed, got %+v", db1)
	}
	if len(db1.Facts) != 0 {
		t.Fatalf("ListHosts: db1 never reported facts, got %s", db1.Facts)
	}

	// Two context rows share the hostname; the run history must list each run
	// once, newest first, without duplicates.
	webRuns, err := d.HostRuns(ctx, "web1", 0)
	if err != nil {
		t.Fatalf("HostRuns(web1): %v", err)
	}
	if len(webRuns) != 2 || webRuns[0].RunID != r2 || webRuns[1].RunID != r1 {
		t.Fatalf("HostRuns(web1): want r2 then r1, got %+v", webRuns)
	}
	dbRuns, err := d.HostRuns(ctx, "db1", 0)
	if err != nil {
		t.Fatalf("HostRuns(db1): %v", err)
	}
	if len(dbRuns) != 2 || dbRuns[0].RunID != r3 || dbRuns[1].RunID != r1 {
		t.Fatalf("HostRuns(db1): want r3 then r1, got %+v", dbRuns)
	}

	tasks, err := d.RunTasks(ctx, r1)
	if err != nil {
		t.Fatalf("RunTasks(r1): %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("RunTasks(r1): want 2 tasks, got %d", len(tasks))
	}
	changes, err := d.HostChanges(ctx, "db1", 10)
	if err != nil {
		t.Fatalf("HostChanges(db1): %v", err)
	}
	foundMigrate := false
	for _, c := range changes {
		if c.Task == "migrate schema" && c.Status == "failed" {
			foundMigrate = true
		}
	}
	if !foundMigrate {
		t.Fatalf("HostChanges(db1): want the failed migrate task, got %+v", changes)
	}

	// Retention: keep the two newest runs, then drop stale hosts.
	pruned, err := d.PruneRuns(ctx, "home", RetentionPolicy{MaxCount: 2})
	if err != nil {
		t.Fatalf("PruneRuns: %v", err)
	}
	if pruned.Runs != 1 {
		t.Fatalf("PruneRuns: want 1 run removed, got %+v", pruned)
	}
	runs, err = d.ListRuns(ctx, 10)
	if err != nil {
		t.Fatalf("ListRuns after prune: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("ListRuns after prune: want 2 runs, got %d", len(runs))
	}
	webRuns, err = d.HostRuns(ctx, "web1", 0)
	if err != nil {
		t.Fatalf("HostRuns(web1) after prune: %v", err)
	}
	if len(webRuns) != 1 || webRuns[0].RunID != r2 {
		t.Fatalf("HostRuns(web1) after prune: want only r2, got %+v", webRuns)
	}
	// Every host was last seen days ago, so all three context rows are past
	// the hour-long delay and are removed.
	removed, err := d.PruneHosts(ctx, "home", time.Hour)
	if err != nil {
		t.Fatalf("PruneHosts: %v", err)
	}
	if removed != 3 {
		t.Fatalf("PruneHosts: want 3 stale hosts removed, got %d", removed)
	}
	hosts, err = d.ListHosts(ctx)
	if err != nil {
		t.Fatalf("ListHosts after prune: %v", err)
	}
	if len(hosts) != 0 {
		t.Fatalf("ListHosts after prune: want no hosts, got %+v", hosts)
	}
}

// TestSaveRunRetryIsIdempotent covers the queue's retry path: a failed
// playbook is recorded before its job returns an error, so River re-runs the
// job with the same run ID. Finalizing that run again must replace the first
// attempt's per-run rows instead of inserting duplicate primary keys.
func TestSaveRunRetryIsIdempotent(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "strangle.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	run := RunRecord{
		Target: "home", Playbook: "site.yml", FinishedAt: time.Now().UTC(),
		ExitCode: 2, Success: false, Hosts: 2,
	}
	if err := d.CreateRun(ctx, &run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	in := RunInput{
		Run: run,
		Hosts: []HostRunRecord{
			{Host: "web1", Status: "ok", Ok: 1},
			{Host: "db1", Status: "failed", Failed: 1},
		},
		Tasks: []TaskStateRecord{
			{Host: "web1", Task: "install", Status: "ok"},
			{Host: "db1", Task: "configure", Status: "failed"},
		},
		Facts: map[string]json.RawMessage{"web1": json.RawMessage(`{"os":"linux"}`)},
	}
	if err := d.SaveRun(ctx, in); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}

	// Same run ID, second attempt: only web1 answers and the task now changes.
	in.Hosts = []HostRunRecord{{Host: "web1", Status: "changed", Changed: 1}}
	in.Tasks = []TaskStateRecord{{Host: "web1", Task: "install", Status: "changed"}}
	in.Facts = nil
	if err := d.SaveRun(ctx, in); err != nil {
		t.Fatalf("SaveRun retry: %v", err)
	}

	count := func(model any) int64 {
		t.Helper()
		var n int64
		if err := d.gdb.Model(model).Where("run_id = ?", run.ID).Count(&n).Error; err != nil {
			t.Fatalf("count %T: %v", model, err)
		}
		return n
	}
	if n := count(&HostRun{}); n != 1 {
		t.Errorf("host_runs = %d, want 1", n)
	}
	if n := count(&TaskRunResult{}); n != 1 {
		t.Errorf("task_run_results = %d, want 1", n)
	}
	history, err := d.HostRuns(ctx, "web1", 0)
	if err != nil || len(history) != 1 || history[0].Status != "changed" {
		t.Fatalf("HostRuns(web1) after retry = %+v, %v; want one changed run", history, err)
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

// rawOpen connects to a SQLite database without running strangle's migrations,
// so a test can build a database in a previous schema.
func rawOpen(path string) (*gorm.DB, error) {
	dia, err := dialectorFor(path)
	if err != nil {
		return nil, err
	}
	return gorm.Open(dia.open, &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
}

// TestDropLegacyRunColumns verifies that opening a database created by an older
// version of strangle — where runs still carried the raw captured output,
// playbook-level logs and errors, and the per-host ansible_runs table existed —
// removes all of that while preserving the run rows already stored.
func TestDropLegacyRunColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	// Build a pre-upgrade database: the old runs table plus ansible_runs.
	legacy, err := rawOpen(path)
	if err != nil {
		t.Fatalf("rawOpen: %v", err)
	}
	if err := legacy.AutoMigrate(&legacyRunRecord{}); err != nil {
		t.Fatalf("AutoMigrate legacy runs: %v", err)
	}
	if err := legacy.Exec(`CREATE TABLE ansible_runs (
		id TEXT PRIMARY KEY,
		run_id INTEGER NOT NULL,
		host_id INTEGER NOT NULL,
		tasks TEXT,
		stats TEXT)`).Error; err != nil {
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
	if err := legacy.Create(&legacyRun).Error; err != nil {
		t.Fatalf("insert legacy run: %v", err)
	}
	if err := legacy.Exec(`INSERT INTO ansible_runs (id, run_id, host_id)
		VALUES ('11111111-1111-1111-1111-111111111111', 1, 1)`).Error; err != nil {
		t.Fatalf("insert legacy ansible_run: %v", err)
	}
	sqlDB, err := legacy.DB()
	if err != nil {
		t.Fatalf("acquire legacy sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	// Opening with the current schema must drop the legacy columns and table.
	d, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}
	defer d.Close()

	for _, col := range []string{"output", "logs", "errors"} {
		var n int
		if err := d.gdb.Raw(`SELECT COUNT(*) FROM pragma_table_info('runs') WHERE name = ?`, col).
			Scan(&n).Error; err != nil {
			t.Fatalf("inspect runs.%s: %v", col, err)
		}
		if n != 0 {
			t.Errorf("runs.%s still present after upgrade", col)
		}
	}

	var tables []string
	if err := d.gdb.Raw(`SELECT name FROM sqlite_master
		WHERE type = 'table' AND name = 'ansible_runs'`).Scan(&tables).Error; err != nil {
		t.Fatalf("inspect ansible_runs: %v", err)
	}
	if len(tables) != 0 {
		t.Errorf("ansible_runs table still present after upgrade")
	}

	// The pre-upgrade run row survives with its data intact.
	run, err := d.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run(1): %v", err)
	}
	if run.Target != "home" || run.Playbook != "site.yml" || !run.Success {
		t.Errorf("legacy run not preserved: %+v", run)
	}
}

func TestSleepFor(t *testing.T) {
	if !sleepFor(context.Background(), 0) {
		t.Fatal("a zero-length pause on a live context should succeed")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepFor(ctx, time.Hour) {
		t.Fatal("a canceled context must interrupt the pause")
	}
}

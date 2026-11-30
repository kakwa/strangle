package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

func openStore(t *testing.T) *store.DB {
	t.Helper()
	return testutil.OpenDB(t, "store")
}

func testRun(target, playbook string, finished time.Time) store.RunRecord {
	started := finished.Add(-time.Duration(len(playbook)) * time.Second)
	return store.RunRecord{
		Target:       target,
		Playbook:     playbook,
		StartedAt:    started,
		FinishedAt:   finished,
		DurationMS:   int64(len(playbook) * 1000),
		ExitCode:     0,
		Success:      true,
		Hosts:        2,
		ChangedHosts: 1,
		FailedHosts:  0,
	}
}

func TestStoreSaveRunAndQueries(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	defer s.Close()

	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)

	in := store.RunInput{
		Run: func() store.RunRecord {
			r := testRun("home", "site.yml", t1)
			r.Output = "PLAY [all] ***\nfull output\n"
			return r
		}(),
		Hosts: []store.HostRunRecord{
			{Target: "home", Host: "h1", Status: "changed", Ok: 10, Changed: 2},
			{Target: "home", Host: "h2", Status: "ok", Ok: 10},
		},
		Tasks: []store.TaskStateRecord{
			{Target: "home", Host: "h1", Task: "Install nginx", Status: "changed", LastDiff: "-a\n+b"},
			{Target: "home", Host: "h1", Task: "Start nginx", Status: "ok"},
		},
	}
	if err := s.SaveRun(ctx, in); err != nil {
		t.Fatalf("SaveRun() error: %v", err)
	}

	runs, err := s.ListRuns(ctx, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns() = %v, %v", runs, err)
	}
	if runs[0].ID == 0 {
		t.Error("run ID not assigned")
	}
	full, err := s.Run(ctx, runs[0].ID)
	if err != nil || full.Output != "PLAY [all] ***\nfull output\n" {
		t.Errorf("Run() = %+v, %v; want the captured output", full, err)
	}
	if _, err := s.Run(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Run(unknown) error = %v, want store.ErrNotFound", err)
	}

	// Only hosts seen in the recap exist; h3 never ran, so it has no row.
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 2 {
		t.Fatalf("ListHosts() = %v, %v", hosts, err)
	}
	byName := map[string]store.HostRecord{}
	for _, h := range hosts {
		byName[h.Name] = h
	}
	if h1 := byName["h1"]; h1.LastStatus != "changed" {
		t.Errorf("h1 = %+v, want last status changed", h1)
	}
	if byName["h1"].LastChangeAt == nil || !byName["h1"].LastChangeAt.Equal(t1) {
		t.Errorf("h1.LastChangeAt = %v, want %v", byName["h1"].LastChangeAt, t1)
	}
	if run := byName["h1"].LastRun; run == nil || run.RunID != runs[0].ID || run.Playbook != "site.yml" {
		t.Errorf("h1.LastRun = %+v, want the site.yml recap", run)
	}
	if last := byName["h1"].LastRuns["site.yml"]; last.RunID != runs[0].ID {
		t.Errorf("h1.LastRuns[site.yml] = %+v, want run %d", last, runs[0].ID)
	}
	if _, ok := byName["h3"]; ok {
		t.Error("h3 was never in the recap, want no host row")
	}

	hostRuns, err := s.HostRuns(ctx, "h1", 10)
	if err != nil || len(hostRuns) != 1 {
		t.Fatalf("HostRuns(h1) = %v, %v", hostRuns, err)
	}
	if hostRuns[0].Status != "changed" || hostRuns[0].Changed != 2 {
		t.Errorf("HostRuns(h1)[0] = %+v", hostRuns[0])
	}
	if hostRuns[0].RunID != runs[0].ID || hostRuns[0].Playbook != "site.yml" {
		t.Errorf("HostRuns(h1)[0] run fields = %+v", hostRuns[0])
	}

	changes, err := s.HostChanges(ctx, "h1", 10)
	if err != nil || len(changes) != 2 {
		t.Fatalf("HostChanges(h1) = %v, %v", changes, err)
	}
	// Both tasks carry the same run timestamp, so their relative order is
	// unspecified; find the changed task by name instead of by position.
	var install *store.TaskStateRecord
	for i := range changes {
		if changes[i].Task == "Install nginx" {
			install = &changes[i]
		}
	}
	if install == nil || install.LastDiff != "-a\n+b" {
		t.Errorf("Install nginx change = %+v, want diff -a\\n+b", install)
	}

	history, err := s.RunTasks(ctx, runs[0].ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("RunTasks() = %v, %v; want both parsed task results", history, err)
	}
	if history[0].Task != "Install nginx" || history[0].Status != "changed" ||
		history[0].Diff != "-a\n+b" || history[0].RunID != runs[0].ID {
		t.Errorf("RunTasks()[0] = %+v", history[0])
	}
	if _, err := s.RunTasks(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunTasks(unknown) error = %v, want store.ErrNotFound", err)
	}

	// A host sharing a prefix must not leak its task states.
	in2 := store.RunInput{
		Run:   testRun("home", "site.yml", t2),
		Hosts: []store.HostRunRecord{{Target: "home", Host: "h10", Status: "ok", Ok: 1}},
		Tasks: []store.TaskStateRecord{{Target: "home", Host: "h10", Task: "Install nginx", Status: "changed", LastDiff: "x"}},
	}
	if err := s.SaveRun(ctx, in2); err != nil {
		t.Fatalf("SaveRun() error: %v", err)
	}
	run2, err := s.ListRuns(ctx, 1)
	if err != nil || len(run2) != 1 {
		t.Fatalf("ListRuns() after second save = %v, %v", run2, err)
	}
	history2, err := s.RunTasks(ctx, run2[0].ID)
	if err != nil || len(history2) != 1 || history2[0].Host != "h10" {
		t.Errorf("RunTasks(run 2) = %v, %v; want the h10 task", history2, err)
	}
	changes, err = s.HostChanges(ctx, "h1", 10)
	if err != nil || len(changes) != 2 {
		t.Fatalf("HostChanges(h1) after h10 run = %v, %v", changes, err)
	}
	for _, c := range changes {
		if c.Host != "h1" {
			t.Errorf("HostChanges(h1) leaked host %q", c.Host)
		}
	}

	// The same host name in another target is a distinct host: host runs and
	// task states stay scoped per target.
	in3 := store.RunInput{
		Run:   testRun("other", "site.yml", t2.Add(time.Second)),
		Hosts: []store.HostRunRecord{{Target: "other", Host: "h1", Status: "ok", Ok: 3}},
		Tasks: []store.TaskStateRecord{{Target: "other", Host: "h1", Task: "Reboot", Status: "changed", LastDiff: "y"}},
	}
	if err := s.SaveRun(ctx, in3); err != nil {
		t.Fatalf("SaveRun() #3 error: %v", err)
	}
	if hosts, _ := s.ListHosts(ctx); len(hosts) != 4 {
		t.Errorf("ListHosts() = %d hosts, want 4 (3 home + 1 other)", len(hosts))
	}
	hostRuns, err = s.HostRuns(ctx, "h1", 10)
	if err != nil || len(hostRuns) != 2 {
		t.Fatalf("HostRuns(h1) = %v, %v; want one per target", hostRuns, err)
	}
	targetsSeen := map[string]bool{}
	for _, hr := range hostRuns {
		targetsSeen[hr.Target] = true
	}
	if !targetsSeen["home"] || !targetsSeen["other"] {
		t.Errorf("HostRuns(h1) targets = %v, want home and other", targetsSeen)
	}
	changes, err = s.HostChanges(ctx, "h1", 10)
	if err != nil || len(changes) != 3 {
		t.Fatalf("HostChanges(h1) = %v, %v; want 2 home + 1 other", changes, err)
	}

	// The saved runs are still queryable through ListRuns after the pruning
	// and target-scoping checks above.
	runs, err = s.ListRuns(ctx, 10)
	if err != nil || len(runs) != 3 {
		t.Fatalf("ListRuns() = %v, %v; want 3 saved runs", runs, err)
	}
	byTarget := map[string]int{}
	for _, r := range runs {
		byTarget[r.Target]++
	}
	if byTarget["home"] != 2 || byTarget["other"] != 1 {
		t.Errorf("runs by target = %v", byTarget)
	}
}

func TestStoreFactsAreRefreshedOnlyWhenPresent(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	defer s.Close()

	facts := json.RawMessage(`{"ansible_hostname":"web1"}`)
	in := store.RunInput{
		Run:   testRun("home", "site.yml", time.Now().UTC()),
		Hosts: []store.HostRunRecord{{Host: "web1", Status: "ok", Ok: 1}},
		Facts: map[string]json.RawMessage{"web1": facts},
	}
	if err := s.SaveRun(ctx, in); err != nil {
		t.Fatalf("SaveRun() error: %v", err)
	}
	host := func() store.HostRecord {
		t.Helper()
		hosts, err := s.ListHosts(ctx)
		if err != nil || len(hosts) != 1 {
			t.Fatalf("ListHosts() = %v, %v", hosts, err)
		}
		return hosts[0]
	}
	testutil.AssertJSONEqual(t, host().Facts, facts)

	in.Run = testRun("home", "site.yml", time.Now().UTC().Add(time.Hour))
	in.Facts = nil
	if err := s.SaveRun(ctx, in); err != nil {
		t.Fatalf("SaveRun() without facts: %v", err)
	}
	testutil.AssertJSONEqual(t, host().Facts, facts)

	updated := json.RawMessage(`{"ansible_hostname":"web1","os":"linux"}`)
	in.Run = testRun("home", "site.yml", time.Now().UTC().Add(2*time.Hour))
	in.Facts = map[string]json.RawMessage{"web1": updated}
	if err := s.SaveRun(ctx, in); err != nil {
		t.Fatalf("SaveRun() with updated facts: %v", err)
	}
	testutil.AssertJSONEqual(t, host().Facts, updated)
}

func TestStoreListHostsLastRunsByPlaybook(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	defer s.Close()

	t1 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	for _, in := range []store.RunInput{
		{
			Run:   testRun("home", "site.yml", t1),
			Hosts: []store.HostRunRecord{{Host: "web1", Status: "ok", Ok: 1}},
		},
		{
			Run:   testRun("home", "common.yml", t2),
			Hosts: []store.HostRunRecord{{Host: "web1", Status: "changed", Changed: 2}},
		},
	} {
		if err := s.SaveRun(ctx, in); err != nil {
			t.Fatalf("SaveRun(%s): %v", in.Run.Playbook, err)
		}
	}

	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("ListHosts() = %v, %v", hosts, err)
	}
	record := hosts[0]
	if len(record.LastRuns) != 2 {
		t.Fatalf("LastRuns = %+v, want one entry per playbook", record.LastRuns)
	}
	if record.LastRuns["site.yml"].Status != "ok" {
		t.Errorf("site.yml last run = %+v, want ok", record.LastRuns["site.yml"])
	}
	if record.LastRuns["common.yml"].Status != "changed" {
		t.Errorf("common.yml last run = %+v, want changed", record.LastRuns["common.yml"])
	}
	if record.LastRun == nil || record.LastRun.Playbook != "common.yml" {
		t.Errorf("LastRun = %+v, want the newer common.yml recap", record.LastRun)
	}
	if record.LastRun.Changed != 2 || record.LastRun.DurationMS != int64(len("common.yml")*1000) {
		t.Errorf("LastRun counters = %+v, want the common.yml recap counters", record.LastRun)
	}
}

func TestStoreEmptyCollectionsAreNotNull(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	defer s.Close()

	if runs, err := s.HostRuns(ctx, "missing", 10); err != nil || runs == nil {
		t.Fatalf("HostRuns() = %v, %v; want non-nil empty slice", runs, err)
	}
	if changes, err := s.HostChanges(ctx, "missing", 10); err != nil || changes == nil {
		t.Fatalf("HostChanges() = %v, %v; want non-nil empty slice", changes, err)
	}
	if runs, err := s.ListRuns(ctx, 10); err != nil || runs == nil {
		t.Fatalf("ListRuns() = %v, %v; want non-nil empty slice", runs, err)
	}
	if hosts, err := s.ListHosts(ctx); err != nil || hosts == nil {
		t.Fatalf("ListHosts() = %v, %v; want non-nil empty slice", hosts, err)
	}
}

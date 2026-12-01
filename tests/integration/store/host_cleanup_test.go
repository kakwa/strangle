package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/kakwa/strangle/model"
)

func seedHostRun(t *testing.T, st *store.DB, id uint64, project string, finished time.Time, hosts []string) {
	t.Helper()
	run := testRun(project, "site", finished)
	run.ID = id
	run.State = store.RunStateCompleted

	recaps := make([]store.HostRunRecord, 0, len(hosts))
	tasks := make([]store.TaskStateRecord, 0, len(hosts))
	for _, name := range hosts {
		recaps = append(recaps, store.HostRunRecord{Host: name, Ok: 1})
		tasks = append(tasks, store.TaskStateRecord{Host: name, Task: "install", Status: "ok", LastRunID: id})
	}
	if err := st.SaveRun(context.Background(), store.RunInput{
		Run: run, Hosts: recaps, Tasks: tasks,
	}); err != nil {
		t.Fatalf("SaveRun(%d) error: %v", id, err)
	}
}

func TestStorePruneHosts(t *testing.T) {
	st := openStore(t)
	defer st.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	// home/old was last seen 72h ago (stale past the 24h delay), home/recent
	// 1h ago (fresh), and edge/old 72h ago but in another project.
	seedHostRun(t, st, 1, "home", now.Add(-72*time.Hour), []string{"old", "recent"})
	seedHostRun(t, st, 2, "home", now.Add(-time.Hour), []string{"recent"})
	seedHostRun(t, st, 3, "edge", now.Add(-72*time.Hour), []string{"old"})

	removed, err := st.PruneHosts(ctx, "home", 24*time.Hour)
	if err != nil {
		t.Fatalf("PruneHosts() error: %v", err)
	}
	if removed != 1 {
		t.Fatalf("PruneHosts() = %d, want 1", removed)
	}

	hosts, err := st.ListHosts(ctx)
	if err != nil {
		t.Fatalf("ListHosts() error: %v", err)
	}
	if len(hosts) != 2 {
		t.Fatalf("remaining hosts = %v, want recent (home) and old (edge)", hosts)
	}
	for _, h := range hosts {
		if h.Project == "home" && h.Name == "old" {
			t.Error("stale home host was not removed")
		}
		if h.Project == "edge" && h.Name == "old" {
			// Same name, different project: kept.
			continue
		}
	}

	// The removed host's per-host recaps and task history are gone, but the
	// edge host with the same name keeps its own history.
	hostRuns, err := st.HostRuns(ctx, "old", 10)
	if err != nil {
		t.Fatalf("HostRuns() error: %v", err)
	}
	if len(hostRuns) != 1 || hostRuns[0].Project != "edge" {
		t.Fatalf("HostRuns(old) = %v, want only the edge run", hostRuns)
	}
	changes, err := st.HostChanges(ctx, "old", 10)
	if err != nil {
		t.Fatalf("HostChanges() error: %v", err)
	}
	if len(changes) != 1 || changes[0].Project != "edge" {
		t.Fatalf("HostChanges(old) = %v, want only the edge task", changes)
	}

	// A disabled policy never deletes anything.
	before, _ := st.ListHosts(ctx)
	removed, err = st.PruneHosts(ctx, "home", 0)
	if err != nil || removed != 0 {
		t.Fatalf("disabled PruneHosts() = %d, %v", removed, err)
	}
	after, _ := st.ListHosts(ctx)
	if len(after) != len(before) {
		t.Errorf("disabled policy removed hosts: %v", after)
	}
}

package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	store "github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

// The match query parameter filters before pagination, so a client can search
// the whole list with cursors and the filter survives into the page links.
func TestListMatchFilter(t *testing.T) {
	st := testutil.OpenDB(t, "list-match")
	defer st.Close()
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	seedRunAt(t, st, "home", "site", "web-01", base)
	seedRunAt(t, st, "home", "site", "web-02", base.Add(time.Hour))
	seedRunAt(t, st, "home", "other", "db-01", base.Add(2*time.Hour))
	s := newOrgServer(st)

	t.Run("hosts", func(t *testing.T) {
		rec := doGet(t, s, "/api/v1/orgs/default/collections/home/hosts?limit=1&match=WEB")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET hosts: status = %d, body %s", rec.Code, rec.Body.String())
		}
		hosts, links := decodeList[store.HostRecord](t, rec.Body.Bytes())
		if len(hosts) != 1 || hosts[0].Name != "web-01" {
			t.Fatalf("hosts = %+v, want only web-01", hosts)
		}
		if hosts[0].LastRun == nil || hosts[0].LastRun.Playbook != "site" ||
			hosts[0].LastRun.Status != "ok" || hosts[0].LastRun.RunID == 0 {
			t.Fatalf("web-01 last_run = %+v, want the seeded site recap", hosts[0].LastRun)
		}
		if last := hosts[0].LastRuns["site"]; last.RunID != hosts[0].LastRun.RunID {
			t.Fatalf("web-01 last_runs[site] = %+v, want run %d", last, hosts[0].LastRun.RunID)
		}
		if !links.HasMore || links.NextQS["match"] != "WEB" {
			t.Fatalf("links = %+v, want has_more with match preserved", links)
		}

		rec = doGet(t, s, "/api/v1/orgs/default/collections/home/hosts?match=DB-01")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET hosts filtered: status = %d, body %s", rec.Code, rec.Body.String())
		}
		hosts, _ = decodeList[store.HostRecord](t, rec.Body.Bytes())
		if len(hosts) != 1 || hosts[0].Name != "db-01" {
			t.Fatalf("hosts = %+v, want only db-01", hosts)
		}
	})

	t.Run("playbooks", func(t *testing.T) {
		rec := doGet(t, s, "/api/v1/orgs/default/collections/home/playbooks?match=SITE")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET playbooks: status = %d, body %s", rec.Code, rec.Body.String())
		}
		pbs, _ := decodeList[playbookInfo](t, rec.Body.Bytes())
		if len(pbs) != 1 || pbs[0].Name != "site" {
			t.Fatalf("playbooks = %+v, want only site", pbs)
		}
	})
}

// A host-scoped run can be queued before it has a per-host recap. It is still
// part of the host's last_run payload so the UI can show it without polling
// every host's run history.
func TestHostListIncludesQueuedRun(t *testing.T) {
	st := testutil.OpenDB(t, "host-list-queued")
	defer st.Close()
	seedRunAt(t, st, "home", "site", "web-01", time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC))
	if err := st.SaveRun(context.Background(), store.RunInput{
		Run: store.RunRecord{
			Target: "home", Playbook: "adhoc", Limit: "web-01",
			StartedAt: time.Date(2026, 11, 24, 13, 0, 0, 0, time.UTC),
			State:     store.RunStateQueued,
		},
	}); err != nil {
		t.Fatalf("SaveRun(queued): %v", err)
	}
	s := newOrgServer(st)

	rec := doGet(t, s, "/api/v1/orgs/default/collections/home/hosts?match=web-01")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET hosts: status = %d, body %s", rec.Code, rec.Body.String())
	}
	hosts, _ := decodeList[store.HostRecord](t, rec.Body.Bytes())
	if len(hosts) != 1 {
		t.Fatalf("hosts = %+v, want only web-01", hosts)
	}
	adhoc, ok := hosts[0].LastRuns["adhoc"]
	if !ok || adhoc.Status != store.RunStateQueued {
		t.Fatalf("last_runs[adhoc] = %+v, want the queued run", adhoc)
	}
	if hosts[0].LastRun == nil || hosts[0].LastRun.RunID != adhoc.RunID {
		t.Fatalf("last_run = %+v, want the newer queued run %d", hosts[0].LastRun, adhoc.RunID)
	}
}

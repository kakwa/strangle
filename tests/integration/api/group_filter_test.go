package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	store "github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

// The group query parameter filters the host list by inventory group. The
// column holds comma-separated names in the database and is split into the
// record's Groups list on read, so the filter matches on the split values.
func TestListHostsGroupFilter(t *testing.T) {
	dsn := testutil.TestDSN(t, "group-filter")
	st, err := store.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	seedRunAt(t, st, "home", "site", "web1", base)
	seedRunAt(t, st, "home", "site", "web2", base.Add(time.Hour))
	seedRunAt(t, st, "home", "site", "db1", base.Add(2*time.Hour))

	// Groups are written by the inventory sync, not by run recaps: set the
	// column directly on the rows SaveRun created.
	db := testutil.SQLDB(t, dsn)
	for name, groups := range map[string]string{
		"web1": "all,web",
		"web2": "all,web,nginx",
		"db1":  "all,db",
	} {
		if _, err := db.Exec("UPDATE hosts SET groups = $1 WHERE name = $2", groups, name); err != nil {
			t.Fatalf("set groups on %s: %v", name, err)
		}
	}

	s := newProjectServer(st)
	hostNames := func(query string) []string {
		t.Helper()
		rec := doGet(t, s, "/api/v1/projects/home/hosts"+query)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET hosts%s: status = %d, body %s", query, rec.Code, rec.Body.String())
		}
		hosts, _ := decodeList[store.HostRecord](t, rec.Body.Bytes())
		names := make([]string, 0, len(hosts))
		for _, h := range hosts {
			names = append(names, h.Name)
		}
		return names
	}

	// No filter: every host, and the groups round-trip into the records.
	if got := hostNames(""); len(got) != 3 {
		t.Fatalf("hosts = %v, want all three", got)
	}
	rec := doGet(t, s, "/api/v1/projects/home/hosts?group=web")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET hosts?group=web: status = %d, body %s", rec.Code, rec.Body.String())
	}
	hosts, _ := decodeList[store.HostRecord](t, rec.Body.Bytes())
	if len(hosts) != 2 || hosts[0].Name != "web1" || hosts[1].Name != "web2" {
		t.Fatalf("group=web hosts = %+v, want web1 and web2", hosts)
	}
	for _, h := range hosts {
		if len(h.Groups) < 2 {
			t.Errorf("%s groups = %v, want the stored list", h.Name, h.Groups)
		}
	}

	// A group shared by every host still returns every host.
	if got := hostNames("?group=all"); len(got) != 3 {
		t.Fatalf("group=all hosts = %v, want all three", got)
	}
	// A group with no members returns an empty page, not an error.
	if got := hostNames("?group=absent"); len(got) != 0 {
		t.Fatalf("group=absent hosts = %v, want none", got)
	}
	// The group filter composes with the name match filter.
	if got := hostNames("?match=web1&group=db"); len(got) != 0 {
		t.Fatalf("match=web1&group=db hosts = %v, want none", got)
	}
	if got := hostNames("?match=web&group=web"); len(got) != 2 {
		t.Fatalf("match=web&group=web hosts = %v, want web1 and web2", got)
	}
}

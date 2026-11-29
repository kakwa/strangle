package api_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/tests/testutil"
)

// Listing responses are envelopes everywhere. The host-scoped runs URL is the
// one the UI polls most often, so exercise its full next/prev walk here.
func TestHostRunsPaginationEnvelope(t *testing.T) {
	st := testutil.OpenDB(t, "api-pagination")
	defer st.Close()
	base := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for i := range 3 {
		seedRunAt(t, st, "home", "site", "web1", base.Add(time.Duration(i)*time.Hour))
	}
	s := newOrgServer(st)
	path := "/api/v1/orgs/default/collections/home/playbooks/site/hosts/web1/runs"

	first := doGet(t, s, path+"?limit=1")
	if first.Code != http.StatusOK {
		t.Fatalf("GET %s: status = %d, body %s", path, first.Code, first.Body.String())
	}
	runs, links := decodeList[store.HostRunRecord](t, first.Body.Bytes())
	if len(runs) != 1 || !links.HasMore || links.Limit != 1 {
		t.Fatalf("first page = %d runs, links %+v, want one run with has_more", len(runs), links)
	}
	if links.NextQS["limit"] != "1" || links.NextQS["cursor"] == "" {
		t.Fatalf("next_qs = %v, want limit and cursor", links.NextQS)
	}
	if links.Self == "" || links.First == "" || links.Next == "" || links.Prev != "" {
		t.Fatalf("links = %+v, want self/first/next and no prev", links)
	}
	if parsed, err := url.Parse(links.Next); err != nil || parsed.Query().Get("cursor") == "" {
		t.Errorf("next link = %q, want an absolute URL with a cursor (%v)", links.Next, err)
	}

	second := doGet(t, s, path+"?"+encodeQS(links.NextQS))
	if second.Code != http.StatusOK {
		t.Fatalf("GET next page: status = %d, body %s", second.Code, second.Body.String())
	}
	secondRuns, secondLinks := decodeList[store.HostRunRecord](t, second.Body.Bytes())
	if len(secondRuns) != 1 || secondRuns[0].RunID != runs[0].RunID-1 {
		t.Fatalf("second page = %+v, want the next older run", secondRuns)
	}
	if secondLinks.Prev == "" || secondLinks.PrevQS["cursor"] == "" {
		t.Fatalf("second page links = %+v, want a prev link", secondLinks)
	}

	back := doGet(t, s, path+"?"+encodeQS(secondLinks.PrevQS))
	if back.Code != http.StatusOK {
		t.Fatalf("GET prev page: status = %d, body %s", back.Code, back.Body.String())
	}
	backRuns, _ := decodeList[store.HostRunRecord](t, back.Body.Bytes())
	if len(backRuns) != 1 || backRuns[0].RunID != runs[0].RunID {
		t.Fatalf("prev page = %+v, want the first run again", backRuns)
	}
}

func encodeQS(values map[string]string) string {
	q := url.Values{}
	for k, v := range values {
		q.Set(k, v)
	}
	return q.Encode()
}

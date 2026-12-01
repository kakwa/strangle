package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func paginationRequest(project string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, project, nil)
	r.Host = "api.example.com"
	return r
}

func TestMatchFilter(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  bool
	}{
		{query: "", want: true},
		{query: "?match=", want: true},
		{query: "?match=web", want: true},
		{query: "?match=WEB-01", want: true},
		{query: "?match=%20web%20", want: true},
		{query: "?match=db", want: false},
	} {
		r := paginationRequest("/api/v1/articles" + tc.query)
		if got := matchFilter(r, "Web-01"); got != tc.want {
			t.Errorf("matchFilter(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestPaginateFirstNextPrev(t *testing.T) {
	items := []uint64{100, 99, 98, 97}
	key := numericKey

	first, err := paginate(paginationRequest("/api/v1/articles?limit=2&status=published"), items, 10, key)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Data) != 2 || first.Data[0] != 100 || first.Data[1] != 99 {
		t.Fatalf("first page data = %v, want [100 99]", first.Data)
	}
	if !first.Links.HasMore {
		t.Error("first page has_more = false, want true")
	}
	if first.Links.NextQS["status"] != "published" || first.Links.NextQS["limit"] != "2" {
		t.Errorf("next_qs = %v, want limit/status preserved", first.Links.NextQS)
	}
	wantNext := encodeCursor(numericKey(99), "")
	if first.Links.NextQS["cursor"] != wantNext {
		t.Errorf("next cursor = %q, want %q", first.Links.NextQS["cursor"], wantNext)
	}

	second, err := paginate(paginationRequest("/api/v1/articles?limit=2&status=published&cursor="+wantNext), items, 10, key)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(second.Data) != 2 || second.Data[0] != 98 || second.Data[1] != 97 {
		t.Fatalf("second page data = %v, want [98 97]", second.Data)
	}
	if second.Links.HasMore {
		t.Error("last page has_more = true, want false")
	}
	if second.Links.Next != "" || len(second.Links.NextQS) != 0 {
		t.Errorf("last page next link = %q/%v, want empty", second.Links.Next, second.Links.NextQS)
	}
	if second.Links.PrevQS["cursor"] != encodeCursor(numericKey(98), "prev") {
		t.Errorf("prev cursor = %q, want a prev-direction cursor on the first item of page 2", second.Links.PrevQS["cursor"])
	}

	back, err := paginate(paginationRequest("/api/v1/articles?limit=2&cursor="+second.Links.PrevQS["cursor"]), items, 10, key)
	if err != nil {
		t.Fatalf("prev page: %v", err)
	}
	if len(back.Data) != 2 || back.Data[0] != 100 || back.Data[1] != 99 {
		t.Fatalf("prev page data = %v, want the first page again", back.Data)
	}
}

func TestPaginateRejectsBadQuery(t *testing.T) {
	key := numericKey
	for _, project := range []string{
		"/api/v1/articles?limit=abc",
		"/api/v1/articles?limit=0",
		"/api/v1/articles?cursor=not-a-cursor",
	} {
		_, err := paginate(paginationRequest(project), []uint64{1}, 10, key)
		if err == nil {
			t.Errorf("paginate(%s) succeeded, want a 400 error", project)
			continue
		}
		se, ok := err.(*statusError)
		if !ok || se.code != http.StatusBadRequest {
			t.Errorf("paginate(%s) error = %v, want status 400", project, err)
		}
	}
}

func TestPaginateCapsLimit(t *testing.T) {
	page, err := paginate(paginationRequest("/api/v1/articles?limit=9999"), []uint64{1}, 10,
		numericKey)
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	if page.Links.Limit != maxListLimit {
		t.Errorf("limit = %d, want %d", page.Links.Limit, maxListLimit)
	}
}

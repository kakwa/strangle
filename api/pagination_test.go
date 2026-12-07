package api

import (
	"net/http"
	"net/http/httptest"

	"github.com/moogar0880/problems"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func paginationRequest(project string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, project, nil)
	r.Host = "api.example.com"
	return r
}

var _ = Describe("matchFilter", func() {
	for _, tc := range []struct {
		name  string
		query string
		want  bool
	}{
		{name: "no query", query: "", want: true},
		{name: "empty match", query: "?match=", want: true},
		{name: "case-insensitive substring", query: "?match=web", want: true},
		{name: "uppercase query", query: "?match=WEB-01", want: true},
		{name: "surrounding spaces", query: "?match=%20web%20", want: true},
		{name: "no match", query: "?match=db", want: false},
	} {
		It(tc.name, func() {
			r := paginationRequest("/api/v1/articles" + tc.query)
			Expect(matchFilter(r, "Web-01")).To(Equal(tc.want))
		})
	}
})

var _ = Describe("paginate", func() {
	It("walks first, next and prev cursors preserving other query params", func() {
		items := []uint64{100, 99, 98, 97}
		key := numericKey

		first, err := paginate(paginationRequest("/api/v1/articles?limit=2&status=published"), items, 10, key)
		Expect(err).ToNot(HaveOccurred())
		Expect(first.Data).To(Equal([]uint64{100, 99}))
		Expect(first.Links.HasMore).To(BeTrue())
		Expect(first.Links.NextQS).To(HaveKeyWithValue("status", "published"))
		Expect(first.Links.NextQS).To(HaveKeyWithValue("limit", "2"))
		wantNext := encodeCursor(numericKey(99), "")
		Expect(first.Links.NextQS["cursor"]).To(Equal(wantNext))

		second, err := paginate(paginationRequest("/api/v1/articles?limit=2&status=published&cursor="+wantNext), items, 10, key)
		Expect(err).ToNot(HaveOccurred())
		Expect(second.Data).To(Equal([]uint64{98, 97}))
		Expect(second.Links.HasMore).To(BeFalse())
		Expect(second.Links.Next).To(BeEmpty())
		Expect(second.Links.NextQS).To(BeEmpty())
		Expect(second.Links.PrevQS["cursor"]).To(Equal(encodeCursor(numericKey(98), "prev")))

		back, err := paginate(paginationRequest("/api/v1/articles?limit=2&cursor="+second.Links.PrevQS["cursor"]), items, 10, key)
		Expect(err).ToNot(HaveOccurred())
		Expect(back.Data).To(Equal([]uint64{100, 99}))
	})

	It("rejects a bad query with a 400 error", func() {
		key := numericKey
		for _, project := range []string{
			"/api/v1/articles?limit=abc",
			"/api/v1/articles?limit=0",
			"/api/v1/articles?cursor=not-a-cursor",
		} {
			_, err := paginate(paginationRequest(project), []uint64{1}, 10, key)
			Expect(err).ToNot(BeNil(), "paginate(%s) succeeded, want a 400 error", project)
			if err == nil {
				continue
			}
			p, ok := err.(*problems.Problem)
			Expect(ok && p.Status == http.StatusBadRequest).To(BeTrue(),
				"paginate(%s) error = %v, want status 400", project, err)
		}
	})

	It("caps the limit at maxListLimit", func() {
		page, err := paginate(paginationRequest("/api/v1/articles?limit=9999"), []uint64{1}, 10,
			numericKey)
		Expect(err).ToNot(HaveOccurred())
		Expect(page.Links.Limit).To(Equal(maxListLimit))
	})
})

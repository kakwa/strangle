package api_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/google/uuid"
	"github.com/kakwa/strangle/api"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// secretValueResponse is the create/rotate/read response for secrets: the
// value is shown once, and the UUID identifies the current version for
// versioned secrets.
type secretValueResponse struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	UUID  string `json:"uuid"`
}

type tickPreviousResponse struct {
	Status  string `json:"status"`
	Current string `json:"current"`
}

type tickRetiredResponse struct {
	Current string `json:"current"`
}

// randomSetting is a setting JSON fragment: type secret, random generator,
// 30d period, two coexisting values.
const randomSetting = `{"type":"secret","generator":{"kind":"random","length":16},"rotation":{"period":"30d","coexisting":2}}`

var _ = Describe("Versioned Secret Read", func() {
	It("reads back legacy and versioned secrets, and keeps companion records internal", func() {
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"

		// A legacy secret (no setting) reads back without a UUID.
		Expect(postJSON(GinkgoT(), s, base, `{"name":"plain","value":"plain-value"}`, nil).Code).
			To(Equal(http.StatusCreated))
		rec := doGet(GinkgoT(), s, base+"/plain")
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusOK))
		var plain secretValueResponse
		Expect(json.NewDecoder(rec.Body).Decode(&plain)).To(Succeed())
		Expect(plain.Name).To(Equal("plain"))
		Expect(plain.Value).To(Equal("plain-value"))
		Expect(plain.UUID).To(BeEmpty())

		// A versioned secret reads back with the current version UUID, which
		// the create response also carried.
		created := postVersioned(GinkgoT(), s, base, `{"name":"tok","setting":`+randomSetting+`}`)
		Expect(created.UUID).ToNot(BeEmpty())
		rec = doGet(GinkgoT(), s, base+"/tok")
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusOK))
		var got secretValueResponse
		Expect(json.NewDecoder(rec.Body).Decode(&got)).To(Succeed())
		Expect(got.Name).To(Equal("tok"))
		Expect(got.Value).To(Equal(created.Value))
		Expect(got.UUID).To(Equal(created.UUID))

		// Companion records are never listed or readable as secrets.
		list := listSecrets(GinkgoT(), s, base)
		Expect(list, "want the two created secrets only").To(HaveLen(2))
		for _, e := range list {
			Expect(e.Name, "listing leaked a companion record").ToNot(ContainSubstring("__"))
		}
		// Companion names are rejected across the API surface, not just on
		// create: their documents (including old values) must stay internal.
		Expect(doGet(GinkgoT(), s, base+"/__setting__tok").Code).To(Equal(http.StatusBadRequest))
		Expect(doGet(GinkgoT(), s, base+"/__old_values__tok").Code).To(Equal(http.StatusBadRequest))
		Expect(postJSON(GinkgoT(), s, base, `{"name":"__setting__x","value":"v"}`, nil).Code).
			To(Equal(http.StatusBadRequest))
		Expect(deleteWith(GinkgoT(), s, base+"/__setting__tok", nil).Code).To(Equal(http.StatusBadRequest))

		// An unknown secret is a 404.
		Expect(doGet(GinkgoT(), s, base+"/nope").Code).To(Equal(http.StatusNotFound))
	})
})

var _ = Describe("Generated Secret Create", func() {
	It("generates the first value from every generator kind", func() {
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"

		// random: the requested length, from the default alnum charset.
		got := postVersioned(GinkgoT(), s, base, `{"name":"r","setting":{"type":"secret","generator":{"kind":"random","length":16}}}`)
		Expect(got.Value, "want length 16").To(HaveLen(16))

		// uuid: a parseable v4 UUID.
		got = postVersioned(GinkgoT(), s, base, `{"name":"u","setting":{"type":"secret","generator":{"kind":"uuid"}}}`)
		_, err := uuid.Parse(got.Value)
		Expect(err, "uuid generator produced %q", got.Value).ToNot(HaveOccurred())

		// hex: 2*length hex chars.
		got = postVersioned(GinkgoT(), s, base, `{"name":"h","setting":{"type":"secret","generator":{"kind":"hex","length":8}}}`)
		Expect(got.Value, "want 16 hex chars").To(HaveLen(16))
		Expect(isHex(got.Value), got.Value).To(BeTrue())

		// base64: decodes to the requested byte length.
		got = postVersioned(GinkgoT(), s, base, `{"name":"b","setting":{"type":"secret","generator":{"kind":"base64","length":16}}}`)
		dec, err := base64.StdEncoding.DecodeString(got.Value)
		Expect(err, "base64 generator produced %q", got.Value).ToNot(HaveOccurred())
		Expect(dec, "want 16 encoded bytes").To(HaveLen(16))

		// passphrase: the requested word count, dash-joined.
		got = postVersioned(GinkgoT(), s, base, `{"name":"p","setting":{"type":"secret","generator":{"kind":"passphrase","words":4}}}`)
		Expect(strings.Split(got.Value, "-"), "want 4 dash-joined words").To(HaveLen(4))

		// login+password: a JSON object with both halves generated.
		got = postVersioned(GinkgoT(), s, base, `{"name":"lp","setting":{"type":"login+password","generator":{"login":{"kind":"random","length":8},"password":{"kind":"random","length":12}}}}`)
		var creds struct {
			Login    string `json:"login"`
			Password string `json:"password"`
		}
		Expect(json.Unmarshal([]byte(got.Value), &creds), "login+password value %q is not an object", got.Value).To(Succeed())
		Expect(creds.Login).To(HaveLen(8))
		Expect(creds.Password).To(HaveLen(12))

		// An unknown generator kind with no value to fall back on is a 400.
		Expect(postJSON(GinkgoT(), s, base, `{"name":"bad","setting":{"type":"secret","generator":{"kind":"nope"}}}`, nil).Code).
			To(Equal(http.StatusBadRequest))

		// Every generated secret is version-managed: it reads back with a
		// UUID that the ticker accepts.
		for _, name := range []string{"r", "u", "h", "b", "p", "lp"} {
			rec := doGet(GinkgoT(), s, base+"/"+name)
			Expect(rec.Code, name).To(Equal(http.StatusOK))
			var g secretValueResponse
			Expect(json.NewDecoder(rec.Body).Decode(&g)).To(Succeed())
			Expect(g.UUID, "secret %s is not version-managed", name).ToNot(BeEmpty())
			Expect(postJSON(GinkgoT(), s, "/api/v1/ticker/"+g.UUID, `{"client":"c"}`, nil).Code, name).
				To(Equal(http.StatusNoContent))
		}
	})
})

var _ = Describe("Versioned Secret Rotation", func() {
	It("rotates manually and via /rotate, and reports previous and retired versions", func() {
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"
		tick := "/api/v1/ticker/"

		created := postVersioned(GinkgoT(), s, base, `{"name":"tok","setting":`+randomSetting+`}`)
		uuid0 := created.UUID

		// PUT on a versioned secret is a manual rotation: the value is
		// replaced, a new UUID is issued, the old one becomes previous.
		rec := putJSON(GinkgoT(), s, base+"/tok", `{"name":"tok","value":"manual-v2"}`, nil)
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusOK))
		var v2 secretValueResponse
		Expect(json.NewDecoder(rec.Body).Decode(&v2)).To(Succeed())
		Expect(v2.Value).To(Equal("manual-v2"))
		Expect(v2.UUID).ToNot(BeEmpty())
		Expect(v2.UUID).ToNot(Equal(uuid0))
		uuid1 := v2.UUID

		// The old version ticks as previous, naming the current one.
		rec = postJSON(GinkgoT(), s, tick+uuid0, `{"client":"w1"}`, nil)
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusOK))
		var prev tickPreviousResponse
		Expect(json.NewDecoder(rec.Body).Decode(&prev)).To(Succeed())
		Expect(prev.Status).To(Equal("previous"))
		Expect(prev.Current).To(Equal(uuid1))

		// The current version ticks silently.
		Expect(postJSON(GinkgoT(), s, tick+uuid1, `{"client":"w1"}`, nil).Code).To(Equal(http.StatusNoContent))

		// POST /rotate with no body generates a value from the setting. With
		// two coexisting values, uuid0 leaves the valid set.
		rec = postJSON(GinkgoT(), s, base+"/tok/rotate", `{}`, nil)
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusOK))
		var v3 secretValueResponse
		Expect(json.NewDecoder(rec.Body).Decode(&v3)).To(Succeed())
		Expect(v3.UUID).ToNot(BeEmpty())
		Expect(v3.UUID).ToNot(Equal(uuid1))
		Expect(v3.UUID).ToNot(Equal(uuid0))
		Expect(v3.Value, "want the generated length 16").To(HaveLen(16))
		uuid2 := v3.UUID

		// uuid0 is now retired: the ticker answers 410 with the current UUID.
		rec = postJSON(GinkgoT(), s, tick+uuid0, `{"client":"w1"}`, nil)
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusGone))
		var gone tickRetiredResponse
		Expect(json.NewDecoder(rec.Body).Decode(&gone)).To(Succeed())
		Expect(gone.Current).To(Equal(uuid2))

		// uuid1 is still valid (second of two coexisting): previous, not gone.
		Expect(postJSON(GinkgoT(), s, tick+uuid1, `{"client":"w1"}`, nil).Code).To(Equal(http.StatusOK))

		// GET reflects the latest rotation.
		var read secretValueResponse
		Expect(json.NewDecoder(doGet(GinkgoT(), s, base+"/tok").Body).Decode(&read)).To(Succeed())
		Expect(read.Value).To(Equal(v3.Value))
		Expect(read.UUID).To(Equal(uuid2))
	})
})

var _ = Describe("Rotate Endpoint", func() {
	It("requires a rotation setting, accepts an explicit value, and 404s unknown secrets", func() {
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"

		// Without a setting the endpoint refuses to generate.
		Expect(postJSON(GinkgoT(), s, base, `{"name":"plain","value":"v"}`, nil).Code).To(Equal(http.StatusCreated))
		Expect(postJSON(GinkgoT(), s, base+"/plain/rotate", `{}`, nil).Code).To(Equal(http.StatusBadRequest))

		// With a setting, an explicit value wins over generation.
		created := postVersioned(GinkgoT(), s, base, `{"name":"tok","setting":`+randomSetting+`}`)
		rec := postJSON(GinkgoT(), s, base+"/tok/rotate", `{"value":"explicit"}`, nil)
		Expect(rec.Code, "body %s", rec.Body.String()).To(Equal(http.StatusOK))
		var got secretValueResponse
		Expect(json.NewDecoder(rec.Body).Decode(&got)).To(Succeed())
		Expect(got.Value).To(Equal("explicit"))
		Expect(got.UUID).ToNot(Equal(created.UUID))

		// An empty body is accepted: the value is generated.
		Expect(postJSON(GinkgoT(), s, base+"/tok/rotate", ``, nil).Code).To(Equal(http.StatusOK))

		// Unknown secret and unknown project are 404s.
		Expect(postJSON(GinkgoT(), s, base+"/nope/rotate", `{}`, nil).Code).To(Equal(http.StatusNotFound))
		Expect(postJSON(GinkgoT(), s, "/api/v1/projects/nope/secrets/tok/rotate", `{}`, nil).Code).
			To(Equal(http.StatusNotFound))
	})
})

var _ = Describe("Secret Ticker Errors", func() {
	It("404s unknown UUIDs and 400s missing or malformed client bodies", func() {
		s := newSecretsTestServer(GinkgoT())

		// An unknown UUID is a 404 when the request itself is valid.
		Expect(postJSON(GinkgoT(), s, "/api/v1/ticker/"+uuid.NewString(), `{"client":"c"}`, nil).Code).
			To(Equal(http.StatusNotFound))
		// Body validation precedes UUID resolution: a missing client is a
		// 400 even for an unknown UUID.
		Expect(postJSON(GinkgoT(), s, "/api/v1/ticker/"+uuid.NewString(), `{}`, nil).Code).
			To(Equal(http.StatusBadRequest))

		// A known UUID needs a client.
		base := "/api/v1/projects/home/secrets"
		created := postVersioned(GinkgoT(), s, base, `{"name":"tok","setting":`+randomSetting+`}`)
		Expect(postJSON(GinkgoT(), s, "/api/v1/ticker/"+created.UUID, `{}`, nil).Code).
			To(Equal(http.StatusBadRequest))
		Expect(postJSON(GinkgoT(), s, "/api/v1/ticker/"+created.UUID, `{not json`, nil).Code).
			To(Equal(http.StatusBadRequest))
	})
})

var _ = Describe("Secret Ticker Rate Limit", func() {
	It("allows ten ticks per client per minute and spares other clients", func() {
		// One route table is pinned for the whole test, because each
		// Routes() call rebuilds the handler with a fresh in-memory limiter.
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"
		created := postVersioned(GinkgoT(), s, base, `{"name":"tok","setting":`+randomSetting+`}`)

		h := s.Routes()
		tick := func(client string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/ticker/"+created.UUID,
				strings.NewReader(`{"client":"`+client+`"}`))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}

		for i := 0; i < 10; i++ {
			Expect(tick("watchdog").Code, "tick %d", i+1).To(Equal(http.StatusNoContent))
		}
		Expect(tick("watchdog").Code, "tick 11").To(Equal(http.StatusTooManyRequests))
		// The limit is per client, not global.
		Expect(tick("other").Code).To(Equal(http.StatusNoContent))
	})
})

var _ = Describe("Versioned Secret Delete", func() {
	It("removes the version index with the secret", func() {
		s := newSecretsTestServer(GinkgoT())
		base := "/api/v1/projects/home/secrets"
		created := postVersioned(GinkgoT(), s, base, `{"name":"tok","setting":`+randomSetting+`}`)

		Expect(deleteWith(GinkgoT(), s, base+"/tok", nil).Code).To(Equal(http.StatusNoContent))
		Expect(doGet(GinkgoT(), s, base+"/tok").Code).To(Equal(http.StatusNotFound))
		Expect(postJSON(GinkgoT(), s, "/api/v1/ticker/"+created.UUID, `{"client":"c"}`, nil).Code).
			To(Equal(http.StatusNotFound))
	})
})

// postVersioned posts a create request that carries a setting and returns the
// decoded response, failing the test unless the create succeeded and returned
// a UUID.
func postVersioned(t GinkgoTInterface, s *api.Server, base, body string) secretValueResponse {
	t.Helper()
	rec := postJSON(t, s, base, body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST %s = %d, want %d (body %s)", base, rec.Code, http.StatusCreated, rec.Body.String())
	}
	var got secretValueResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if got.UUID == "" {
		t.Fatalf("create response carried no UUID: %s", rec.Body.String())
	}
	return got
}

// isHex reports whether s is non-empty and all ASCII hex digits.
func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// listSecrets returns the entries in the project's secret listing.
func listSecrets(t GinkgoTInterface, s *api.Server, base string) []secretEntry {
	t.Helper()
	rec := doGet(t, s, base)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d", base, rec.Code, http.StatusOK)
	}
	list, _ := decodeList[secretEntry](t, rec.Body.Bytes())
	return list
}

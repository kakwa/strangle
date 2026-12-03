package api_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kakwa/strangle/api"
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

func TestSecretGetVersioned(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"

	// A legacy secret (no setting) reads back without a UUID.
	if rec := postJSON(t, s, base, `{"name":"plain","value":"plain-value"}`, nil); rec.Code != http.StatusCreated {
		t.Fatalf("POST plain = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	rec := doGet(t, s, base+"/plain")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plain = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var plain secretValueResponse
	if err := json.NewDecoder(rec.Body).Decode(&plain); err != nil {
		t.Fatalf("decode GET plain: %v", err)
	}
	if plain.Name != "plain" || plain.Value != "plain-value" || plain.UUID != "" {
		t.Errorf("GET plain = %+v, want the stored value and no UUID", plain)
	}

	// A versioned secret reads back with the current version UUID, which the
	// create response also carried.
	created := postVersioned(t, s, base, `{"name":"tok","setting":`+randomSetting+`}`)
	if created.UUID == "" {
		t.Fatalf("create versioned did not return a UUID: %s", rec.Body.String())
	}
	rec = doGet(t, s, base+"/tok")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET tok = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var got secretValueResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode GET tok: %v", err)
	}
	if got.Name != "tok" || got.Value != created.Value || got.UUID != created.UUID {
		t.Errorf("GET tok = %+v, want the created value and UUID", got)
	}

	// Companion records are never listed or readable as secrets.
	list := listSecrets(t, s, base)
	if len(list) != 2 {
		t.Errorf("list = %+v, want the two created secrets only", list)
	}
	for _, e := range list {
		if strings.Contains(e.Name, "__") {
			t.Errorf("listing leaked a companion record: %q", e.Name)
		}
	}
	// Companion names are rejected across the API surface, not just on
	// create: their documents (including old values) must stay internal.
	if rec := doGet(t, s, base+"/__setting__tok"); rec.Code != http.StatusBadRequest {
		t.Errorf("GET __setting__tok = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if rec := doGet(t, s, base+"/__old_values__tok"); rec.Code != http.StatusBadRequest {
		t.Errorf("GET __old_values__tok = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if rec := postJSON(t, s, base, `{"name":"__setting__x","value":"v"}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("POST reserved name = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if rec := deleteWith(t, s, base+"/__setting__tok", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("DELETE reserved name = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	// An unknown secret is a 404.
	if rec := doGet(t, s, base+"/nope"); rec.Code != http.StatusNotFound {
		t.Errorf("GET unknown secret = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestSecretCreateGenerated covers every generator through the create endpoint:
// with a setting and no value the first value is generated.
func TestSecretCreateGenerated(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"

	// random: the requested length, from the default alnum charset.
	got := postVersioned(t, s, base, `{"name":"r","setting":{"type":"secret","generator":{"kind":"random","length":16}}}`)
	if len(got.Value) != 16 {
		t.Errorf("random value = %q (len %d), want length 16", got.Value, len(got.Value))
	}

	// uuid: a parseable v4 UUID.
	got = postVersioned(t, s, base, `{"name":"u","setting":{"type":"secret","generator":{"kind":"uuid"}}}`)
	if _, err := uuid.Parse(got.Value); err != nil {
		t.Errorf("uuid generator produced %q, not a UUID: %v", got.Value, err)
	}

	// hex: 2*length hex chars.
	got = postVersioned(t, s, base, `{"name":"h","setting":{"type":"secret","generator":{"kind":"hex","length":8}}}`)
	if len(got.Value) != 16 || !isHex(got.Value) {
		t.Errorf("hex generator produced %q, want 16 hex chars", got.Value)
	}

	// base64: decodes to the requested byte length.
	got = postVersioned(t, s, base, `{"name":"b","setting":{"type":"secret","generator":{"kind":"base64","length":16}}}`)
	if dec, err := base64.StdEncoding.DecodeString(got.Value); err != nil || len(dec) != 16 {
		t.Errorf("base64 generator produced %q, want 16 encoded bytes (err %v)", got.Value, err)
	}

	// passphrase: the requested word count, dash-joined.
	got = postVersioned(t, s, base, `{"name":"p","setting":{"type":"secret","generator":{"kind":"passphrase","words":4}}}`)
	if len(strings.Split(got.Value, "-")) != 4 {
		t.Errorf("passphrase generator produced %q, want 4 dash-joined words", got.Value)
	}

	// login+password: a JSON object with both halves generated.
	got = postVersioned(t, s, base, `{"name":"lp","setting":{"type":"login+password","generator":{"login":{"kind":"random","length":8},"password":{"kind":"random","length":12}}}}`)
	var creds struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal([]byte(got.Value), &creds); err != nil {
		t.Fatalf("login+password value %q is not an object: %v", got.Value, err)
	}
	if len(creds.Login) != 8 || len(creds.Password) != 12 {
		t.Errorf("login+password halves = %q/%q, want lengths 8/12", creds.Login, creds.Password)
	}

	// An unknown generator kind with no value to fall back on is a 400.
	if rec := postJSON(t, s, base, `{"name":"bad","setting":{"type":"secret","generator":{"kind":"nope"}}}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("POST unknown generator = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	// Every generated secret is version-managed: it reads back with a UUID
	// that the ticker accepts.
	for _, name := range []string{"r", "u", "h", "b", "p", "lp"} {
		rec := doGet(t, s, base+"/"+name)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want %d", name, rec.Code, http.StatusOK)
		}
		var got secretValueResponse
		if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
			t.Fatalf("decode GET %s: %v", name, err)
		}
		if got.UUID == "" {
			t.Errorf("secret %s is not version-managed: no UUID", name)
			continue
		}
		if rec := postJSON(t, s, "/api/v1/ticker/"+got.UUID, `{"client":"c"}`, nil); rec.Code != http.StatusNoContent {
			t.Errorf("tick %s = %d, want %d (body %s)", name, rec.Code, http.StatusNoContent, rec.Body.String())
		}
	}
}

// TestSecretVersionedRotation walks the rotation lifecycle through the API:
// PUT rotates a versioned secret to an explicit value, POST /rotate generates
// one, and the ticker reports previous and retired versions.
func TestSecretVersionedRotation(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"
	tick := "/api/v1/ticker/"

	created := postVersioned(t, s, base, `{"name":"tok","setting":`+randomSetting+`}`)
	uuid0 := created.UUID

	// PUT on a versioned secret is a manual rotation: the value is replaced,
	// a new UUID is issued, the old one becomes previous.
	rec := putJSON(t, s, base+"/tok", `{"name":"tok","value":"manual-v2"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tok = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var v2 secretValueResponse
	if err := json.NewDecoder(rec.Body).Decode(&v2); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	if v2.Value != "manual-v2" || v2.UUID == "" || v2.UUID == uuid0 {
		t.Fatalf("PUT rotation = %+v, want the new value and a new UUID", v2)
	}
	uuid1 := v2.UUID

	// The old version ticks as previous, naming the current one.
	rec = postJSON(t, s, tick+uuid0, `{"client":"w1"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("tick previous = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var prev tickPreviousResponse
	if err := json.NewDecoder(rec.Body).Decode(&prev); err != nil {
		t.Fatalf("decode tick previous: %v", err)
	}
	if prev.Status != "previous" || prev.Current != uuid1 {
		t.Errorf("tick previous = %+v, want status previous with current %s", prev, uuid1)
	}

	// The current version ticks silently.
	if rec := postJSON(t, s, tick+uuid1, `{"client":"w1"}`, nil); rec.Code != http.StatusNoContent {
		t.Errorf("tick current = %d, want %d (body %s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}

	// POST /rotate with no body generates a value from the setting. With two
	// coexisting values, uuid0 leaves the valid set.
	rec = postJSON(t, s, base+"/tok/rotate", `{}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST rotate = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var v3 secretValueResponse
	if err := json.NewDecoder(rec.Body).Decode(&v3); err != nil {
		t.Fatalf("decode rotate: %v", err)
	}
	if v3.UUID == "" || v3.UUID == uuid1 || v3.UUID == uuid0 {
		t.Fatalf("rotate = %+v, want a third UUID", v3)
	}
	if len(v3.Value) != 16 {
		t.Errorf("rotated value = %q, want the generated length 16", v3.Value)
	}
	uuid2 := v3.UUID

	// uuid0 is now retired: the ticker answers 410 with the current UUID.
	rec = postJSON(t, s, tick+uuid0, `{"client":"w1"}`, nil)
	if rec.Code != http.StatusGone {
		t.Fatalf("tick retired = %d, want %d (body %s)", rec.Code, http.StatusGone, rec.Body.String())
	}
	var gone tickRetiredResponse
	if err := json.NewDecoder(rec.Body).Decode(&gone); err != nil {
		t.Fatalf("decode tick retired: %v", err)
	}
	if gone.Current != uuid2 {
		t.Errorf("tick retired current = %q, want %q", gone.Current, uuid2)
	}

	// uuid1 is still valid (second of two coexisting): previous, not gone.
	if rec := postJSON(t, s, tick+uuid1, `{"client":"w1"}`, nil); rec.Code != http.StatusOK {
		t.Errorf("tick second-previous = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}

	// GET reflects the latest rotation.
	var read secretValueResponse
	if err := json.NewDecoder(doGet(t, s, base+"/tok").Body).Decode(&read); err != nil {
		t.Fatalf("decode GET after rotate: %v", err)
	}
	if read.Value != v3.Value || read.UUID != uuid2 {
		t.Errorf("GET after rotate = %+v, want the rotated value and UUID", read)
	}
}

// TestSecretRotateEndpoint pins the admin rotate endpoint's error surface: it
// needs a rotation setting, accepts an explicit value, and 404s on unknown
// secrets.
func TestSecretRotateEndpoint(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"

	// Without a setting the endpoint refuses to generate.
	if rec := postJSON(t, s, base, `{"name":"plain","value":"v"}`, nil); rec.Code != http.StatusCreated {
		t.Fatalf("POST plain = %d, want %d", rec.Code, http.StatusCreated)
	}
	if rec := postJSON(t, s, base+"/plain/rotate", `{}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("rotate without setting = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	// With a setting, an explicit value wins over generation.
	created := postVersioned(t, s, base, `{"name":"tok","setting":`+randomSetting+`}`)
	_ = created
	rec := postJSON(t, s, base+"/tok/rotate", `{"value":"explicit"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate explicit = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var got secretValueResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode rotate explicit: %v", err)
	}
	if got.Value != "explicit" || got.UUID == created.UUID {
		t.Errorf("rotate explicit = %+v, want the explicit value under a new UUID", got)
	}

	// An empty body is accepted: the value is generated.
	if rec := postJSON(t, s, base+"/tok/rotate", ``, nil); rec.Code != http.StatusOK {
		t.Errorf("rotate with empty body = %d, want %d (body %s)", rec.Code, http.StatusOK, rec.Body.String())
	}

	// Unknown secret and unknown project are 404s.
	if rec := postJSON(t, s, base+"/nope/rotate", `{}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("rotate unknown secret = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := postJSON(t, s, "/api/v1/projects/nope/secrets/tok/rotate", `{}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("rotate unknown project = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestSecretTickerErrors pins the ticker's error surface: unknown UUIDs are
// 404, a missing client is 400, and a malformed body is 400.
func TestSecretTickerErrors(t *testing.T) {
	s := newSecretsTestServer(t)

	// An unknown UUID is a 404 when the request itself is valid.
	if rec := postJSON(t, s, "/api/v1/ticker/"+uuid.NewString(), `{"client":"c"}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("tick unknown uuid = %d, want %d (body %s)", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	// Body validation precedes UUID resolution: a missing client is a 400
	// even for an unknown UUID.
	if rec := postJSON(t, s, "/api/v1/ticker/"+uuid.NewString(), `{}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("tick unknown uuid without client = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	// A known UUID needs a client.
	base := "/api/v1/projects/home/secrets"
	created := postVersioned(t, s, base, `{"name":"tok","setting":`+randomSetting+`}`)
	if rec := postJSON(t, s, "/api/v1/ticker/"+created.UUID, `{}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("tick without client = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if rec := postJSON(t, s, "/api/v1/ticker/"+created.UUID, `{not json`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("tick with malformed body = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

// TestSecretTickerRateLimit pins the per-client rate limit: ten ticks per
// minute are accepted, the eleventh is rejected, and other clients are
// unaffected. One route table is pinned for the whole test, because each
// Routes() call rebuilds the handler with a fresh in-memory limiter.
func TestSecretTickerRateLimit(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"
	created := postVersioned(t, s, base, `{"name":"tok","setting":`+randomSetting+`}`)

	h := s.Routes()
	tick := func(client string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ticker/"+created.UUID,
			strings.NewReader(`{"client":"`+client+`"}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for i := 0; i < 10; i++ {
		if rec := tick("watchdog"); rec.Code != http.StatusNoContent {
			t.Fatalf("tick %d = %d, want %d (body %s)", i+1, rec.Code, http.StatusNoContent, rec.Body.String())
		}
	}
	if rec := tick("watchdog"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("tick 11 = %d, want %d (body %s)", rec.Code, http.StatusTooManyRequests, rec.Body.String())
	}
	// The limit is per client, not global.
	if rec := tick("other"); rec.Code != http.StatusNoContent {
		t.Errorf("tick from another client = %d, want %d (body %s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
}

// TestSecretDeleteVersioned checks that deleting a versioned secret removes
// its version index: the ticker 404s and the secret is gone.
func TestSecretDeleteVersioned(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"
	created := postVersioned(t, s, base, `{"name":"tok","setting":`+randomSetting+`}`)

	if rec := deleteWith(t, s, base+"/tok", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if rec := doGet(t, s, base+"/tok"); rec.Code != http.StatusNotFound {
		t.Errorf("GET after delete = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := postJSON(t, s, "/api/v1/ticker/"+created.UUID, `{"client":"c"}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("tick after delete = %d, want %d (body %s)", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

// postVersioned posts a create request that carries a setting and returns the
// decoded response, failing the test unless the create succeeded and returned
// a UUID.
func postVersioned(t *testing.T, s *api.Server, base, body string) secretValueResponse {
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
func listSecrets(t *testing.T, s *api.Server, base string) []secretEntry {
	t.Helper()
	rec := doGet(t, s, base)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d", base, rec.Code, http.StatusOK)
	}
	list, _ := decodeList[secretEntry](t, rec.Body.Bytes())
	return list
}

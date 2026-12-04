package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kakwa/strangle/api"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/tests/testutil"
	"go.uber.org/zap"
)

// newSecretsTestServer builds a server over the standard two-project
// configuration with the projects synced into the store, so the
// project-scoped secret endpoints resolve their project IDs.
func newSecretsTestServer(t *testing.T) *api.Server {
	t.Helper()
	st := testutil.OpenDB(t, "secrets")
	if err := st.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, st, zap.NewNop())
	return api.New("test", apr, st, nil, nil, nil, nil, nil, "", zap.NewNop())
}

func TestSecretsCRUD(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"

	// Empty at first; the listing never carries values.
	rec := doGet(t, s, base)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d (body %s)", base, rec.Code, http.StatusOK, rec.Body.String())
	}
	list, _ := decodeList[secretEntry](t, rec.Body.Bytes())
	if len(list) != 0 {
		t.Errorf("initial list = %v, want empty", list)
	}

	// Create returns the value exactly once.
	rec = postJSON(t, s, base, `{"name":"db_creds","value":"hunter2"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST %s = %d, want %d (body %s)", base, rec.Code, http.StatusCreated, rec.Body.String())
	}
	var created secretValue
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Name != "db_creds" || created.Value != "hunter2" {
		t.Errorf("created = %+v, want name db_creds with the value shown once", created)
	}

	// A duplicate name conflicts within the same project; the same name in
	// another project is a different scope.
	rec = postJSON(t, s, base, `{"name":"db_creds","value":"other"}`, nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate POST = %d, want %d", rec.Code, http.StatusConflict)
	}
	edge := "/api/v1/projects/edge/secrets"
	if rec := postJSON(t, s, edge, `{"name":"db_creds","value":"edge-value"}`, nil); rec.Code != http.StatusCreated {
		t.Errorf("POST edge secret = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}

	// The listing shows name and updated_at only, never the value.
	rec = doGet(t, s, base)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET after create = %d", rec.Code)
	}
	list, _ = decodeList[secretEntry](t, rec.Body.Bytes())
	if len(list) != 1 || list[0].Name != "db_creds" || list[0].UpdatedAt.IsZero() {
		t.Fatalf("list = %+v, want one entry named db_creds with a timestamp", list)
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Error("listing leaked the secret value")
	}

	// Rotation replaces the value and shows the new one once.
	rec = putJSON(t, s, base+"/db_creds", `{"name":"ignored","value":"s3cr3t-v2"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT %s/db_creds = %d, want %d (body %s)", base, rec.Code, http.StatusOK, rec.Body.String())
	}
	var rotated secretValue
	if err := json.NewDecoder(rec.Body).Decode(&rotated); err != nil {
		t.Fatalf("decode rotation: %v", err)
	}
	if rotated.Name != "db_creds" || rotated.Value != "s3cr3t-v2" {
		t.Errorf("rotated = %+v, want the new value shown once", rotated)
	}

	// Export returns every stored value for the project.
	rec = doGet(t, s, base+"/export")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s/export = %d, want %d (body %s)", base, rec.Code, http.StatusOK, rec.Body.String())
	}
	var export secretExport
	if err := json.NewDecoder(rec.Body).Decode(&export); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if export.Project != "home" || export.Secrets["db_creds"] != "s3cr3t-v2" {
		t.Errorf("export = %+v, want the rotated value for home", export)
	}
	rec = doGet(t, s, edge+"/export")
	var edgeExport secretExport
	if err := json.NewDecoder(rec.Body).Decode(&edgeExport); err != nil {
		t.Fatalf("decode edge export: %v", err)
	}
	if edgeExport.Secrets["db_creds"] != "edge-value" {
		t.Errorf("edge export = %+v, want the edge value", edgeExport)
	}

	// Delete removes the secret; a second delete is a 404.
	if rec := deleteWith(t, s, base+"/db_creds", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if rec := deleteWith(t, s, base+"/db_creds", nil); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE again = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := deleteWith(t, s, edge+"/db_creds", nil); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE edge secret = %d, want %d", rec.Code, http.StatusNoContent)
	}
	rec = doGet(t, s, base)
	list, _ = decodeList[secretEntry](t, rec.Body.Bytes())
	if len(list) != 0 {
		t.Errorf("list after remove = %+v, want empty", list)
	}
}

func TestSecretsInputValidation(t *testing.T) {
	s := newSecretsTestServer(t)
	base := "/api/v1/projects/home/secrets"

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, base, `{not json`},
		{http.MethodPost, base, `{"value":"v"}`},
		{http.MethodPost, base, `{"name":"n"}`},
		{http.MethodPost, base, `{"name":"bad name","value":"v"}`},
		{http.MethodPost, base, `{"name":"-lead","value":"v"}`},
		{http.MethodPut, base + "/x", `{not json`},
		{http.MethodPut, base + "/x", `{"value":""}`},
	}
	for _, c := range cases {
		rec := request(t, s, c.method, c.path, c.body, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s = %d, want %d (body %s)", c.method, c.path, rec.Code, http.StatusBadRequest, rec.Body.String())
		}
	}

	// Unknown project and unknown secret name are 404s.
	if rec := doGet(t, s, "/api/v1/projects/nope/secrets"); rec.Code != http.StatusNotFound {
		t.Errorf("GET unknown project = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := postJSON(t, s, "/api/v1/projects/nope/secrets", `{"name":"n","value":"v"}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("POST unknown project = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := putJSON(t, s, base+"/nope", `{"value":"v"}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("PUT unknown secret = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := deleteWith(t, s, base+"/nope", nil); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE unknown secret = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := doGet(t, s, "/api/v1/projects/nope/secrets/export"); rec.Code != http.StatusNotFound {
		t.Errorf("GET export unknown project = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestSecretsRequireUser(t *testing.T) {
	d := testutil.OpenDB(t, "secrets-auth")
	if err := d.SyncProjects(context.Background(), testProjects); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}
	seedUser(t, d.Users(), "alice", "s3cret")
	apr := ansible_playbook_wrapper.NewAnsible(testProjects, stubExecutor{}, d, zap.NewNop())
	s := api.New("test", apr, d, nil, nil, nil, d.Users(), d.Tokens(), "", zap.NewNop())
	t.Cleanup(func() { _ = d.Close() })

	base := "/api/v1/projects/home/secrets"

	// With users configured, anonymous requests are rejected before the
	// handler runs.
	if rec := doGet(t, s, base); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET secrets anonymous = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	c := loginCookie(t, s, "alice", "s3cret")
	h := map[string]string{"Cookie": c.String()}
	if rec := postJSON(t, s, base, `{"name":"n","value":"v"}`, h); rec.Code != http.StatusCreated {
		t.Fatalf("POST secrets with session = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if rec := getWith(t, s, base, h); rec.Code != http.StatusOK {
		t.Errorf("GET secrets with session = %d, want %d", rec.Code, http.StatusOK)
	}
}

// secretEntry is the list/detail form of a secret: name and updated_at only.
type secretEntry struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
}

// secretValue is the create/rotation response, the only non-export response
// that carries the value.
type secretValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// secretExport is the export endpoint payload.
type secretExport struct {
	Project string            `json:"project"`
	Secrets map[string]string `json:"secrets"`
}

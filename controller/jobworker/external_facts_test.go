package jobworker

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	store "github.com/kakwa/strangle/model"
)

// fakeFactsProvider is an ExternalFactsProvider with a fixed host list, so
// injectExternalFacts can be exercised without a database.
type fakeFactsProvider struct {
	hosts []store.HostRecord
	err   error
}

func (f fakeFactsProvider) ListHosts(ctx context.Context) ([]store.HostRecord, error) {
	return f.hosts, f.err
}

// TestInjectExternalFactsNoStore checks that a run requesting external facts
// on a worker with no store fails with a clear error rather than silently
// running without the variable.
func TestInjectExternalFactsNoStore(t *testing.T) {
	s := &Server{scratch: t.TempDir()}
	_, cleanup, err := s.injectExternalFacts(RunArgs{Project: "home", ExternalFacts: true}, []string{})
	defer cleanup()
	if err == nil {
		t.Fatal("expected an error when the worker has no facts store")
	}
}

// TestInjectExternalFactsEmptyProject checks that a project with no stored
// facts adds nothing: the args come back unchanged and no file is created.
func TestInjectExternalFactsEmptyProject(t *testing.T) {
	s := &Server{
		scratch: t.TempDir(),
		facts: fakeFactsProvider{hosts: []store.HostRecord{
			{Project: "home", Name: "web1"},                            // no facts at all
			{Project: "home", Name: "db1", Facts: json.RawMessage("null")}, // explicit null
		}},
	}
	base := []string{"-i", "inventory", "site.yml"}
	got, cleanup, err := s.injectExternalFacts(RunArgs{Project: "home", ExternalFacts: true}, base)
	defer cleanup()
	if err != nil {
		t.Fatalf("injectExternalFacts: %v", err)
	}
	if len(got) != len(base) || got[len(got)-1] != "site.yml" {
		t.Fatalf("args = %v, want the input args unchanged", got)
	}
	if n := len(dirEntries(t, s.scratch)); n != 0 {
		t.Fatalf("scratch has %d files, want none", n)
	}
}

// TestInjectExternalFactsCollects checks the happy path: facts from every host
// of the run's project are collected under the external_fact variable, other
// projects and null-fact hosts are skipped, and cleanup removes the file.
func TestInjectExternalFactsCollects(t *testing.T) {
	scratch := t.TempDir()
	s := &Server{
		scratch: scratch,
		facts: fakeFactsProvider{hosts: []store.HostRecord{
			{Project: "home", Name: "web1", Facts: json.RawMessage(`{"monitoring_url":"http://web1:9100"}`)},
			{Project: "home", Name: "db1", Facts: json.RawMessage(`{"db":"postgres"}`)},
			{Project: "edge", Name: "edge1", Facts: json.RawMessage(`{"should_be":"skipped"}`)}, // other project
			{Project: "home", Name: "null1", Facts: json.RawMessage("null")},                  // null facts
		}},
	}
	base := []string{"-i", "inventory", "site.yml"}
	got, cleanup, err := s.injectExternalFacts(RunArgs{Project: "home", ExternalFacts: true}, base)
	if err != nil {
		t.Fatalf("injectExternalFacts: %v", err)
	}

	// The args are the base plus a trailing --extra-vars @<file>.
	wantPrefix := len(base)
	if len(got) != wantPrefix+2 {
		t.Fatalf("args = %v, want %d entries (base + extra-vars pair)", got, wantPrefix+2)
	}
	if got[wantPrefix] != "--extra-vars" {
		t.Errorf("args[%d] = %q, want --extra-vars", wantPrefix, got[wantPrefix])
	}
	filePath := strings.TrimPrefix(got[wantPrefix+1], "@")
	if !strings.HasPrefix(filePath, scratch) {
		t.Errorf("extra-vars file %q is not in the scratch dir", filePath)
	}

	// The file is private (0600).
	fi, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat facts file: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("facts file mode = %o, want 0600", perm)
	}

	// The payload is keyed by host name under the external_fact variable.
	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read facts file: %v", err)
	}
	var decoded struct {
		ExternalFact map[string]map[string]string `json:"external_fact"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("facts file is not valid JSON: %v", err)
	}
	facts := decoded.ExternalFact
	if len(facts) != 2 {
		t.Fatalf("external_fact has %d hosts, want 2 (web1 and db1): %v", len(facts), facts)
	}
	if got := facts["web1"]["monitoring_url"]; got != "http://web1:9100" {
		t.Errorf("web1.monitoring_url = %q, want the stored value", got)
	}
	if got := facts["db1"]["db"]; got != "postgres" {
		t.Errorf("db1.db = %q, want the stored value", got)
	}
	if _, ok := facts["edge1"]; ok {
		t.Error("edge1 (other project) leaked into the external facts")
	}
	if _, ok := facts["null1"]; ok {
		t.Error("null1 (null facts) leaked into the external facts")
	}

	// Cleanup removes the file.
	cleanup()
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Errorf("facts file still exists after cleanup")
	}
}

// TestInjectExternalFactsProviderError checks that a provider failure surfaces
// as an injection error.
func TestInjectExternalFactsProviderError(t *testing.T) {
	s := &Server{
		scratch: t.TempDir(),
		facts:   fakeFactsProvider{err: os.ErrNotExist},
	}
	_, cleanup, err := s.injectExternalFacts(RunArgs{Project: "home", ExternalFacts: true}, []string{})
	defer cleanup()
	if err == nil {
		t.Fatal("expected an error when the provider fails")
	}
}

// dirEntries returns the file names in dir (for asserting on the scratch dir).
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read scratch dir: %v", err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

package jobworker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kakwa/strangle/common/anonymizer"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap"
)

// fakeProvider serves a fixed set of secrets; it stands in for the store so
// the resolution and redaction logic can be tested without a database. A name
// in errs always fails with that error; a name in neither map is not found.
type fakeProvider struct {
	secrets map[string]string
	errs    map[string]error
}

func (f *fakeProvider) Secret(_ context.Context, _, name string) (string, error) {
	if err := f.errs[name]; err != nil {
		return "", err
	}
	if v, ok := f.secrets[name]; ok {
		return v, nil
	}
	return "", store.ErrNotFound
}

func TestParseSecretValue(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want any
	}{
		{name: "plain string", raw: "hunter2", want: "hunter2"},
		{name: "json scalar number", raw: "42", want: "42"},
		{name: "json scalar string", raw: `"quoted"`, want: `"quoted"`},
		{name: "json scalar bool", raw: "true", want: "true"},
		{name: "json object", raw: `{"user":"a","pass":"b"}`, want: map[string]any{"user": "a", "pass": "b"}},
		{name: "json array", raw: `["a","b"]`, want: []any{"a", "b"}},
		{name: "nested json", raw: `{"a":{"b":"c"}}`, want: map[string]any{"a": map[string]any{"b": "c"}}},
		{name: "invalid json", raw: "{not json", want: "{not json"},
		{name: "empty string", raw: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseSecretValue(tt.raw)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseSecretValue(%q) = %#v, want %#v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestScrubValues(t *testing.T) {
	tests := []struct {
		name string
		raws []string
		want []string
	}{
		{
			name: "plain values whole",
			raws: []string{"alpha", "beta"},
			want: []string{"alpha", "beta"},
		},
		{
			name: "structured value adds string leaves",
			raws: []string{`{"user":"bob","pass":"s3cr3t"}`},
			// The raw value and every string leaf are redacted.
			want: []string{`{"user":"bob","pass":"s3cr3t"}`, "bob", "s3cr3t"},
		},
		{
			name: "dedupes repeated values",
			raws: []string{"same", "same", `{"x":"same"}`},
			want: []string{"same", `{"x":"same"}`},
		},
		{
			name: "empty value contributes nothing",
			raws: []string{""},
			want: []string{},
		},
		{
			name: "scalar json adds no extra leaves",
			raws: []string{"42"},
			want: []string{"42"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scrubValues(tt.raws)
			if !containsAll(got, tt.want) || len(got) != len(tt.want) {
				t.Errorf("scrubValues(%v) = %v, want %v", tt.raws, got, tt.want)
			}
		})
	}
}

// containsAll reports that every element of want appears in got (order-insensitive
// subset check used with the length equality above).
func containsAll(got, want []string) bool {
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestRedact(t *testing.T) {
	if got := redact(anonymizer.New("hunter2"), "the password is hunter2 here"); got != "the password is ****** here" {
		t.Errorf("redact = %q", got)
	}
	if got := redact(nil, "clean"); got != "clean" {
		t.Errorf("redact with no anonymizer = %q, want unchanged", got)
	}
	if got := redact(anonymizer.New("a"), "a b a"); got != "****** b ******" {
		t.Errorf("redact repeated = %q", got)
	}
}

func TestRedactResult(t *testing.T) {
	result := resultFixture()
	redactResult(result, anonymizer.New("s3cr3t", "bob"))

	if want := "tail with ******"; result.DisplayTail != want {
		t.Errorf("DisplayTail = %q, want %q", result.DisplayTail, want)
	}
	if want := "error mentions ******"; result.Errors[0].Message != want {
		t.Errorf("Errors[0].Message = %q, want %q", result.Errors[0].Message, want)
	}
	if want := "before: ******\nafter: ******"; result.Tasks[0].Diff != want {
		t.Errorf("Tasks[0].Diff = %q, want %q", result.Tasks[0].Diff, want)
	}
	if want := "task failed on ******"; result.Tasks[0].Error != want {
		t.Errorf("Tasks[0].Error = %q, want %q", result.Tasks[0].Error, want)
	}
	if got := string(result.Facts["host"]); got != `{"user":"******"}` {
		t.Errorf("Facts[host] = %s, want %s", got, `{"user":"******"}`)
	}
}

func TestRedactResultNoopWithoutSecrets(t *testing.T) {
	before := resultFixture()
	after := *before
	redactResult(&after, nil)
	if !reflect.DeepEqual(*before, after) {
		t.Errorf("redactResult with an empty anonymizer changed the result")
	}
}

// resultFixture builds a Result with a secret in every scrubbed field.
func resultFixture() *ansible_playbook_wrapper.Result {
	return &ansible_playbook_wrapper.Result{
		DisplayTail: "tail with s3cr3t",
		Errors:      []store.PlaybookLog{{Event: "error", Message: "error mentions s3cr3t"}},
		Tasks: []ansible_playbook_wrapper.TaskResult{
			{Task: "t", Host: "h", Status: "changed", Diff: "before: s3cr3t\nafter: bob", Error: "task failed on s3cr3t"},
		},
		Facts: map[string]json.RawMessage{"host": json.RawMessage(`{"user":"bob"}`)},
	}
}

func TestInjectSecrets(t *testing.T) {
	provider := &fakeProvider{secrets: map[string]string{
		"plain": "hunter2",
		"json":  `{"user":"bob","pass":"s3cr3t"}`,
		// Rotated before: its old values must be masked as well.
		store.OldValuesName("plain"): `["old1","old2"]`,
	}}
	s := NewServer(nil, nil, provider, t.TempDir(), zap.NewNop())

	args, anon, cleanup, err := s.injectSecrets(RunArgs{
		Project: "home",
		Args:    []string{"-m", "debug"},
		Secrets: []string{"plain", "json"},
	})
	if err != nil {
		t.Fatalf("injectSecrets: %v", err)
	}
	defer cleanup()

	// The original args are preserved and --extra-vars @file is appended last.
	if len(args) != 4 {
		t.Fatalf("args = %v, want 4 entries", args)
	}
	if args[0] != "-m" || args[1] != "debug" || args[2] != "--extra-vars" {
		t.Errorf("args = %v, want -m debug --extra-vars @...", args)
	}
	filePath := strings.TrimPrefix(args[3], "@")
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read secrets file: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("secrets file is not JSON: %v", err)
	}
	secretDict, ok := decoded["strangle_secrets"].(map[string]any)
	if !ok {
		t.Fatalf("secrets file missing strangle_secrets dict: %s", data)
	}
	if secretDict["plain"] != "hunter2" {
		t.Errorf("strangle_secrets.plain = %v, want hunter2", secretDict["plain"])
	}
	if _, ok := secretDict["json"].(map[string]any); !ok {
		t.Errorf("strangle_secrets.json should be a structured dict, got %T", secretDict["json"])
	}

	// The anonymizer covers each raw value, every string leaf of structured
	// values, and the old values of rotated secrets.
	want := map[string]bool{
		"hunter2": true, `{"user":"bob","pass":"s3cr3t"}`: true, "bob": true, "s3cr3t": true,
		`["old1","old2"]`: true, "old1": true, "old2": true,
	}
	for _, v := range anon.Values() {
		delete(want, v)
	}
	if len(want) != 0 {
		t.Errorf("anonymizer values = %v, missing %v", anon.Values(), want)
	}

	// Cleanup removes the private file.
	cleanup()
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Errorf("secrets file still present after cleanup")
	}
}

func TestInjectSecretsNoSecrets(t *testing.T) {
	s := NewServer(nil, nil, nil, t.TempDir(), zap.NewNop())
	args, anon, _, err := s.injectSecrets(RunArgs{Args: []string{"-m", "debug"}})
	if err != nil {
		t.Fatalf("injectSecrets: %v", err)
	}
	if !reflect.DeepEqual(args, []string{"-m", "debug"}) {
		t.Errorf("args = %v, want unchanged", args)
	}
	if anon.HasSecrets() {
		t.Errorf("anonymizer = %v, want no secrets", anon.Values())
	}
}

func TestInjectSecretsMasksOldValues(t *testing.T) {
	// Spec example: db_password was rotated from oldpwd to new_password. The
	// old value is no longer the current secret, but the run output (a diff of
	// the changed file) must mask both sides.
	provider := &fakeProvider{secrets: map[string]string{
		"db_password":                      "new_password",
		store.OldValuesName("db_password"): `["oldpwd"]`,
	}}
	s := NewServer(nil, nil, provider, t.TempDir(), zap.NewNop())

	_, anon, cleanup, err := s.injectSecrets(RunArgs{
		Project: "home",
		Args:    []string{"-m", "debug"},
		Secrets: []string{"db_password"},
	})
	if err != nil {
		t.Fatalf("injectSecrets: %v", err)
	}
	defer cleanup()

	diff := `-db_password: "oldpwd"
+db_password: "new_password"`
	want := `-db_password: "******"
+db_password: "******"`
	if got := anon.Anonymize(diff); got != want {
		t.Errorf("Anonymize(diff) = %q, want %q", got, want)
	}
}

func TestInjectSecretsMissing(t *testing.T) {
	provider := &fakeProvider{secrets: map[string]string{"present": "x"}}
	s := NewServer(nil, nil, provider, t.TempDir(), zap.NewNop())
	_, _, cleanup, err := s.injectSecrets(RunArgs{Project: "home", Secrets: []string{"present", "absent"}})
	defer cleanup()
	if err == nil {
		t.Fatal("injectSecrets: want error for a missing secret")
	}
	if !strings.Contains(err.Error(), "absent") {
		t.Errorf("error = %v, want it to name the missing secret", err)
	}
}

func TestInjectSecretsNoProvider(t *testing.T) {
	s := NewServer(nil, nil, nil, t.TempDir(), zap.NewNop())
	_, _, _, err := s.injectSecrets(RunArgs{Project: "home", Secrets: []string{"a"}})
	if err == nil {
		t.Fatal("injectSecrets: want an error when the worker has no store")
	}
}

func TestResolveSecrets(t *testing.T) {
	provider := &fakeProvider{secrets: map[string]string{"a": "1", "b": "2"}}

	values, missing, err := resolveSecrets(context.Background(), provider, "proj", []string{"a", "b", "c", "a"})
	if err != nil {
		t.Fatalf("resolveSecrets: %v", err)
	}
	if len(missing) != 1 || missing[0] != "c" {
		t.Errorf("missing = %v, want [c]", missing)
	}
	if values["a"] != "1" || values["b"] != "2" {
		t.Errorf("values = %v, want a=1 b=2", values)
	}
	if len(values) != 2 {
		t.Errorf("len(values) = %d, want 2 (duplicate a counted once)", len(values))
	}

	// No declared secrets: nothing resolved, nothing missing.
	values, missing, err = resolveSecrets(context.Background(), provider, "proj", nil)
	if err != nil {
		t.Fatalf("resolveSecrets (no names): %v", err)
	}
	if len(values) != 0 || len(missing) != 0 {
		t.Errorf("empty names -> values=%v missing=%v, want none", values, missing)
	}
}

func TestResolveSecretsError(t *testing.T) {
	// A non-not-found failure (a vault read error, a missing vault client)
	// fails the resolution immediately with the wrapped error.
	boom := errors.New("vault unavailable")
	provider := &fakeProvider{errs: map[string]error{"bad": boom}}
	values, missing, err := resolveSecrets(context.Background(), provider, "proj", []string{"bad"})
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("resolveSecrets = %v, want the wrapped error", err)
	}
	if values != nil || len(missing) != 0 {
		t.Errorf("failed resolution returned values=%v missing=%v, want none", values, missing)
	}
}

func TestOldValuesSkipsNotFoundAndVault(t *testing.T) {
	provider := &fakeProvider{
		secrets: map[string]string{
			"plain": "hunter2",
			// Rotated before: its old values must be returned.
			store.OldValuesName("plain"): `["old1"]`,
		},
		errs: map[string]error{
			// A vault-type secret never has an old-values companion, and the
			// lookup must not fail the run for it.
			store.OldValuesName("vaulted"): store.ErrNotFound,
		},
	}
	s := NewServer(nil, nil, provider, t.TempDir(), zap.NewNop())

	old := s.oldValues(context.Background(), "home", map[string]string{"plain": "hunter2", "vaulted": "v"})
	if len(old) != 1 || old[0] != `["old1"]` {
		t.Errorf("oldValues = %v, want [\"[\\\"old1\\\"]\"]", old)
	}
}

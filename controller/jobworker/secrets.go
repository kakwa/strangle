package jobworker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/model"
)

// secretVariable is the name under which a run's declared secrets are injected
// into the playbook, as a single dict keyed by secret name. A playbook reads
// one as {{ strangle_secrets.<name> }}.
const secretVariable = "strangle_secrets"

// SecretProvider resolves one secret of a project to its value. Only the
// secret names cross the master/worker wire; the worker looks the values up at
// run time, so secret material never travels between processes. The project
// comes from the dispatch, so one provider serves every project a worker runs
// (a pinned worker always resolves its own project). A false result means the
// secret is not stored for the project.
type SecretProvider interface {
	Secret(ctx context.Context, project, name string) (string, bool)
}

// NewStoredSecretProvider returns a SecretProvider that reads the project's
// secrets from the store on every call, so secrets added or rotated through
// the API take effect on the next run without a restart. The project row is
// resolved lazily per call, like the stored SSH-key provider: the master's
// startup sync can finish after an early-starting worker has opened its store.
func NewStoredSecretProvider(st store.Store) SecretProvider {
	return &storedSecretProvider{store: st}
}

type storedSecretProvider struct {
	store store.Store
}

func (p *storedSecretProvider) Secret(ctx context.Context, project, name string) (string, bool) {
	id, err := p.store.ProjectID(ctx, project)
	if err != nil {
		return "", false
	}
	secret, err := p.store.Secret(ctx, id, name)
	if err != nil {
		return "", false
	}
	return secret.Value, true
}

// injectSecrets resolves the run's declared secrets, writes them to a private
// file and returns the extra-vars argument that points Ansible at it, the
// strings to redact from the run's output and a cleanup that removes the file.
// A declared secret that is not stored for the project is an error: the run
// must not proceed with a hole in the variables the playbook expects.
func (s *Server) injectSecrets(req RunArgs) (args []string, scrub []string, cleanup func(), err error) {
	cleanup = func() {}
	if len(req.Secrets) == 0 {
		return req.Args, nil, cleanup, nil
	}
	if s.secrets == nil {
		return nil, nil, cleanup, fmt.Errorf("secrets are declared but the worker has no store to resolve them")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	values, missing := resolveSecrets(ctx, s.secrets, req.Project, req.Secrets)
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, nil, cleanup, fmt.Errorf("secret(s) not found for project %q: %s", req.Project, strings.Join(missing, ", "))
	}

	// Build the strangle_secrets dict and write it to a private file (0600).
	// The file holds plaintext secret material for the duration of the run
	// only; cleanup removes it when the run ends.
	secrets := make(map[string]any, len(values))
	raws := make([]string, 0, len(values))
	for name, raw := range values {
		secrets[name] = parseSecretValue(raw)
		raws = append(raws, raw)
	}
	payload, err := json.Marshal(map[string]any{secretVariable: secrets})
	if err != nil {
		return nil, nil, cleanup, fmt.Errorf("encode secrets: %w", err)
	}
	f, err := os.CreateTemp(s.scratch, secretVariable+"-*.json")
	if err != nil {
		return nil, nil, cleanup, fmt.Errorf("create secrets file: %w", err)
	}
	if _, werr := f.Write(payload); werr != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, nil, cleanup, fmt.Errorf("write secrets file: %w", werr)
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(f.Name())
		return nil, nil, cleanup, fmt.Errorf("close secrets file: %w", cerr)
	}
	cleanup = func() { _ = os.Remove(f.Name()) }

	injected := append(append([]string{}, req.Args...), "--extra-vars", "@"+f.Name())
	return injected, scrubValues(raws), cleanup, nil
}

// resolveSecrets looks up every declared secret by name. It returns the
// resolved values keyed by name and the names that are not stored; a missing
// name is a run failure, not a silent omission.
func resolveSecrets(ctx context.Context, p SecretProvider, project string, names []string) (map[string]string, []string) {
	values := make(map[string]string, len(names))
	var missing []string
	seen := map[string]struct{}{}
	for _, name := range names {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		value, ok := p.Secret(ctx, project, name)
		if !ok {
			missing = append(missing, name)
			continue
		}
		values[name] = value
	}
	return values, missing
}

// parseSecretValue turns a stored secret value into the variable the playbook
// sees. A value that parses as a JSON object or array becomes a structured
// variable; any other value (a scalar, or a parse failure) is exposed as the
// raw string the playbook can decode with from_json.
func parseSecretValue(raw string) any {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return raw
	}
	switch v.(type) {
	case map[string]any, []any:
		return v
	default:
		return raw
	}
}

// scrubValues derives the set of strings to redact from a run's output. Each
// secret's raw value is redacted whole, and — because Ansible may re-serialize
// a structured secret with different spacing or key order — every string leaf
// inside a structured value is redacted as well.
func scrubValues(raws []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raws))
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, raw := range raws {
		add(raw)
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			collectStringLeaves(v, add)
		}
	}
	return out
}

// collectStringLeaves appends every string reachable inside a parsed JSON value.
func collectStringLeaves(v any, add func(string)) {
	switch t := v.(type) {
	case string:
		add(t)
	case map[string]any:
		for _, val := range t {
			collectStringLeaves(val, add)
		}
	case []any:
		for _, val := range t {
			collectStringLeaves(val, add)
		}
	}
}

// redact replaces every occurrence of each scrub string in s. It is a no-op
// when scrub is empty, so runs without secrets skip the work.
func redact(s string, scrub []string) string {
	for _, v := range scrub {
		s = strings.ReplaceAll(s, v, "[REDACTED]")
	}
	return s
}

// redactResult scrubs secret material from the displayable parts of a run
// result in place: the display tail, play-level error messages, per-task
// diffs and errors, and any fact that echoes a secret. The redacted result is
// what crosses the wire and is persisted, so secret values never reach the
// store.
func redactResult(result *ansible_playbook_wrapper.Result, scrub []string) {
	if len(scrub) == 0 {
		return
	}
	result.DisplayTail = redact(result.DisplayTail, scrub)
	for i := range result.Errors {
		result.Errors[i].Message = redact(result.Errors[i].Message, scrub)
	}
	for i := range result.Tasks {
		result.Tasks[i].Diff = redact(result.Tasks[i].Diff, scrub)
		result.Tasks[i].Error = redact(result.Tasks[i].Error, scrub)
	}
	for k, raw := range result.Facts {
		result.Facts[k] = json.RawMessage(redact(string(raw), scrub))
	}
}

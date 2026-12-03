// Package anonymizer removes secret values from free-form text such as logs,
// traces, command output and diffs, so no password (current or previous) is
// ever visible in clear text.
package anonymizer

import (
	"sort"
	"strings"
)

// Mask is the fixed replacement for every masked secret. It does not depend on
// the secret's length, so the original value's length is not leaked.
const Mask = "******"

// Anonymizer masks a fixed set of secret values out of text. Every secret is
// matched literally (regex special characters in a secret have no effect) and
// replaced with Mask, the secrets being applied longest first so that a
// secret containing another secret is fully masked.
type Anonymizer struct {
	secrets []string
}

// New returns an Anonymizer for the given secret values. Empty values are
// ignored (an empty secret would mask everything), duplicates are collapsed
// and the remaining values are ordered longest first.
func New(values ...string) *Anonymizer {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return &Anonymizer{secrets: out}
}

// Anonymize returns s with every occurrence of each secret replaced by Mask.
// It is a no-op when the anonymizer holds no secrets.
func (a *Anonymizer) Anonymize(s string) string {
	if a == nil || len(a.secrets) == 0 {
		return s
	}
	for _, v := range a.secrets {
		s = strings.ReplaceAll(s, v, Mask)
	}
	return s
}

// HasSecrets reports whether the anonymizer holds at least one secret.
func (a *Anonymizer) HasSecrets() bool {
	return a != nil && len(a.secrets) > 0
}

// Values returns a copy of the masked secret values in masking order (longest
// first).
func (a *Anonymizer) Values() []string {
	if a == nil {
		return nil
	}
	return append([]string(nil), a.secrets...)
}

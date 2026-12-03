package anonymizer

import (
	"reflect"
	"strings"
	"testing"
)

func TestAnonymizeReplacesEveryOccurrence(t *testing.T) {
	a := New("hunter2")
	if got := a.Anonymize("the password is hunter2, retry hunter2 now"); got != "the password is ******, retry ****** now" {
		t.Errorf("Anonymize = %q", got)
	}
}

func TestAnonymizeMatchesLiterally(t *testing.T) {
	// A secret full of regex metacharacters must be matched as plain text:
	// "a.c" must not match "abc", and the dot is not a wildcard.
	a := New("a.c", "a$c", "p@$$w{d}[x]?\\")
	if got := a.Anonymize("literal a.c here, abc must survive"); got != "literal ****** here, abc must survive" {
		t.Errorf("dot secret: Anonymize = %q", got)
	}
	if got := a.Anonymize("value a$c and p@$$w{d}[x]?\\ together"); got != "value ****** and ****** together" {
		t.Errorf("metacharacter secrets: Anonymize = %q", got)
	}
}

func TestAnonymizeLongestFirst(t *testing.T) {
	// "abcd" contains "abc": the longer secret must be applied first so the
	// whole secret is masked, leaving no tail behind.
	a := New("abc", "abcd")
	if got := a.Anonymize("x abcd y"); got != "x ****** y" {
		t.Errorf("Anonymize = %q, want the full 4-char secret masked", got)
	}
	// Same rule when the shorter secret is passed first.
	a = New("abcd", "abc")
	if got := a.Anonymize("x abcd y"); got != "x ****** y" {
		t.Errorf("Anonymize = %q, want the full 4-char secret masked", got)
	}
}

func TestAnonymizeIgnoresEmptySecrets(t *testing.T) {
	a := New("", "hunter2", "")
	if got := a.Anonymize("hunter2 and gaps"); got != "****** and gaps" {
		t.Errorf("Anonymize = %q, want only the real secret masked", got)
	}
	// An anonymizer with nothing to mask must not touch the text.
	a = New("", "")
	if got := a.Anonymize("nothing secret"); got != "nothing secret" {
		t.Errorf("Anonymize = %q, want the text unchanged", got)
	}
}

func TestAnonymizeUsesFixedMask(t *testing.T) {
	// The mask is always ******, whatever the secret's length: no length leak.
	cases := []struct {
		secret string
		text   string
		want   string
	}{
		{"ab", "x ab y", "x ****** y"},
		{"hunter2", "x hunter2 y", "x ****** y"},
		{"a much longer password value", "x a much longer password value y", "x ****** y"},
	}
	for _, c := range cases {
		if got := New(c.secret).Anonymize(c.text); got != c.want {
			t.Errorf("Anonymize(%q in %q) = %q, want %q", c.secret, c.text, got, c.want)
		}
	}
}

func TestAnonymizeDiffBothSides(t *testing.T) {
	// Spec example: a diff whose old side carries a previous value and whose
	// new side carries the current value; both sides must come out masked.
	in := `-db_password: "oldpwd"
+db_password: "new_password"`
	a := New("oldpwd", "new_password")
	want := `-db_password: "******"
+db_password: "******"`
	if got := a.Anonymize(in); got != want {
		t.Errorf("Anonymize(diff) = %q, want %q", got, want)
	}
}

func TestAnonymizeDeduplicatesAndOrders(t *testing.T) {
	a := New("bb", "aa", "bb", "c")
	got := a.Values()
	want := []string{"bb", "aa", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Values() = %v, want %v (deduped, longest first)", got, want)
	}
}

func TestAnonymizeIsIdempotent(t *testing.T) {
	a := New("hunter2")
	once := a.Anonymize("hunter2")
	twice := a.Anonymize(once)
	if once != "******" || twice != "******" {
		t.Errorf("Anonymize twice = %q / %q, want ****** both times", once, twice)
	}
}

func TestAnonymizeNilAndEmpty(t *testing.T) {
	var nilAnon *Anonymizer
	if got := nilAnon.Anonymize("untouched"); got != "untouched" {
		t.Errorf("nil Anonymize = %q, want the text unchanged", got)
	}
	if nilAnon.HasSecrets() {
		t.Errorf("nil HasSecrets = true, want false")
	}
	if got := nilAnon.Values(); got != nil {
		t.Errorf("nil Values() = %v, want nil", got)
	}
	empty := New()
	if empty.HasSecrets() {
		t.Errorf("empty HasSecrets = true, want false")
	}
	if got := empty.Anonymize("untouched"); got != "untouched" {
		t.Errorf("empty Anonymize = %q, want the text unchanged", got)
	}
}

func TestAnonymizeSequentialSedSemantics(t *testing.T) {
	// Secrets are applied one after another, longest first, like a sequence of
	// sed 's/<SECRET>/******/g' steps: a later (shorter) secret also matches
	// text that an earlier replacement just wrote.
	a := New("******", "**")
	want := "a " + strings.Repeat("*", 18) + " b ****** c"
	if got := a.Anonymize("a ****** b ** c"); got != want {
		t.Errorf("Anonymize = %q, want the sequential sed result %q", got, want)
	}
}

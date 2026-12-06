package anonymizer

import (
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestAnonymizer(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Anonymizer Suite")
}

var _ = Describe("New", func() {
	It("ignores empty secrets", func() {
		a := New("", "hunter2", "")
		Expect(a.Anonymize("hunter2 and gaps")).To(Equal("****** and gaps"))
	})

	It("leaves the text unchanged when there is nothing to mask", func() {
		// An anonymizer with nothing to mask must not touch the text.
		a := New("", "")
		Expect(a.Anonymize("nothing secret")).To(Equal("nothing secret"))
	})
})

var _ = Describe("Anonymize", func() {
	It("replaces every occurrence of a secret", func() {
		a := New("hunter2")
		Expect(a.Anonymize("the password is hunter2, retry hunter2 now")).To(Equal("the password is ******, retry ****** now"))
	})

	It("matches secrets literally, not as regular expressions", func() {
		// A secret full of regex metacharacters must be matched as plain text:
		// "a.c" must not match "abc", and the dot is not a wildcard.
		a := New("a.c", "a$c", "p@$$w{d}[x]?\\")
		Expect(a.Anonymize("literal a.c here, abc must survive")).To(Equal("literal ****** here, abc must survive"))
		Expect(a.Anonymize("value a$c and p@$$w{d}[x]?\\ together")).To(Equal("value ****** and ****** together"))
	})

	It("applies the longest secret first, regardless of argument order", func() {
		// "abcd" contains "abc": the longer secret must be applied first so the
		// whole secret is masked, leaving no tail behind.
		a := New("abc", "abcd")
		Expect(a.Anonymize("x abcd y")).To(Equal("x ****** y"))
		// Same rule when the shorter secret is passed first.
		a = New("abcd", "abc")
		Expect(a.Anonymize("x abcd y")).To(Equal("x ****** y"))
	})

	// The mask is always ******, whatever the secret's length: no length leak.
	cases := []struct {
		name   string
		secret string
		text   string
		want   string
	}{
		{"a 2-char secret", "ab", "x ab y", "x ****** y"},
		{"a 7-char secret", "hunter2", "x hunter2 y", "x ****** y"},
		{"a much longer secret", "a much longer password value", "x a much longer password value y", "x ****** y"},
	}
	for _, tc := range cases {
		It("uses a fixed mask for "+tc.name, func() {
			Expect(New(tc.secret).Anonymize(tc.text)).To(Equal(tc.want))
		})
	}

	It("masks secrets on both sides of a diff", func() {
		// Spec example: a diff whose old side carries a previous value and whose
		// new side carries the current value; both sides must come out masked.
		in := `-db_password: "oldpwd"
+db_password: "new_password"`
		a := New("oldpwd", "new_password")
		want := `-db_password: "******"
+db_password: "******"`
		Expect(a.Anonymize(in)).To(Equal(want))
	})

	It("is idempotent", func() {
		a := New("hunter2")
		once := a.Anonymize("hunter2")
		twice := a.Anonymize(once)
		Expect(once).To(Equal("******"))
		Expect(twice).To(Equal("******"))
	})

	It("applies secrets sequentially like sed substitutions", func() {
		// Secrets are applied one after another, longest first, like a sequence of
		// sed 's/<SECRET>/******/g' steps: a later (shorter) secret also matches
		// text that an earlier replacement just wrote.
		a := New("******", "**")
		want := "a " + strings.Repeat("*", 18) + " b ****** c"
		Expect(a.Anonymize("a ****** b ** c")).To(Equal(want))
	})

	It("is a no-op when it holds no secrets", func() {
		empty := New()
		Expect(empty.Anonymize("untouched")).To(Equal("untouched"))
	})

	It("is a no-op on a nil receiver", func() {
		var nilAnon *Anonymizer
		Expect(nilAnon.Anonymize("untouched")).To(Equal("untouched"))
	})
})

var _ = Describe("Values", func() {
	It("deduplicates and orders the secrets longest first", func() {
		a := New("bb", "aa", "bb", "c")
		got := a.Values()
		want := []string{"bb", "aa", "c"}
		Expect(got).To(Equal(want))
	})

	It("returns nil on a nil receiver", func() {
		var nilAnon *Anonymizer
		Expect(nilAnon.Values()).To(BeNil())
	})
})

var _ = Describe("HasSecrets", func() {
	It("is false for nil and empty anonymizers", func() {
		var nilAnon *Anonymizer
		Expect(nilAnon.HasSecrets()).To(BeFalse())
		empty := New()
		Expect(empty.HasSecrets()).To(BeFalse())
	})
})

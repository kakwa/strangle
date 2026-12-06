package store

import (
	"encoding/json"
	"fmt"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("OldValuesName", func() {
	It("prefixes the old values column name", func() {
		Expect(OldValuesName("db_password")).To(Equal("__old_values__db_password"))
		Expect(OldValuesName("a.b-c_d")).To(Equal("__old_values__a.b-c_d"))
	})
})

var _ = Describe("reservedName", func() {
	cases := []struct {
		name string
		want bool
	}{
		{"__old_values__db_password", true},
		{"__old_values__", true},
		{"x__old_values__y", false},
		{"db_password", false},
		{"old_values_db_password", false},
	}
	for _, c := range cases {
		It(fmt.Sprintf("returns %v for %q", c.want, c.name), func() {
			Expect(reservedName(c.name)).To(Equal(c.want))
		})
	}
})

func decodeHistory(t GinkgoTInterface, history string) []string {
	t.Helper()
	var values []string
	if err := json.Unmarshal([]byte(history), &values); err != nil {
		t.Fatalf("history %q is not a JSON array: %v", history, err)
	}
	return values
}

var _ = Describe("pushOldValue", func() {
	It("seeds an empty history", func() {
		Expect(decodeHistory(GinkgoT(), pushOldValue("", "v1"))).To(Equal([]string{"v1"}))
	})

	It("appends values in order", func() {
		history := ""
		for _, v := range []string{"v1", "v2", "v3"} {
			history = pushOldValue(history, v)
		}
		Expect(decodeHistory(GinkgoT(), history)).To(Equal([]string{"v1", "v2", "v3"}))
	})

	It("keeps only the last ten values", func() {
		history := ""
		for i := 1; i <= 15; i++ {
			history = pushOldValue(history, "v"+strconv.Itoa(i))
		}
		got := decodeHistory(GinkgoT(), history)
		Expect(got).To(HaveLen(MaxOldValues))
		// FIFO: the five oldest values were evicted, the newest last.
		Expect(got).To(Equal([]string{"v6", "v7", "v8", "v9", "v10", "v11", "v12", "v13", "v14", "v15"}))
	})

	for _, bad := range []string{"not json", `"just a string"`, "null", `{"a":1}`} {
		It(fmt.Sprintf("replaces invalid history %q", bad), func() {
			// A malformed or scalar history is replaced rather than corrupted.
			Expect(decodeHistory(GinkgoT(), pushOldValue(bad, "v1"))).To(Equal([]string{"v1"}))
		})
	}

	It("stores a structured secret as a single element", func() {
		// A secret whose value is itself a JSON document is stored as one string
		// element; the whole document is what the anonymizer must mask.
		first := `{"user":"bob","pass":"s3cr3t"}`
		history := pushOldValue("", first)
		history = pushOldValue(history, `{"user":"bob","pass":"newer"}`)
		Expect(decodeHistory(GinkgoT(), history)).To(Equal([]string{first, `{"user":"bob","pass":"newer"}`}))
	})
})

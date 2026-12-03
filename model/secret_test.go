package store

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
)

func TestOldValuesName(t *testing.T) {
	if got := OldValuesName("db_password"); got != "__old_values__db_password" {
		t.Errorf("OldValuesName = %q", got)
	}
	if got := OldValuesName("a.b-c_d"); got != "__old_values__a.b-c_d" {
		t.Errorf("OldValuesName = %q", got)
	}
}

func TestReservedName(t *testing.T) {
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
		if got := reservedName(c.name); got != c.want {
			t.Errorf("reservedName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

func decodeHistory(t *testing.T, history string) []string {
	t.Helper()
	var values []string
	if err := json.Unmarshal([]byte(history), &values); err != nil {
		t.Fatalf("history %q is not a JSON array: %v", history, err)
	}
	return values
}

func TestPushOldValueEmptyHistory(t *testing.T) {
	if got := decodeHistory(t, pushOldValue("", "v1")); !reflect.DeepEqual(got, []string{"v1"}) {
		t.Errorf("pushOldValue = %v, want [v1]", got)
	}
}

func TestPushOldValueAppendsInOrder(t *testing.T) {
	history := ""
	for _, v := range []string{"v1", "v2", "v3"} {
		history = pushOldValue(history, v)
	}
	if got := decodeHistory(t, history); !reflect.DeepEqual(got, []string{"v1", "v2", "v3"}) {
		t.Errorf("pushOldValue = %v, want [v1 v2 v3]", got)
	}
}

func TestPushOldValueKeepsLastTen(t *testing.T) {
	history := ""
	for i := 1; i <= 15; i++ {
		history = pushOldValue(history, "v"+strconv.Itoa(i))
	}
	got := decodeHistory(t, history)
	if len(got) != MaxOldValues {
		t.Fatalf("history length = %d, want %d", len(got), MaxOldValues)
	}
	// FIFO: the five oldest values were evicted, the newest last.
	want := []string{"v6", "v7", "v8", "v9", "v10", "v11", "v12", "v13", "v14", "v15"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("history = %v, want %v", got, want)
	}
}

func TestPushOldValueIgnoresInvalidHistory(t *testing.T) {
	// A malformed or scalar history is replaced rather than corrupted.
	for _, bad := range []string{"not json", `"just a string"`, "null", `{"a":1}`} {
		if got := decodeHistory(t, pushOldValue(bad, "v1")); !reflect.DeepEqual(got, []string{"v1"}) {
			t.Errorf("pushOldValue(%q) = %v, want [v1]", bad, got)
		}
	}
}

func TestPushOldValueStructuredSecrets(t *testing.T) {
	// A secret whose value is itself a JSON document is stored as one string
	// element; the whole document is what the anonymizer must mask.
	first := `{"user":"bob","pass":"s3cr3t"}`
	history := pushOldValue("", first)
	history = pushOldValue(history, `{"user":"bob","pass":"newer"}`)
	got := decodeHistory(t, history)
	want := []string{first, `{"user":"bob","pass":"newer"}`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pushOldValue = %v, want %v", got, want)
	}
}

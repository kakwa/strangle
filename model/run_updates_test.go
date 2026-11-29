package store

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestRunUpdatesJSONColumns guards the map-based UPDATE path used by
// UpdateRun and finalizeRun. GORM does not apply a field's serializer to map
// values, so the JSON columns must be handed to it as one serialized value:
// passing []PlaybookLog through makes pgx send a composite/record, which
// PostgreSQL rejects for a jsonb column (SQLSTATE 42804).
func TestRunUpdatesJSONColumns(t *testing.T) {
	rec := RunRecord{
		Logs:   []PlaybookLog{{Event: "play_start", Message: "Bootstrap hosts"}},
		Errors: []PlaybookLog{{Event: "error", Message: "Task failed: boom"}},
	}

	updates := runUpdates(rec)
	for _, column := range []string{"logs", "errors"} {
		value := updates[column]
		if _, ok := value.([]byte); !ok {
			t.Fatalf("runUpdates()[%q] = %T %v, want a serialized []byte", column, value, value)
		}
		var got []PlaybookLog
		if err := json.Unmarshal(value.([]byte), &got); err != nil {
			t.Fatalf("runUpdates()[%q] is not valid JSON: %v", column, err)
		}
		want := rec.Logs
		if column == "errors" {
			want = rec.Errors
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("runUpdates()[%q] = %+v, want %+v", column, got, want)
		}
	}

	// Nil means "no value" (JSON null); an explicitly empty slice stays an
	// empty JSON array, so finalizing a run clears an earlier attempt's logs.
	if got := string(runUpdates(RunRecord{})["logs"].([]byte)); got != "null" {
		t.Fatalf("runUpdates() nil logs = %q, want null", got)
	}
	empty := runUpdates(RunRecord{
		Logs:   []PlaybookLog{},
		Errors: []PlaybookLog{},
	})
	for _, column := range []string{"logs", "errors"} {
		if got := string(empty[column].([]byte)); got != "[]" {
			t.Fatalf("runUpdates()[%q] empty = %q, want []", column, got)
		}
	}
}

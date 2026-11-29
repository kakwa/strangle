package ansible_playbook_wrapper

import (
	"reflect"
	"testing"
)

func TestAggregateTaskHosts(t *testing.T) {
	got := aggregateTaskHosts([]TaskResult{
		{Host: "dns", Status: "skipped"},
		{Host: "dns", Status: "skipped"},
		{Host: "web", Status: "failed", Error: "boom"},
		{Host: "dns", Status: "changed", Diff: "+x"},
		{Host: "web", Status: "ok"},
	})
	want := taskHostArray{
		{Host: "dns", Status: "changed", Diff: "+x", Items: 3},
		{Host: "web", Status: "failed", Error: "boom", Items: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("aggregateTaskHosts() = %+v, want %+v", got, want)
	}
}

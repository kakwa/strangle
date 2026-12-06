package ansible_playbook_wrapper

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("aggregateTaskHosts", func() {
	It("folds task results per host into status, diff and occurrence count", func() {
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
		Expect(got).To(Equal(want))
	})
})

package ansible_playbook_wrapper

import (
	"testing"

	store "github.com/kakwa/strangle/model"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestAnsiblePlaybookWrapper(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "AnsiblePlaybookWrapper Suite")
}

var _ = Describe("isSSHConnectionFailure", func() {
	for _, tt := range []struct {
		name   string
		result Result
		want   bool
	}{
		{
			name:   "successful run",
			result: Result{ExitCode: 0, Errors: []store.PlaybookLog{{Message: "ssh handshake failed"}}},
			want:   false,
		},
		{
			name: "pending host key",
			result: Result{
				ExitCode: 2,
				Errors: []store.PlaybookLog{{
					Event:   "error",
					Message: "fatal: [host]: UNREACHABLE! ssh: handshake failed: host key SHA256:abc is pending approval",
				}},
			},
			want: true,
		},
		{
			name: "unreachable task",
			result: Result{
				ExitCode: 2,
				Tasks: []TaskResult{{
					Task:   "Gather Facts",
					Host:   "host",
					Status: "unreachable",
					Error:  "ssh dial tcp 127.0.0.1:22: connect: connection refused",
				}},
			},
			want: true,
		},
		{
			name: "ordinary task failure",
			result: Result{
				ExitCode: 2,
				Tasks: []TaskResult{{
					Task:   "Install package",
					Host:   "host",
					Status: "failed",
					Error:  "package not found",
				}},
			},
			want: false,
		},
	} {
		It(tt.name, func() {
			Expect(isSSHConnectionFailure(tt.result)).To(Equal(tt.want))
		})
	}
})

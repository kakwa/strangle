package ansible_playbook_wrapper

import (
	"testing"

	store "github.com/kakwa/strangle/model"
)

func TestIsSSHConnectionFailure(t *testing.T) {
	tests := []struct {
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSSHConnectionFailure(tt.result); got != tt.want {
				t.Fatalf("isSSHConnectionFailure() = %v, want %v", got, tt.want)
			}
		})
	}
}

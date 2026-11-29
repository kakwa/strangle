// Package jobprotocol defines the master/worker JSON-RPC protocol. It uses
// only the standard library (net/rpc with the net/rpc/jsonrpc codec): no
// schema or generated code.
package jobprotocol

import (
	"encoding/json"

	"github.com/kakwa/strangle/model"
)

// ServiceName is the net/rpc service name both sides register and call.
const ServiceName = "Worker"

// PingArgs and PingReply are the request/response of the liveness method.
type PingArgs struct{}

type PingReply struct {
	OK bool `json:"ok"`
}

// RunArgs carries one playbook dispatch.
type RunArgs struct {
	Collection string   `json:"collection,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	WorkingDir string   `json:"working_dir"`
	Args       []string `json:"args,omitempty"`
}

// TaskOutcome is the wire form of one task result on one host.
type TaskOutcome struct {
	Task   string `json:"task"`
	Host   string `json:"host"`
	Status string `json:"status"`
	Diff   string `json:"diff,omitempty"`
	Error  string `json:"error,omitempty"`
}

// HostCounters is the wire form of one host's recap counters.
type HostCounters struct {
	Host string `json:"host"`
	store.TaskCounters
}

// RunReply carries the exit code, display output, structured results and
// per-host facts. The master never parses Output to build task states.
type RunReply struct {
	ExitCode int                        `json:"exit_code"`
	Output   string                     `json:"output"`
	Error    string                     `json:"error,omitempty"`
	Facts    map[string]json.RawMessage `json:"facts,omitempty"`
	Hosts    []HostCounters             `json:"hosts,omitempty"`
	Tasks    []TaskOutcome              `json:"tasks,omitempty"`
	Logs     []store.PlaybookLog        `json:"logs,omitempty"`
	Errors   []store.PlaybookLog        `json:"errors,omitempty"`
}

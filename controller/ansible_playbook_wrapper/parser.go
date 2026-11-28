// This file parses the captured ansible-playbook output the applier records:
// recap lines and per-task results.
package ansible_playbook_wrapper

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/kakwa/strangle/model"
)

// TaskResult is the outcome of one task on one host.
type TaskResult struct {
	// Task is the task name from the "TASK [name]" header.
	Task string
	// Host is the inventory hostname.
	Host string
	// Status is ok, changed, failed, skipped or unreachable.
	Status string
	// Diff holds the --diff block for this task on this host (changed/failed only).
	Diff string
	// Error holds the "msg" of a failed task, when present.
	Error string
}

// HostSummary is the per-host recap line; the counters are the model's
// shared TaskCounters.
type HostSummary struct {
	Host string
	store.TaskCounters
}

var (
	// ANSI color codes (kept as a safety net; the captured output is usually
	// colorless because stdout is not a TTY).
	ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

	// Result lines look like:
	//   ok: [host]
	//   changed: [host]
	//   fatal: [host]: FAILED! => {...}
	//   skipping: [host]
	//   unreachable: [host]
	resultRE = regexp.MustCompile(`^(ok|changed|failed|fatal|skipping|skipped|unreachable|rescued|ignored|CRITICAL)\s*:\s*\[([^\]]+)\]`)

	recapRE = regexp.MustCompile(
		`^(\S+)\s*:\s*ok=(\d+)\s+changed=(\d+)\s+unreachable=(\d+)\s+failed=(\d+)\s+skipped=(\d+)\s+rescued=(\d+)\s+ignored=(\d+)`)

	msgRE = regexp.MustCompile(`"msg":\s*"((?:[^"\\]|\\.)*)"`)
)

// Parse walks the playbook output and returns the recap lines and the
// per-task results.
func Parse(output string) (summaries []HostSummary, tasks []TaskResult) {
	lines := strings.Split(ansiRE.ReplaceAllString(output, ""), "\n")

	var (
		currentTask    string
		inRecap        bool
		inJSON         bool
		collectingDiff bool
		pendingDiff    []string
	)

	flushDiff := func(tr *TaskResult) {
		if len(pendingDiff) > 0 && (tr.Status == "changed" || tr.Status == "failed") {
			tr.Diff = strings.TrimRight(strings.Join(pendingDiff, "\n"), "\n")
		}
		pendingDiff, collectingDiff = nil, false
	}

	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")

		// JSON continuation after "result: [host] => {". Only a line that
		// is just the closing brace ends the block.
		if inJSON {
			inJSON = strings.TrimSpace(line) != "}"
			continue
		}

		trimmed := strings.TrimLeft(line, " ")
		switch {
		case strings.HasPrefix(trimmed, "PLAY RECAP"):
			inRecap, collectingDiff, pendingDiff = true, false, nil
		case inRecap:
			if summary, ok := parseRecapLine(line); ok {
				summaries = append(summaries, summary)
			}
		case strings.HasPrefix(trimmed, "PLAY ["):
			currentTask, collectingDiff, pendingDiff = "", false, nil
		case strings.HasPrefix(trimmed, "TASK ["):
			currentTask = taskName(trimmed)
			collectingDiff, pendingDiff = false, nil
		default:
			if tr, ok, multiLine := parseResultLine(line, trimmed, currentTask); ok {
				flushDiff(&tr)
				inJSON = multiLine
				tasks = append(tasks, tr)
				continue
			}
			// A diff block starts at "--- ", "+++ " or "@@ " and runs until
			// the next result or structural line.
			collectingDiff = collectingDiff || strings.HasPrefix(trimmed, "--- ") ||
				strings.HasPrefix(trimmed, "+++ ") || strings.HasPrefix(trimmed, "@@ ")
			if collectingDiff {
				pendingDiff = append(pendingDiff, line)
			}
		}
	}
	return summaries, tasks
}

func parseRecapLine(line string) (HostSummary, bool) {
	m := recapRE.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return HostSummary{}, false
	}
	return HostSummary{
		Host: m[1],
		TaskCounters: store.TaskCounters{
			Ok: atoi(m[2]), Changed: atoi(m[3]), Unreachable: atoi(m[4]),
			Failed: atoi(m[5]), Skipped: atoi(m[6]), Rescued: atoi(m[7]), Ignored: atoi(m[8]),
		},
	}, true
}

func taskName(trimmed string) string {
	if end := strings.Index(trimmed, "]"); end > 0 {
		return strings.TrimSpace(trimmed[len("TASK ["):end])
	}
	return ""
}

// parseResultLine reports whether line is a result line, and whether a
// multi-line JSON body follows it.
func parseResultLine(line, trimmed, currentTask string) (TaskResult, bool, bool) {
	m := resultRE.FindStringSubmatch(trimmed)
	if m == nil {
		return TaskResult{}, false, false
	}
	status := m[1]
	switch status {
	case "fatal", "failed", "CRITICAL":
		status = "failed"
	case "skipping", "skipped":
		status = "skipped"
	}
	tr := TaskResult{Task: currentTask, Host: m[2], Status: status}
	if status == "failed" {
		if mm := msgRE.FindStringSubmatch(line); mm != nil {
			tr.Error = unquoteJSONString(mm[1])
		}
	}
	return tr, true, strings.Contains(line, "=> {") && !jsonBalanced(line)
}

// jsonBalanced reports whether all braces in the line are balanced, i.e. the
// JSON value completed on this line.
func jsonBalanced(line string) bool {
	depth := 0
	inStr := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inStr {
			switch c {
			case '\\':
				i++
			case '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
		}
	}
	return depth <= 0 && !inStr
}

// atoi is strconv.Atoi that drops the error: recap fields are always
// well-formed digits.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// unquoteJSONString decodes the escaped contents of a JSON string literal
// (the capture of "msg"). If the capture is not valid JSON the raw text is
// returned unchanged.
func unquoteJSONString(s string) string {
	var out string
	if err := json.Unmarshal([]byte(`"`+s+`"`), &out); err != nil {
		return s
	}
	return out
}

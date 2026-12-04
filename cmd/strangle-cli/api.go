package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kakwa/strangle/config"
	"github.com/spf13/cobra"
)

// apiResponseLimit keeps a malformed or hostile server from streaming an
// unbounded body into a CLI process.
const apiResponseLimit = 8 << 20

// apiOptions holds the flags shared by the API-backed commands.
type apiOptions struct {
	serverConfig string
	url          string
	token        string
	project      string
	json         bool
	limit        int
	playbook     string
	host         string
	fingerprint  string
	comment      string
	check        bool
	runLimit     string
}

type apiClient struct {
	base  string
	token string
	http  *http.Client
}

type apiScope struct {
	project string
}

// apiList is the standard envelope returned by every list endpoint. The
// custom decoder also accepts a bare array so the CLI keeps working against
// older servers during a rolling upgrade.
type apiList[T any] struct {
	Data  []T            `json:"data"`
	Links map[string]any `json:"_links"`
}

func (l *apiList[T]) UnmarshalJSON(b []byte) error {
	var envelope struct {
		Data  []T            `json:"data"`
		Links map[string]any `json:"_links"`
	}
	if err := json.Unmarshal(b, &envelope); err == nil && envelope.Data != nil {
		l.Data = envelope.Data
		l.Links = envelope.Links
		return nil
	}
	return json.Unmarshal(b, &l.Data)
}

// apiCommands returns the CLI subcommands backed by the versioned HTTP API.
func apiCommands() []*cobra.Command {
	return []*cobra.Command{runCmd(), hostsCmd(), hostCmd(), hostkeysCmd(), secretsCmd()}
}

// runCmd triggers a playbook run through the versioned API. --limit is passed
// as an Ansible host pattern, so `run demo/site --limit web1` only executes
// the playbook on web1.
func runCmd() *cobra.Command {
	opts := &apiOptions{}
	cmd := &cobra.Command{
		Use:   "run <project>[/<playbook>] [<playbook>]",
		Short: "Trigger a playbook run, optionally on one host.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, playbook, err := runScope(opts, args)
			if err != nil {
				return err
			}
			client, scope, err := scopedClient(opts, project)
			if err != nil {
				return err
			}

			body := map[string]any{}
			if opts.comment != "" {
				body["comment"] = opts.comment
			}
			if opts.check {
				body["check"] = true
			}
			if opts.runLimit != "" {
				body["limit"] = opts.runLimit
			}
			var payload any
			if len(body) > 0 {
				payload = body
			}

			var out map[string]any
			path := scopePath(scope, "playbooks", playbook, "runs")
			if err := client.do(cmd.Context(), http.MethodPost, path, payload, &out); err != nil {
				return err
			}
			if opts.json {
				return writeAPIJSON(cmd, out)
			}
			tsv(cmd, out["status"], out["run_id"], out["project"], out["playbook"],
				out["check"], out["comment"], out["limit"])
			return nil
		},
	}
	addAPIFlags(cmd, opts)
	cmd.Flags().StringVar(&opts.playbook, "playbook", "", "playbook to run (or use <project/playbook>)")
	cmd.Flags().StringVar(&opts.comment, "comment", "", "optional note to record with the run")
	cmd.Flags().BoolVar(&opts.check, "check", false, "run Ansible in check (dry-run) mode")
	cmd.Flags().StringVar(&opts.runLimit, "limit", "", "Ansible host pattern to restrict the run (for example a single host name)")
	return cmd
}

// runScope resolves the project/playbook spelling used by runCmd. It accepts
// the same two forms as hostkeys: <project>/<playbook> or a project plus
// --playbook. A legacy "<project> <playbook>" pair is accepted too.
func runScope(opts *apiOptions, args []string) (string, string, error) {
	var project, playbook string
	if len(args) == 2 {
		project, playbook = args[0], args[1]
		if opts.playbook != "" && opts.playbook != playbook {
			return "", "", fmt.Errorf("playbook %q from --playbook conflicts with %q", opts.playbook, playbook)
		}
	} else {
		var err error
		project, playbook, err = resolveTargetPlaybook(args[0], opts.playbook)
		if err != nil {
			return "", "", err
		}
	}
	if project == "" || playbook == "" {
		return "", "", errors.New("project and playbook are required")
	}
	if opts.project != "" && opts.project != project {
		return "", "", fmt.Errorf("project %q from --project conflicts with %q", opts.project, project)
	}
	return project, playbook, nil
}

func hostsCmd() *cobra.Command {
	opts := &apiOptions{}
	cmd := &cobra.Command{
		Use:   "hosts [project]",
		Short: "List the known hosts of a project.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, scope, err := clientFor(opts, args, 0)
			if err != nil {
				return err
			}
			var list apiList[map[string]any]
			if err := client.do(cmd.Context(), http.MethodGet, scopePath(scope, "hosts"), nil, &list); err != nil {
				return err
			}
			hosts := list.Data
			if opts.json {
				return writeAPIJSON(cmd, hosts)
			}
			for _, host := range hosts {
				tsv(cmd, host["name"], host["ip"], host["last_status"], host["in_inventory"],
					host["active"], host["last_seen_at"], host["last_run_at"])
			}
			return nil
		},
	}
	addAPIFlags(cmd, opts)
	return cmd
}

func hostCmd() *cobra.Command {
	opts := &apiOptions{}
	cmd := &cobra.Command{
		Use:   "host <name> [project]",
		Short: "Show one host and its run history for a playbook.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.playbook == "" {
				return errors.New("a playbook is required (--playbook)")
			}
			name := args[0]
			client, scope, err := clientFor(opts, args, 1)
			if err != nil {
				return err
			}

			var hostList apiList[map[string]any]
			if err := client.do(cmd.Context(), http.MethodGet, scopePath(scope, "hosts"), nil, &hostList); err != nil {
				return err
			}
			hosts := hostList.Data
			var host map[string]any
			for _, candidate := range hosts {
				if candidate["name"] == name {
					host = candidate
					break
				}
			}
			if host == nil {
				return fmt.Errorf("unknown host %q in project %q", name, scope.project)
			}

			runsPath := scopePath(scope, "playbooks", opts.playbook, "hosts", name, "runs")
			if opts.limit > 0 {
				runsPath += "?limit=" + fmt.Sprint(opts.limit)
			}
			var runList apiList[map[string]any]
			if err := client.do(cmd.Context(), http.MethodGet, runsPath, nil, &runList); err != nil {
				return err
			}
			runs := runList.Data
			if opts.json {
				return writeAPIJSON(cmd, map[string]any{"host": host, "runs": runs})
			}
			tsv(cmd, "host", host["name"], host["ip"], host["last_status"], host["active"], host["last_run_at"])
			for _, run := range runs {
				tsv(cmd, "run", run["run_id"], run["started_at"], run["playbook"], run["success"], run["exit_code"])
			}
			return nil
		},
	}
	addAPIFlags(cmd, opts)
	cmd.Flags().StringVar(&opts.playbook, "playbook", "", "playbook whose host history to show (required)")
	cmd.Flags().IntVar(&opts.limit, "limit", 0, "maximum number of runs")
	_ = cmd.MarkFlagRequired("playbook")
	return cmd
}

func hostkeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hostkeys",
		Short: "List and decide SSH host keys.",
	}
	listOpts := &apiOptions{}
	list := &cobra.Command{
		Use:   "list [project] [host]",
		Short: "List the SSH host keys of one host in a playbook.",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			targetArg, err := commandTarget(args, listOpts.project, "project", 0)
			if err != nil {
				return err
			}
			project, playbook, err := resolveTargetPlaybook(targetArg, listOpts.playbook)
			if err != nil {
				return err
			}
			host, err := commandTarget(args, listOpts.host, "host", 1)
			if err != nil {
				return err
			}
			client, scope, err := scopedClient(listOpts, project)
			if err != nil {
				return err
			}
			var list apiList[map[string]any]
			path := scopePath(scope, "playbooks", playbook, "hosts", host, "hostkeys")
			if err := client.do(cmd.Context(), http.MethodGet, path, nil, &list); err != nil {
				return err
			}
			keys := list.Data
			if listOpts.json {
				return writeAPIJSON(cmd, keys)
			}
			for _, key := range keys {
				tsv(cmd, key["project"], key["host"], key["fingerprint"], key["status"], key["first_seen"])
			}
			return nil
		},
	}
	addAPIFlags(list, listOpts)
	list.Flags().StringVar(&listOpts.playbook, "playbook", "", "playbook that contains the host (required)")
	list.Flags().StringVar(&listOpts.host, "host", "", "host whose keys to list (or second argument)")
	_ = list.MarkFlagRequired("playbook")

	approveOpts := &apiOptions{}
	approve := &cobra.Command{
		Use:   "approve <project/playbook> <host> [fingerprint]",
		Short: "Approve a pending SSH host key.",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return decideHostKey(cmd, *approveOpts, "approved", args)
		},
	}
	addAPIFlags(approve, approveOpts)
	approve.Flags().StringVar(&approveOpts.playbook, "playbook", "", "playbook that contains the host (or use <project/playbook>)")
	approve.Flags().StringVar(&approveOpts.fingerprint, "fingerprint", "", "fingerprint to record (or use the third argument)")

	rejectOpts := &apiOptions{}
	reject := &cobra.Command{
		Use:   "reject <project/playbook> <host>",
		Short: "Reject a pending SSH host key.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return decideHostKey(cmd, *rejectOpts, "rejected", args)
		},
	}
	addAPIFlags(reject, rejectOpts)
	reject.Flags().StringVar(&rejectOpts.playbook, "playbook", "", "playbook that contains the host (or use <project/playbook>)")

	cmd.AddCommand(list, approve, reject)
	return cmd
}

// secretsCmd lists a project's secret names and their types. Values are never
// shown by the CLI; vault-type secrets store only the KV path of their value,
// which is read from the configured Vault (or OpenBao) KV store at run time.
func secretsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secrets",
		Short: "List a project's secrets.",
	}

	listOpts := &apiOptions{}
	list := &cobra.Command{
		Use:   "list [project]",
		Short: "List the secret names of a project (values are never shown).",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, scope, err := clientFor(listOpts, args, 0)
			if err != nil {
				return err
			}
			var secretList apiList[map[string]any]
			if err := client.do(cmd.Context(), http.MethodGet, scopePath(scope, "secrets"), nil, &secretList); err != nil {
				return err
			}
			items := secretList.Data
			if listOpts.json {
				return writeAPIJSON(cmd, items)
			}
			for _, s := range items {
				name, _ := s["name"].(string)
				typ, _ := s["type"].(string)
				path, _ := s["path"].(string)
				tsv(cmd, name, typ, path, s["updated_at"])
			}
			return nil
		},
	}
	addAPIFlags(list, listOpts)

	cmd.AddCommand(list)
	return cmd
}

// resolveTargetPlaybook accepts the legacy "<project>/<playbook>" spelling and
// the newer "project plus --playbook" spelling. Both are kept because they are
// the user-facing names of the scope, not details of the HTTP route.
func resolveTargetPlaybook(targetArg, playbookFlag string) (string, string, error) {
	if targetArg == "" {
		return "", "", errors.New("project is required")
	}
	project, playbook, hasPlaybook := strings.Cut(targetArg, "/")
	if hasPlaybook {
		if project == "" || playbook == "" {
			return "", "", fmt.Errorf("project %q must be <project>/<playbook>", targetArg)
		}
		if playbookFlag != "" && playbookFlag != playbook {
			return "", "", fmt.Errorf("playbook %q from --playbook conflicts with scope %q", playbookFlag, targetArg)
		}
	} else {
		project = targetArg
		playbook = playbookFlag
	}
	if playbook == "" {
		return "", "", errors.New("a playbook is required (--playbook or <project/playbook>)")
	}
	return project, playbook, nil
}

func decideHostKey(cmd *cobra.Command, opts apiOptions, status string, args []string) error {
	project, playbook, err := resolveTargetPlaybook(args[0], opts.playbook)
	if err != nil {
		return err
	}
	host := args[1]
	if opts.project != "" && opts.project != project {
		return fmt.Errorf("project %q from --project conflicts with %q", project, opts.project)
	}
	client, scope, err := scopedClient(&opts, project)
	if err != nil {
		return err
	}

	fingerprint := opts.fingerprint
	if len(args) > 2 && args[2] != "" {
		if fingerprint != "" && fingerprint != args[2] {
			return fmt.Errorf("fingerprint %q from --fingerprint conflicts with %q", fingerprint, args[2])
		}
		fingerprint = args[2]
	}
	ops := []map[string]any{{"op": "replace", "path": "/status", "value": status}}
	if fingerprint != "" {
		if status != "approved" {
			return errors.New("a fingerprint can only be given when approving")
		}
		ops = append(ops, map[string]any{"op": "replace", "path": "/fingerprint", "value": fingerprint})
	}
	var out map[string]any
	path := scopePath(scope, "playbooks", playbook, "hosts", host)
	if err := client.do(cmd.Context(), http.MethodPatch, path, ops, &out); err != nil {
		return err
	}
	if opts.json {
		return writeAPIJSON(cmd, out)
	}
	value := out["status"]
	if value == nil {
		value = status
	}
	keyHost := out["host"]
	if keyHost == nil {
		keyHost = host
	}
	tsv(cmd, value, keyHost)
	return nil
}

func addAPIFlags(cmd *cobra.Command, opts *apiOptions) {
	cmd.Flags().StringVarP(&opts.serverConfig, "server-config", "s", "config/server.yml", "path to the server configuration file")
	cmd.Flags().StringVar(&opts.url, "url", "", "API base URL (default derived from server.yml)")
	cmd.Flags().StringVar(&opts.token, "token", "", "user API token (default auth.cli_token from server.yml)")
	cmd.Flags().StringVar(&opts.project, "project", "", "project name")
	cmd.Flags().BoolVar(&opts.json, "json", false, "print the API response as JSON")
}

// commandTarget resolves a required value from a positional argument (at
// index) or a flag, erroring when both are given and disagree.
func commandTarget(args []string, flag, name string, index int) (string, error) {
	value := flag
	if len(args) > index && args[index] != "" {
		if value != "" && value != args[index] {
			return "", fmt.Errorf("%s %q from --%s conflicts with %q", name, value, name, args[index])
		}
		value = args[index]
	}
	if value == "" {
		return "", fmt.Errorf("%s is required (argument or --%s)", name, name)
	}
	return value, nil
}

// scopedClient builds the API client and the scope of project. Project
// names are globally unique, so the project is the scope.
func scopedClient(opts *apiOptions, project string) (*apiClient, apiScope, error) {
	client, err := newAPIClient(*opts)
	if err != nil {
		return nil, apiScope{}, err
	}
	return client, apiScope{project: project}, nil
}

// clientFor resolves the project from a positional argument (at index) or the
// --project flag, then builds the client and its scope.
func clientFor(opts *apiOptions, args []string, index int) (*apiClient, apiScope, error) {
	project, err := commandTarget(args, opts.project, "project", index)
	if err != nil {
		return nil, apiScope{}, err
	}
	return scopedClient(opts, project)
}

func newAPIClient(opts apiOptions) (*apiClient, error) {
	conf, err := cfg.LoadServer(opts.serverConfig)
	if err != nil {
		return nil, err
	}
	base := opts.url
	if base == "" {
		base = apiBaseURL(conf)
	}
	token := opts.token
	if token == "" {
		token = conf.Auth.CLIToken
	}
	return &apiClient{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// apiBaseURL turns a listen address into a URL a CLI can dial. Wildcard bind
// addresses map to localhost, and TLS settings select HTTPS.
func apiBaseURL(conf cfg.ServerConfig) string {
	addr := conf.ListenAddr
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = addr, "80"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	scheme := "http"
	if conf.TLS.CertFile != "" && conf.TLS.KeyFile != "" {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// scopePath builds a canonical project-scoped API path. Every segment is
// escaped independently so host names cannot alter the route.
func scopePath(scope apiScope, parts ...string) string {
	path := "/api/v1/projects/" + url.PathEscape(scope.project)
	for _, part := range parts {
		path += "/" + url.PathEscape(part)
	}
	return path
}

func (c *apiClient) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request for %s: %w", path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("API %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, apiResponseLimit))
	if err != nil {
		return fmt.Errorf("read API response from %s: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var apiErr struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &apiErr)
		message := apiErr.Error
		if message == "" {
			message = strings.TrimSpace(string(payload))
		}
		if resp.StatusCode == http.StatusUnauthorized && c.token == "" {
			message += " (set auth.cli_token in server.yml or pass --token)"
		}
		return fmt.Errorf("API %s %s: %s: %s", method, path, resp.Status, message)
	}
	if out == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("decode API response from %s: %w", path, err)
	}
	return nil
}

func tsv(cmd *cobra.Command, fields ...any) {
	values := make([]string, len(fields))
	for i, field := range fields {
		if field == nil {
			values[i] = ""
			continue
		}
		values[i] = fmt.Sprint(field)
	}
	fmt.Fprintln(cmd.OutOrStdout(), strings.Join(values, "\t"))
}

func writeAPIJSON(cmd *cobra.Command, value any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

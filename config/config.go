// Package config loads strangle's runtime configuration from three kinds of
// YAML files:
//
//   - server.yml: process-level settings (listen address, log level, default
//     run schedule, database, auth placeholder).
//   - project.yml: the inventory of Ansible projects (projects) that
//     strangle applies; a project may carry a git upstream that strangle
//     clones and keeps in sync.
//   - strangle.yml: one per project, at the root of the project directory.
//     Each entry of its `playbooks` list is a named job with its own
//     playbook file, inventory, cron schedule and Ansible/SSH options.
//
// Configuration is file-only: there are no environment variables.
package cfg

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"text/template"
	"time"

	"github.com/robfig/cron/v3"
	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

// Config holds all runtime configuration for strangle.
type Config struct {
	// Server holds process-level settings (server.yml).
	Server ServerConfig
	// Projects are the Ansible projects to apply, each resolved from a
	// project.yml entry and its directory's strangle.yml.
	Projects []ProjectConfig
}

// Project returns the project with the given name.
func (c Config) Project(name string) (ProjectConfig, bool) {
	for _, t := range c.Projects {
		if t.Name == name {
			return t, true
		}
	}
	return ProjectConfig{}, false
}

// ServerConfig is the content of server.yml.
type ServerConfig struct {
	// ListenAddr is the address the HTTP server listens on. Defaults to
	// ":8080".
	ListenAddr string `yaml:"listen_addr,omitempty"`
	// LogLevel is the log level: debug, info, warn or error. Defaults to
	// "info".
	LogLevel string `yaml:"log_level,omitempty"`
	// RiverLogs holds the logging settings for the River job queue library.
	// It is independent of LogLevel so River's internal chatter can be
	// quietened without hiding strangle's own logs. Defaults to warn.
	RiverLogs RiverLogsConfig `yaml:"river_logs,omitempty"`
	// DatabaseLogs holds the logging settings for the GORM SQL statements the
	// run-history store emits. It is independent of LogLevel so query chatter
	// can be quietened (or turned on at debug) without affecting strangle's
	// own logs. Defaults to warn: errors and slow queries, nothing else.
	DatabaseLogs DatabaseLogsConfig `yaml:"database_logs,omitempty"`
	// Schedule is the fallback schedule for jobs that do not set one in
	// strangle.yml, in robfig/cron v3 format. Defaults to @every 15m.
	Schedule string `yaml:"schedule,omitempty"`
	// Database configures the run-history database.
	Database DatabaseConfig `yaml:"database,omitempty"`
	// Workers is how many worker child processes the master spawns to
	// execute playbook jobs. Each worker owns one embedded Ansible
	// interpreter, so more workers allow more concurrent runs. Defaults to 1.
	Workers int `yaml:"workers,omitempty"`
	// Workdir is the base directory for strangle's runtime files: the
	// worker socket tree, sandbox manifests, per-project scratch
	// directories and each worker's embedded Ansible plugins. An absolute
	// path is used as-is; a relative path resolves against the server
	// configuration file's directory. Defaults to "workdir" next to
	// server.yml.
	Workdir string `yaml:"workdir,omitempty"`
	// AuthDisable forces UI authentication off even when accounts exist. It
	// is opt-in (false by default) for local/dev setups where the UI should
	// stay open to anonymous visitors.
	AuthDisable bool `yaml:"auth_disable,omitempty"`
	// Auth configures API authentication. Token is the static sync token;
	// CLIToken is a user bearer token used by the CLI subcommands.
	Auth AuthConfig `yaml:"auth,omitempty"`
	// Sandbox configures Landlock isolation of playbook runs. Disabled by
	// default: enabling it pins each worker to one project and denies
	// Ansible writes outside a per-worker scratch directory.
	Sandbox SandboxConfig `yaml:"sandbox,omitempty"`
	// Retention is the default run-history policy for projects that do
	// not declare their own. Disabled when both limits are zero.
	Retention RetentionConfig `yaml:"retention,omitempty"`
	// HostCleanup is the default policy for removing hosts that are no
	// longer in a project's inventory and have not been seen for a while.
	HostCleanup HostCleanupConfig `yaml:"host_cleanup,omitempty"`
	// TLS enables HTTPS for the HTTP server. Both files must be set.
	TLS TLSConfig `yaml:"tls,omitempty"`
}

// WorkdirPath resolves Workdir to an absolute path: an absolute value is
// used as-is, a relative one against the server configuration file's
// directory. An empty value defaults to the "workdir" subdirectory of that
// directory, so strangle's runtime files live next to its configuration by
// default.
func (s *ServerConfig) WorkdirPath(serverPath string) (string, error) {
	dir := strings.TrimSpace(s.Workdir)
	if dir == "" {
		dir = "workdir"
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(serverPath), dir)
	}
	return filepath.Clean(dir), nil
}

// RiverLogsConfig is the `river_logs` block of server.yml. It only applies to
// logs emitted by the River library (client and migrator); strangle's own
// scheduler entries still follow server.log_level.
type RiverLogsConfig struct {
	// Level is debug, info, warn (also accepted: warning) or error.
	// Defaults to warn.
	Level string `yaml:"level,omitempty"`
}

// DatabaseLogsConfig is the `database_logs` block of server.yml. It only
// applies to the GORM SQL statements logged by the run-history store; the
// store's own lifecycle entries still follow server.log_level.
type DatabaseLogsConfig struct {
	// Level is debug, info, warn (also accepted: warning) or error. At warn
	// (the default) only errors and slow queries are logged; debug logs every
	// statement. Defaults to warn.
	Level string `yaml:"level,omitempty"`
}

// TLSConfig points at the certificate and private key used by the HTTP
// server. Both paths must be set; leaving them empty keeps plain HTTP.
type TLSConfig struct {
	CertFile string `yaml:"cert_file,omitempty"`
	KeyFile  string `yaml:"key_file,omitempty"`
}

// HostCleanupConfig controls automatic host removal. Delay is the minimum
// age of the host's last sight before it may be removed; Interval is the
// maintenance cadence and is only read from server.yml. Disabled when Delay
// is zero.
type HostCleanupConfig struct {
	Interval time.Duration `yaml:"interval,omitempty"`
	Delay    time.Duration `yaml:"delay,omitempty"`
}

// Enabled reports whether automatic host cleanup is configured.
func (h HostCleanupConfig) Enabled() bool { return h.Delay > 0 }

// RetentionConfig purges finished run history. MaxAge removes runs older
// than the duration; MaxCount keeps only the newest N runs. Both limits are
// optional and can be combined: a run is purged when either rule selects it.
// Interval is the maintenance cadence and is only read from server.yml.
type RetentionConfig struct {
	Interval time.Duration `yaml:"interval,omitempty"`
	MaxAge   time.Duration `yaml:"max_age,omitempty"`
	MaxCount int           `yaml:"max_count,omitempty"`
}

// Enabled reports whether either retention rule is configured.
func (r RetentionConfig) Enabled() bool {
	return r.MaxAge > 0 || r.MaxCount > 0
}

// SandboxConfig controls Landlock isolation between projects. It is
// opt-in because a sandboxed worker can only read its own project, a
// limited set of system paths (/usr plus a default /etc set) and the paths
// listed below; execution is denied except for an allow list.
type SandboxConfig struct {
	// Enabled turns on per-project workers and Landlock enforcement.
	Enabled bool `yaml:"enabled,omitempty"`
	// ReadOnly lists additional absolute paths made readable to every
	// sandboxed worker (for example a shared, read-only role repository).
	ReadOnly []string `yaml:"read_only,omitempty"`
	// Writable lists additional absolute paths a sandboxed worker may write
	// to. Project directories stay read-only regardless of this list.
	Writable []string `yaml:"writable,omitempty"`
	// ExecAllow lists absolute paths a sandboxed worker may execute. By
	// default only the binaries the local Ansible machinery needs itself
	// are allowed (the sh wrapper, mkdir/rm/chmod, sudo and the local
	// python3 interpreters). Add the commands playbooks run on localhost
	// here; the interpreters of scripts they invoke need entries too
	// (e.g. /usr/bin/perl for pvesh).
	ExecAllow []string `yaml:"exec_allow,omitempty"`
	// EtcAllow lists files and directories under /etc a sandboxed worker
	// may read, beyond the default set (passwd, group, hosts, resolv.conf,
	// nsswitch.conf, services, protocols, localtime, sudoers, sudoers.d
	// and ssl). Entries may be relative to /etc or absolute paths.
	EtcAllow []string `yaml:"etc_allow,omitempty"`
}

// AuthConfig holds the two independent credentials read from server.yml.
type AuthConfig struct {
	// Token is the static machine token. It is accepted only by project
	// hook endpoints and is never treated as a user identity.
	Token string `yaml:"token,omitempty"`
	// CLIToken is a user API token (st_...) used by strangle-cli commands.
	// The server ignores it: it is a client-side setting only.
	CLIToken string `yaml:"cli_token,omitempty"`
}

// DatabaseConfig configures the database that stores run history.
type DatabaseConfig struct {
	// DSN is the connection string. It is required: run history, users and
	// the job queue all live in the same database.
	//
	// PostgreSQL is selected by a postgres:// (or postgresql://) URI. Any
	// other value is treated as SQLite: a file path, a file: URI, or a
	// sqlite:// URI. Note the scheduler's River job queue is PostgreSQL-only,
	// so a full server still needs a postgres:// DSN; SQLite is intended for
	// local development and tests of the store itself.
	DSN string `yaml:"dsn"`
}

// ProjectInventory is the content of project.yml: the inventory of
// Ansible projects (projects) that strangle applies.
type ProjectInventory struct {
	// Projects is the ordered list of projects to apply.
	Projects []ProjectSpec `yaml:"projects"`
}

// UnmarshalYAML accepts the current `projects:` list plus the legacy
// `collections:` and older `targets:` lists used by older project.yml files.
// At most one list may be given; specifying more than one is a configuration
// error.
func (c *ProjectInventory) UnmarshalYAML(node *yaml.Node) error {
	var raw struct {
		Projects    []ProjectSpec `yaml:"projects"`
		Collections []ProjectSpec `yaml:"collections"`
		Targets     []ProjectSpec `yaml:"targets"`
	}
	if err := node.Decode(&raw); err != nil {
		return err
	}
	if len(raw.Projects) > 0 && (len(raw.Collections) > 0 || len(raw.Targets) > 0) {
		return errors.New("project: use either projects, collections or targets, not a combination")
	}
	if len(raw.Collections) > 0 && len(raw.Targets) > 0 {
		return errors.New("project: use either collections or targets, not both")
	}
	c.Projects = raw.Projects
	if len(raw.Collections) > 0 {
		c.Projects = append(c.Projects, raw.Collections...)
	}
	if len(raw.Targets) > 0 {
		c.Projects = append(c.Projects, raw.Targets...)
	}
	return nil
}

// ProjectSpec is one project.yml entry. It points at the directory of an
// Ansible project, which must contain a strangle.yml with named playbooks.
type ProjectSpec struct {
	// Name is the project's identifier. It is globally unique and exposed as
	// the project name in the versioned API.
	Name string `yaml:"name"`
	// Path is the directory of the Ansible project (the directory that
	// contains strangle.yml).
	Path string `yaml:"path"`
	// Git describes the upstream repository of the project. When set,
	// strangle clones the repository into Path and keeps it in sync.
	Git GitConfig `yaml:"git,omitempty"`
	// Retention overrides the server's default run-history policy for this
	// project. Only MaxAge and MaxCount are used here; the maintenance
	// interval is process-wide.
	Retention RetentionConfig `yaml:"retention,omitempty"`
	// HostCleanup overrides the server's host-cleanup delay for this
	// project. Only Delay is used here.
	HostCleanup HostCleanupConfig `yaml:"host_cleanup,omitempty"`
	// SSHKeys are private keys loaded into the database at startup and
	// offered to workers dialing hosts of this project.
	SSHKeys []SSHKeySpec `yaml:"ssh_keys,omitempty"`
}

// SSHKeySpec is one private key declared in project.yml. PrivateKey may
// hold the PEM material inline, or PrivateKeyFile may point at a file (paths
// resolve against project.yml). Managers load the resolved key into the
// database at startup, so the YAML stays the source of truth for these keys.
type SSHKeySpec struct {
	Name           string `yaml:"name"`
	PrivateKey     string `yaml:"private_key,omitempty"`
	PrivateKeyFile string `yaml:"private_key_file,omitempty"`
	Passphrase     string `yaml:"passphrase,omitempty"`
}

// GitConfig describes the upstream git repository of a project. When set,
// strangle clones the repository into the project's path and keeps it pinned
// to the tracked ref on every sync.
type GitConfig struct {
	// URL is the repository URL.
	URL string `yaml:"url,omitempty"`
	// Ref is a branch, tag or commit to track.
	Ref string `yaml:"ref,omitempty"`
	// Branch is the tracked branch; shorthand for Ref when Ref is empty.
	Branch string `yaml:"branch,omitempty"`
	// Token is an optional credential embedded in https clone/fetch URLs.
	Token string `yaml:"token,omitempty"`
}

// IsSet reports whether the project has an upstream repository configured.
func (g GitConfig) IsSet() bool { return g.URL != "" }

// EffectiveRef returns the ref the checkout is pinned to: Ref when set,
// otherwise Branch.
func (g GitConfig) EffectiveRef() string {
	if g.Ref != "" {
		return g.Ref
	}
	return g.Branch
}

// ProjectConfig is one Ansible project: the project.yml entry merged with
// the named playbooks of its directory's strangle.yml.
type ProjectConfig struct {
	// Name is the project's identifier from the project. It is globally
	// unique and exposed as the project name in the versioned API.
	Name string
	// Path is the resolved directory of the Ansible project.
	Path string
	// Git is the upstream repository placeholder from the project.
	Git GitConfig
	// Retention is this project's run-history policy, overriding the
	// server default when it enables either rule.
	Retention RetentionConfig
	// HostCleanup overrides the server's host-cleanup delay when enabled.
	HostCleanup HostCleanupConfig

	// WorkingDir is the directory the playbooks run from. Ansible resolves
	// ansible.cfg, relative paths and roles relative to it. Defaults to
	// Path.
	WorkingDir string

	// Schedule is the project-level default for jobs that do not set their
	// own. Empty means jobs inherit server.yml's schedule.
	Schedule string
	// Playbooks are the resolved, ordered jobs of this project.
	Playbooks []PlaybookConfig
	// SSHKeys are the resolved private keys to load into the database at
	// startup. PrivateKeyFile has been replaced by the file's contents.
	SSHKeys []SSHKeySpec
}

// Playbook returns the named playbook of the project.
func (t ProjectConfig) Playbook(name string) (PlaybookConfig, bool) {
	for _, pb := range t.Playbooks {
		if pb.Name == name {
			return pb, true
		}
	}
	return PlaybookConfig{}, false
}

// projectFile is the on-disk shape of a strangle.yml. Strict decoding of this
// struct rejects the old flat format (a list of file names plus a project-wide
// inventory) as well as misspelled keys.
type projectFile struct {
	WorkingDir string         `yaml:"working_dir,omitempty"`
	Options    OptionsSpec    `yaml:"options,omitempty"`
	Schedule   string         `yaml:"schedule,omitempty"`
	Playbooks  []PlaybookSpec `yaml:"playbooks"`
}

// PlaybookSpec is one entry of the `playbooks` list in strangle.yml.
type PlaybookSpec struct {
	// Name identifies the job in the API, web UI and run history.
	Name string `yaml:"name"`
	// Playbook is the playbook file to execute, relative to working_dir
	// (or absolute).
	Playbook string `yaml:"playbook"`
	// Inventory is the inventory file or directory, relative to working_dir
	// (or absolute).
	Inventory string `yaml:"inventory"`
	// Schedule is a robfig/cron v3 expression for this job. It overrides
	// the project-level schedule.
	Schedule string `yaml:"schedule,omitempty"`
	// Options override the project-level `options` defaults for this job.
	Options OptionsSpec `yaml:"options,omitempty"`
}

// OptionsSpec is the `options` block, both as project-level defaults and as a
// per-playbook override. Pointer scalars distinguish "unset" from false/0 so
// defaults can be overridden explicitly.
type OptionsSpec struct {
	User string `yaml:"user,omitempty"`
	// Connection is the Ansible connection plugin used for the run. It
	// defaults to strangle_ssh, the bridge into the process's SSH
	// multiplexer; other values (e.g. local) are passed through as-is.
	Connection             string   `yaml:"connection,omitempty"`
	Become                 *bool    `yaml:"become,omitempty"`
	BecomeMethod           string   `yaml:"become_method,omitempty"`
	BecomeUser             string   `yaml:"become_user,omitempty"`
	BecomePasswordFile     string   `yaml:"become_password_file,omitempty"`
	ConnectionPasswordFile string   `yaml:"connection_password_file,omitempty"`
	VaultPasswordFile      string   `yaml:"vault_password_file,omitempty"`
	SSH                    *SSHSpec `yaml:"ssh,omitempty"`
}

// SSHSpec is the YAML shape of the SSH transport options.
type SSHSpec struct {
	// Enabled is accepted for backward compatibility but has no effect:
	// every playbook runs through the strangle_ssh connection.
	Enabled              *bool            `yaml:"enabled,omitempty"`
	User                 string           `yaml:"user,omitempty"`
	Port                 *int             `yaml:"port,omitempty"`
	PrivateKeyFile       string           `yaml:"private_key_file,omitempty"`
	PrivateKeyPassphrase string           `yaml:"private_key_passphrase,omitempty"`
	UseAgent             *bool            `yaml:"use_agent,omitempty"`
	Password             string           `yaml:"password,omitempty"`
	HostKeyPolicy        HostKeyPolicy    `yaml:"host_key_policy,omitempty"`
	KnownHostsFile       string           `yaml:"known_hosts_file,omitempty"`
	CAFiles              []string         `yaml:"ca_files,omitempty"`
	Certificate          *CertificateSpec `yaml:"certificate,omitempty"`
}

// CertificateSpec configures short-lived SSH user certificates. It is a
// pointer in SSHSpec so a playbook override can distinguish "unset" from an
// explicit backend choice.
type CertificateSpec struct {
	Backend     CertificateBackend    `yaml:"backend,omitempty"`
	TTL         string                `yaml:"ttl,omitempty"`
	Principals  []string              `yaml:"principals,omitempty"`
	KeyIDPrefix string                `yaml:"key_id_prefix,omitempty"`
	Internal    *InternalCASpec       `yaml:"internal,omitempty"`
	Vault       *VaultCertificateSpec `yaml:"vault,omitempty"`
}

// InternalCASpec configures signing with a local CA private key.
type InternalCASpec struct {
	CAKeyFile string `yaml:"ca_key_file,omitempty"`
}

// VaultCertificateSpec configures Vault's SSH secrets engine. Credentials can
// come from YAML or, preferably, from files (e.g. mounted AppRole secrets).
type VaultCertificateSpec struct {
	Addr         string `yaml:"addr,omitempty"`
	Namespace    string `yaml:"namespace,omitempty"`
	Mount        string `yaml:"mount,omitempty"`
	Role         string `yaml:"role,omitempty"`
	AuthMount    string `yaml:"auth_mount,omitempty"`
	RoleID       string `yaml:"role_id,omitempty"`
	RoleIDFile   string `yaml:"role_id_file,omitempty"`
	SecretID     string `yaml:"secret_id,omitempty"`
	SecretIDFile string `yaml:"secret_id_file,omitempty"`
	CACertFile   string `yaml:"ca_cert_file,omitempty"`
}

// PlaybookOptions holds the resolved Ansible and SSH options of one playbook.
type PlaybookOptions struct {
	User string
	// Connection is the Ansible connection plugin for the run. Always set:
	// it defaults to the strangle_ssh bridge into the process's SSH
	// multiplexer.
	Connection             string
	Become                 bool
	BecomeMethod           string
	BecomeUser             string
	BecomePasswordFile     string
	ConnectionPasswordFile string
	VaultPasswordFile      string
	SSH                    SSHConfig
}

// PlaybookConfig is a validated, resolved entry of a project's playbooks list.
type PlaybookConfig struct {
	// Name is the job identifier used by the API, UI and run history.
	Name string
	// ProjectName is the project project this job belongs to.
	ProjectName string
	// ProjectPath is the project's project directory, used for default SSH
	// host-key files.
	ProjectPath string
	// Playbook is the configured playbook path (relative to WorkingDir).
	Playbook string
	// Inventory is the configured inventory path (relative to WorkingDir).
	Inventory string
	// WorkingDir is the absolute directory the job runs from.
	WorkingDir string
	// Schedule is the resolved robfig/cron v3 expression for this job.
	// Empty means it inherits server.yml's schedule.
	Schedule string
	// Options are the merged project-level and per-playbook options.
	Options PlaybookOptions
}

// SSHKey identifies this playbook's SSH manager. Managers are scoped per job
// so that different playbooks can use different credentials and host-key
// policies; the same key is used by the host-key approval API.
func (p PlaybookConfig) SSHKey() string {
	return p.ProjectName + "/" + p.Name
}

// PlaybookPath resolves the playbook file against WorkingDir.
func (p PlaybookConfig) PlaybookPath() string {
	if filepath.IsAbs(p.Playbook) {
		return p.Playbook
	}
	return filepath.Join(p.WorkingDir, p.Playbook)
}

// InventoryPath resolves the inventory against WorkingDir.
func (p PlaybookConfig) InventoryPath() string {
	if filepath.IsAbs(p.Inventory) {
		return p.Inventory
	}
	return filepath.Join(p.WorkingDir, p.Inventory)
}

// Args builds the ansible-playbook argument list for this job. --diff is
// always included; the become flags are only passed when become is enabled.
// An optional first argument enables Ansible's check (dry-run) mode for one
// run without changing the project configuration.
func (p PlaybookConfig) Args(check ...bool) []string {
	enabled := len(check) > 0 && check[0]
	return p.ArgsWithLimit(enabled, "")
}

// ArgsWithLimit builds the argument list for one run, optionally restricting
// Ansible to a host pattern with --limit. The pattern is passed as a separate
// argv element, never through a shell.
func (p PlaybookConfig) ArgsWithLimit(check bool, limit string) []string {
	args := []string{"--diff", "-i", p.Inventory}
	if check {
		args = append(args, "--check")
	}
	if limit != "" {
		args = append(args, "--limit", limit)
	}
	if p.Options.Connection != "" {
		args = append(args, "--connection", p.Options.Connection)
	}

	if p.Options.User != "" {
		args = append(args, "-u", p.Options.User)
	}
	if p.Options.Become {
		args = append(args, "-b")
		if p.Options.BecomeMethod != "" {
			args = append(args, "--become-method", p.Options.BecomeMethod)
		}
		if p.Options.BecomeUser != "" {
			args = append(args, "--become-user", p.Options.BecomeUser)
		}
		if p.Options.BecomePasswordFile != "" {
			args = append(args, "--become-password-file", p.Options.BecomePasswordFile)
		}
	}
	if p.Options.ConnectionPasswordFile != "" {
		args = append(args, "--connection-password-file", p.Options.ConnectionPasswordFile)
	}
	if p.Options.VaultPasswordFile != "" {
		args = append(args, "--vault-password-file", p.Options.VaultPasswordFile)
	}

	return append(args, p.Playbook)
}

// HostKeyPolicy controls how unknown SSH host keys are handled.
type HostKeyPolicy string

const (
	// PolicyKnownHosts verifies against a classic known_hosts file.
	PolicyKnownHosts HostKeyPolicy = "known_hosts"
	// PolicyAPI denies unknown keys until they are approved over the API/UI.
	PolicyAPI HostKeyPolicy = "api"
	// PolicyCA trusts host certificates signed by a configured CA.
	PolicyCA HostKeyPolicy = "ca"
	// PolicyAuto trusts the first key seen for a host and rejects later changes.
	PolicyAuto HostKeyPolicy = "auto"
	// PolicyInsecure accepts any host key. For development only.
	PolicyInsecure HostKeyPolicy = "insecure"
)

// Valid reports whether p is a known host key policy.
func (p HostKeyPolicy) Valid() bool {
	switch p {
	case PolicyKnownHosts, PolicyAPI, PolicyCA, PolicyAuto, PolicyInsecure:
		return true
	}
	return false
}

// CertificateBackend selects how ephemeral SSH user certificates are signed.
type CertificateBackend string

const (
	// CertificateInternal signs certificates with a local CA private key.
	CertificateInternal CertificateBackend = "internal"
	// CertificateVault signs certificates through Vault's SSH secrets engine.
	CertificateVault CertificateBackend = "vault"
)

// Valid reports whether b is a supported certificate backend.
func (b CertificateBackend) Valid() bool {
	return b == CertificateInternal || b == CertificateVault
}

// CertificateConfig is the resolved certificate configuration of one playbook.
type CertificateConfig struct {
	Backend     CertificateBackend
	TTL         time.Duration
	Principals  []string
	KeyIDPrefix string
	Internal    InternalCAConfig
	Vault       VaultCertificateConfig
}

// InternalCAConfig is the resolved local-CA certificate configuration.
type InternalCAConfig struct {
	CAKeyFile string
}

// VaultCertificateConfig is the resolved Vault certificate configuration.
// RoleID and SecretID may have been read from files at config load time.
type VaultCertificateConfig struct {
	Addr         string
	Namespace    string
	Mount        string
	Role         string
	AuthMount    string
	RoleID       string
	RoleIDFile   string
	SecretID     string
	SecretIDFile string
	CACertFile   string
}

// SSHConfig configures the persistent SSH connections owned by the Go process
// for one playbook.
type SSHConfig struct {
	Enabled              bool               `yaml:"enabled,omitempty"`
	User                 string             `yaml:"user,omitempty"`
	Port                 int                `yaml:"port,omitempty"`
	PrivateKeyFile       string             `yaml:"private_key_file,omitempty"`
	PrivateKeyPassphrase string             `yaml:"private_key_passphrase,omitempty"`
	UseAgent             bool               `yaml:"use_agent,omitempty"`
	Password             string             `yaml:"password,omitempty"`
	HostKeyPolicy        HostKeyPolicy      `yaml:"host_key_policy,omitempty"`
	KnownHostsFile       string             `yaml:"known_hosts_file,omitempty"`
	CAFiles              []string           `yaml:"ca_files,omitempty"`
	Certificate          *CertificateConfig `yaml:"certificate,omitempty"`
}

// readYAML reads and unmarshals the YAML file at path into v.
func readYAML(path string, v any) error {
	//nolint:gosec // G304: path is an operator-specified configuration file
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %q: %w", path, err)
	}
	if err := yaml.Unmarshal(data, v); err != nil {
		return fmt.Errorf("parse %q: %w", path, err)
	}
	return nil
}

// readServer and readProject are the shared read/parse steps of the three
// public loaders. They do not validate: LoadServer validates server settings
// and LoadProjects only needs the project/org mapping.
func readServer(path string) (ServerConfig, error) {
	var cfg ServerConfig
	if err := readYAML(path, &cfg); err != nil {
		return ServerConfig{}, err
	}
	return cfg, nil
}

func readProject(path string) (ProjectInventory, error) {
	var coll ProjectInventory
	if err := readYAML(path, &coll); err != nil {
		return ProjectInventory{}, err
	}
	if len(coll.Projects) == 0 {
		return ProjectInventory{}, fmt.Errorf("project %q: projects is required (non-empty list)", path)
	}
	return coll, nil
}

// normalizeProjectSpecs checks the fields every loader needs. Path and policy
// validation are done only by Load.
func normalizeProjectSpecs(coll *ProjectInventory) error {
	seen := map[string]struct{}{}
	for i := range coll.Projects {
		spec := &coll.Projects[i]
		if spec.Name == "" {
			return errors.New("project: every project needs a name")
		}
		if _, dup := seen[spec.Name]; dup {
			return fmt.Errorf("project: duplicate project name %q", spec.Name)
		}
		seen[spec.Name] = struct{}{}
	}
	return nil
}

// resolveSSHKeys reads the key material of one project's ssh_keys list
// and validates that every entry parses as an SSH private key. Relative
// private_key_file paths resolve against project.yml's directory, the same
// way project paths do.
func resolveSSHKeys(specs []SSHKeySpec, dir, label string) ([]SSHKeySpec, error) {
	out := make([]SSHKeySpec, 0, len(specs))
	seen := map[string]struct{}{}
	for i, spec := range specs {
		where := fmt.Sprintf("%s: ssh_keys[%d]", label, i)
		if spec.Name == "" {
			return nil, errors.New(where + " needs a name")
		}
		if _, dup := seen[spec.Name]; dup {
			return nil, fmt.Errorf("%s: duplicate ssh key name %q", where, spec.Name)
		}
		seen[spec.Name] = struct{}{}
		if (spec.PrivateKey == "") == (spec.PrivateKeyFile == "") {
			return nil, errors.New(where + " needs exactly one of private_key or private_key_file")
		}
		if spec.PrivateKeyFile != "" {
			path := spec.PrivateKeyFile
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			//nolint:gosec // G304: path is an operator-specified configuration file
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("%s: read private key: %w", where, err)
			}
			spec.PrivateKey = string(data)
		}
		spec.PrivateKeyFile = ""
		out = append(out, spec)
	}
	// Parse after every entry has been checked so structural mistakes (such
	// as duplicate names) are reported before any key material error.
	for i, spec := range out {
		var err error
		if spec.Passphrase != "" {
			_, err = ssh.ParsePrivateKeyWithPassphrase([]byte(spec.PrivateKey), []byte(spec.Passphrase))
		} else {
			_, err = ssh.ParsePrivateKey([]byte(spec.PrivateKey))
		}
		if err != nil {
			return nil, fmt.Errorf("%s: ssh_keys[%d] (%q): %w", label, i, spec.Name, err)
		}
	}
	return out, nil
}

// Load reads the server.yml and project.yml files and resolves each
// project's strangle.yml, applying defaults.
func Load(serverPath, projectPath string) (Config, error) {
	cfg := Config{}
	var err error
	if cfg.Server, err = readServer(serverPath); err != nil {
		return Config{}, err
	}
	coll, err := readProject(projectPath)
	if err != nil {
		return Config{}, err
	}
	if err := normalizeProjectSpecs(&coll); err != nil {
		return Config{}, err
	}

	// Relative project paths resolve against the project file's directory
	// (not the working directory), so a project.yml can be placed next to
	// the projects it lists.
	collDir := filepath.Dir(projectPath)
	cfg.Projects = make([]ProjectConfig, 0, len(coll.Projects))
	for i := range coll.Projects {
		spec := &coll.Projects[i]
		label := fmt.Sprintf("project: project %q", spec.Name)
		if spec.Path == "" {
			return Config{}, fmt.Errorf("%s needs a path", label)
		}
		if err := validateRetention(label, &spec.Retention); err != nil {
			return Config{}, err
		}
		if err := validateHostCleanup(label, &spec.HostCleanup); err != nil {
			return Config{}, err
		}
		p := spec.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(collDir, p)
		}
		path, err := filepath.Abs(p)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", label, err)
		}
		spec.Path = path
		keys, err := resolveSSHKeys(spec.SSHKeys, collDir, label)
		if err != nil {
			return Config{}, err
		}
		spec.SSHKeys = keys
		if spec.Git.IsSet() {
			// A git-backed project's strangle.yml lives inside the repository
			// and may not exist before the first clone; the project
			// manager loads it once the checkout is in place.
			cfg.Projects = append(cfg.Projects, ProjectConfig{
				Name:        spec.Name,
				Path:        path,
				Git:         spec.Git,
				Retention:   spec.Retention,
				HostCleanup: spec.HostCleanup,
				WorkingDir:  path,
				SSHKeys:     keys,
			})
			continue
		}
		t, err := LoadProject(*spec, path, nil)
		if err != nil {
			return Config{}, err
		}
		cfg.Projects = append(cfg.Projects, t)
	}

	if err := cfg.Server.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadServer reads only the server.yml file, without a project. It is
// used by commands that need server-level settings (like the DSN) without
// resolving the full project inventory.
func LoadServer(serverPath string) (ServerConfig, error) {
	cfg, err := readServer(serverPath)
	if err != nil {
		return ServerConfig{}, err
	}
	if err := cfg.validate(); err != nil {
		return ServerConfig{}, err
	}
	return cfg, nil
}

// LoadProjects reads only project.yml. It is used by client-side
// commands that need the project list but do not want to resolve every
// project's strangle.yml.
func LoadProjects(projectPath string) ([]ProjectSpec, error) {
	coll, err := readProject(projectPath)
	if err != nil {
		return nil, err
	}
	if err := normalizeProjectSpecs(&coll); err != nil {
		return nil, err
	}
	return coll.Projects, nil
}

// LoadProject reads and validates the strangle.yml in path and returns the
// resolved project. When vars is non-nil (git-backed projects, reloaded after a
// sync), its values are substituted as Go templates in the working_dir,
// playbook and inventory fields, so a branch can select different files, e.g.
// `inventory: inventories/{{ .Branch }}.ini`. Available variables: Name
// (the project name) and Branch (the tracked branch or ref).
func LoadProject(spec ProjectSpec, path string, vars map[string]string) (ProjectConfig, error) {
	cfgPath := filepath.Join(path, "strangle.yml")
	//nolint:gosec // G304: path is the configured project directory
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return ProjectConfig{}, fmt.Errorf("project %q: read %q: %w", spec.Name, cfgPath, err)
	}
	var file projectFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return ProjectConfig{}, fmt.Errorf("project %q: parse strangle.yml: %w", spec.Name, err)
	}
	if len(file.Playbooks) == 0 {
		return ProjectConfig{}, fmt.Errorf("project %q: playbooks is required (non-empty list of named jobs)", spec.Name)
	}

	td := templateData{Name: spec.Name, Branch: vars["Branch"]}
	if wd, err := td.render(file.WorkingDir); err != nil {
		return ProjectConfig{}, fmt.Errorf("project %q: working_dir: %w", spec.Name, err)
	} else {
		file.WorkingDir = wd
	}

	targetSchedule, err := resolveSchedule(file.Schedule, td, fmt.Sprintf("project %q", spec.Name))
	if err != nil {
		return ProjectConfig{}, err
	}
	t := ProjectConfig{
		Name:        spec.Name,
		Path:        path,
		Git:         spec.Git,
		Retention:   spec.Retention,
		HostCleanup: spec.HostCleanup,
		Schedule:    targetSchedule,
		SSHKeys:     spec.SSHKeys,
	}
	switch {
	case file.WorkingDir == "":
		t.WorkingDir = path
	case filepath.IsAbs(file.WorkingDir):
		t.WorkingDir = file.WorkingDir
	default:
		t.WorkingDir = filepath.Join(path, file.WorkingDir)
	}

	seen := map[string]struct{}{}
	for _, ps := range file.Playbooks {
		if ps.Name == "" {
			return ProjectConfig{}, fmt.Errorf("project %q: every playbook needs a name", spec.Name)
		}
		if !validPlaybookName(ps.Name) {
			return ProjectConfig{}, fmt.Errorf("project %q: invalid playbook name %q (use letters, digits, '.', '_' or '-')", spec.Name, ps.Name)
		}
		if _, dup := seen[ps.Name]; dup {
			return ProjectConfig{}, fmt.Errorf("project %q: duplicate playbook name %q", spec.Name, ps.Name)
		}
		seen[ps.Name] = struct{}{}
		if ps.Playbook, err = td.render(ps.Playbook); err != nil {
			return ProjectConfig{}, fmt.Errorf("project %q: playbook %q: playbook: %w", spec.Name, ps.Name, err)
		}
		if ps.Inventory, err = td.render(ps.Inventory); err != nil {
			return ProjectConfig{}, fmt.Errorf("project %q: playbook %q: inventory: %w", spec.Name, ps.Name, err)
		}
		if ps.Playbook == "" {
			return ProjectConfig{}, fmt.Errorf("project %q: playbook %q needs a playbook file", spec.Name, ps.Name)
		}
		if ps.Inventory == "" {
			return ProjectConfig{}, fmt.Errorf("project %q: playbook %q needs an inventory", spec.Name, ps.Name)
		}

		pbSchedule, err := resolveSchedule(ps.Schedule, td,
			fmt.Sprintf("project %q: playbook %q", spec.Name, ps.Name))
		if err != nil {
			return ProjectConfig{}, err
		}
		if pbSchedule == "" {
			pbSchedule = targetSchedule
		}
		options, err := resolveOptions(overlay(file.Options, ps.Options), path, ps.Name)
		if err != nil {
			return ProjectConfig{}, fmt.Errorf("project %q: playbook %q: %w", spec.Name, ps.Name, err)
		}
		t.Playbooks = append(t.Playbooks, PlaybookConfig{
			Name:        ps.Name,
			ProjectName: spec.Name,
			ProjectPath: path,
			Playbook:    ps.Playbook,
			Inventory:   ps.Inventory,
			Schedule:    pbSchedule,
			WorkingDir:  t.WorkingDir,
			Options:     options,
		})
	}
	return t, nil
}

// templateData holds the template variables available in strangle.yml fields
// of git-backed projects.
type templateData struct {
	Name   string
	Branch string
}

// render substitutes {{ .Name }} and {{ .Branch }} in s. Strings without
// template actions pass through unchanged.
func (d templateData) render(s string) (string, error) {
	if !strings.Contains(s, "{{") {
		return s, nil
	}
	tmpl, err := template.New("strangle").Parse(s)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, d); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// resolveSchedule validates a project or playbook level robfig/cron v3
// schedule. It may be templated in git-backed projects, so a branch can select a
// different cadence.
func resolveSchedule(scheduleSpec string, td templateData, where string) (string, error) {
	raw, err := td.render(scheduleSpec)
	if err != nil {
		return "", fmt.Errorf("%s: schedule: %w", where, err)
	}
	if raw == "" {
		return "", nil
	}
	if err := parseSchedule(raw); err != nil {
		return "", fmt.Errorf("%s: %w", where, err)
	}
	return raw, nil
}

// validPlaybookName rejects path separators and other characters that would
// make the name unsafe as a URL segment, an SSH-scope or a host-key file
// suffix.
func validPlaybookName(name string) bool {
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '_' || r == '-'):
		default:
			return false
		}
	}
	return name != ""
}

// overlay returns base with every field of over that is set copied over. A
// string is set when non-empty, a slice when non-empty, a pointer when
// non-nil; everything else (an explicit false or 0 behind a pointer) is set.
// Struct fields merge recursively, so a nested block in over replaces only
// the fields it names. This is the single rule behind the options, SSH and
// certificate merges below.
func overlay[T any](base, over T) T {
	bv, ov := reflect.ValueOf(base), reflect.ValueOf(over)
	out := reflect.New(bv.Type()).Elem()
	out.Set(bv)
	for i := 0; i < ov.NumField(); i++ {
		fv := ov.Field(i)
		if !fieldSet(fv) {
			continue
		}
		bf := out.Field(i)
		switch fv.Kind() {
		case reflect.Pointer:
			if bf.IsNil() {
				bf.Set(fv)
			} else {
				merged := reflect.New(fv.Type().Elem())
				merged.Elem().Set(reflect.ValueOf(overlay(bf.Elem().Interface(), fv.Elem().Interface())))
				bf.Set(merged)
			}
		case reflect.Struct:
			bf.Set(reflect.ValueOf(overlay(bf.Interface(), fv.Interface())))
		default:
			bf.Set(fv)
		}
	}
	return out.Interface().(T)
}

// fieldSet reports whether a spec field is set in the overlay sense.
func fieldSet(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return v.String() != ""
	case reflect.Slice:
		return v.Len() > 0
	case reflect.Pointer:
		return !v.IsNil()
	default:
		return true
	}
}

// DefaultConnection is the connection plugin every playbook runs with. It is
// the bridge into the process's Go SSH multiplexer, so no playbook ever
// shells out to the ssh, sftp or rsync binaries.
const DefaultConnection = "strangle_ssh"

// resolveOptions turns a YAML options block into concrete values and applies
// the SSH defaults. Every playbook is resolved to a complete SSH
// configuration, even without an ssh block, because the strangle_ssh
// connection is always used. Host-key trust decisions live in the database,
// scoped per project, so only the known_hosts file policy needs a path.
func resolveOptions(spec OptionsSpec, targetPath, playbookName string) (PlaybookOptions, error) {
	o := PlaybookOptions{
		User:                   spec.User,
		Connection:             spec.Connection,
		Become:                 or(spec.Become, false),
		BecomeMethod:           spec.BecomeMethod,
		BecomeUser:             spec.BecomeUser,
		BecomePasswordFile:     spec.BecomePasswordFile,
		ConnectionPasswordFile: spec.ConnectionPasswordFile,
		VaultPasswordFile:      spec.VaultPasswordFile,
	}
	if o.Connection == "" {
		o.Connection = DefaultConnection
	}

	s := SSHSpec{}
	if spec.SSH != nil {
		s = *spec.SSH
	}
	o.SSH = SSHConfig{
		Enabled:              true,
		User:                 s.User,
		Port:                 or(s.Port, 0),
		PrivateKeyFile:       s.PrivateKeyFile,
		PrivateKeyPassphrase: s.PrivateKeyPassphrase,
		UseAgent:             or(s.UseAgent, false),
		Password:             s.Password,
		HostKeyPolicy:        s.HostKeyPolicy,
		KnownHostsFile:       s.KnownHostsFile,
		CAFiles:              s.CAFiles,
	}
	if s.Certificate != nil {
		cert, err := resolveCertificate(*s.Certificate)
		if err != nil {
			return o, fmt.Errorf("ssh.certificate: %w", err)
		}
		o.SSH.Certificate = &cert
	}
	if o.SSH.Certificate != nil {
		if o.SSH.PrivateKeyFile == "" {
			return o, errors.New("ssh.certificate requires ssh.private_key_file")
		}
		if o.SSH.UseAgent {
			return o, errors.New("ssh.certificate does not support ssh.use_agent; use ssh.private_key_file")
		}
	}
	if o.SSH.User == "" {
		o.SSH.User = o.User
	}
	if o.SSH.Port == 0 {
		o.SSH.Port = 22
	}
	if o.SSH.HostKeyPolicy == "" {
		o.SSH.HostKeyPolicy = PolicyAPI
	}
	if !o.SSH.HostKeyPolicy.Valid() {
		return o, fmt.Errorf("ssh.host_key_policy must be one of %s, %s, %s, %s, %s (got %q)",
			PolicyAPI, PolicyKnownHosts, PolicyCA, PolicyAuto, PolicyInsecure, o.SSH.HostKeyPolicy)
	}
	if o.SSH.HostKeyPolicy == PolicyCA && len(o.SSH.CAFiles) == 0 {
		return o, errors.New("ssh.host_key_policy ca requires at least one ssh.ca_files entry")
	}
	prefix := filepath.Join(targetPath, "strangle."+playbookName)
	if o.SSH.KnownHostsFile == "" {
		o.SSH.KnownHostsFile = prefix + ".known_hosts"
	}
	return o, nil
}

// resolveCertificate validates certificate options and fills in defaults.
func resolveCertificate(spec CertificateSpec) (CertificateConfig, error) {
	c := CertificateConfig{
		Backend:     spec.Backend,
		TTL:         10 * time.Minute,
		Principals:  append([]string(nil), spec.Principals...),
		KeyIDPrefix: spec.KeyIDPrefix,
	}
	if !c.Backend.Valid() {
		return c, fmt.Errorf("backend must be %q or %q (got %q)", CertificateInternal, CertificateVault, c.Backend)
	}
	if spec.TTL != "" {
		ttl, err := time.ParseDuration(spec.TTL)
		if err != nil {
			return c, fmt.Errorf("ttl %q is not a duration: %w", spec.TTL, err)
		}
		if ttl < time.Minute || ttl > 24*time.Hour {
			return c, fmt.Errorf("ttl %q must be between 1m and 24h", spec.TTL)
		}
		c.TTL = ttl
	}
	if c.KeyIDPrefix == "" {
		c.KeyIDPrefix = "strangle"
	}

	switch c.Backend {
	case CertificateInternal:
		if spec.Internal == nil || spec.Internal.CAKeyFile == "" {
			return c, errors.New("internal requires internal.ca_key_file")
		}
		c.Internal = InternalCAConfig{CAKeyFile: spec.Internal.CAKeyFile}
	case CertificateVault:
		if spec.Vault == nil {
			return c, errors.New("vault requires a vault block")
		}
		v := spec.Vault
		u, err := url.Parse(v.Addr)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return c, fmt.Errorf("vault.addr %q must be an http(s) URL", v.Addr)
		}
		if v.Role == "" {
			return c, errors.New("vault.role is required")
		}
		if (v.RoleID == "" && v.RoleIDFile == "") || (v.SecretID == "" && v.SecretIDFile == "") {
			return c, errors.New("vault requires role_id/secret_id or role_id_file/secret_id_file")
		}
		c.Vault = VaultCertificateConfig{
			Addr:         v.Addr,
			Namespace:    v.Namespace,
			Mount:        v.Mount,
			Role:         v.Role,
			AuthMount:    v.AuthMount,
			RoleID:       v.RoleID,
			RoleIDFile:   v.RoleIDFile,
			SecretID:     v.SecretID,
			SecretIDFile: v.SecretIDFile,
			CACertFile:   v.CACertFile,
		}
		if c.Vault.Mount == "" {
			c.Vault.Mount = "ssh"
		}
		if c.Vault.AuthMount == "" {
			c.Vault.AuthMount = "approle"
		}
	}
	return c, nil
}

// or returns the pointed-to value when p is non-nil, otherwise fallback.
func or[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

// parseSchedule validates a robfig/cron v3 expression, rejecting schedules
// that never fire.
func parseSchedule(raw string) error {
	parsed, err := cron.ParseStandard(raw)
	if err != nil {
		return fmt.Errorf("invalid schedule %q: %w", raw, err)
	}
	if parsed.Next(time.Now()).IsZero() {
		return fmt.Errorf("schedule %q has no upcoming occurrence", raw)
	}
	return nil
}

// validate checks the server configuration and applies defaults.
func (s *ServerConfig) validate() error {
	if s.ListenAddr == "" {
		s.ListenAddr = ":8080"
	}
	if err := validateLogLevel("server", "log_level", &s.LogLevel, "info"); err != nil {
		return err
	}
	if err := validateLogLevel("server", "river_logs.level", &s.RiverLogs.Level, "warn"); err != nil {
		return err
	}
	if err := validateLogLevel("server", "database_logs.level", &s.DatabaseLogs.Level, "warn"); err != nil {
		return err
	}
	if strings.TrimSpace(s.Schedule) == "" {
		s.Schedule = "@every 15m"
	}
	if err := parseSchedule(s.Schedule); err != nil {
		return fmt.Errorf("server: schedule: %w", err)
	}
	if strings.TrimSpace(s.Database.DSN) == "" {
		return errors.New("server: database.dsn is required")
	}
	if s.Workers <= 0 {
		s.Workers = 1
	}
	if err := validateRetention("server", &s.Retention); err != nil {
		return err
	}
	if err := validateHostCleanup("server", &s.HostCleanup); err != nil {
		return err
	}
	if (s.TLS.CertFile == "") != (s.TLS.KeyFile == "") {
		return errors.New("server: tls.cert_file and tls.key_file must be set together")
	}
	return nil
}

// validateLogLevel applies the default and checks the level against the
// values accepted by common/logging. "warning" is accepted as an alias for
// "warn" and normalized to it.
func validateLogLevel(where, field string, level *string, def string) error {
	if *level == "" {
		*level = def
	}
	switch *level {
	case "debug", "info", "warn", "error":
	case "warning":
		*level = "warn"
	default:
		return fmt.Errorf("%s: %s must be one of debug, info, warn, error (got %q)", where, field, *level)
	}
	return nil
}

// validateRetention rejects negative limits and gives an enabled policy a
// default maintenance interval.
func validateRetention(where string, r *RetentionConfig) error {
	if r.Interval < 0 {
		return fmt.Errorf("%s: retention.interval must not be negative", where)
	}
	if r.MaxAge < 0 {
		return fmt.Errorf("%s: retention.max_age must not be negative", where)
	}
	if r.MaxCount < 0 {
		return fmt.Errorf("%s: retention.max_count must not be negative", where)
	}
	if r.Enabled() && r.Interval == 0 {
		r.Interval = time.Hour
	}
	return nil
}

// validateHostCleanup rejects negative delays and gives an enabled policy a
// default maintenance interval.
func validateHostCleanup(where string, h *HostCleanupConfig) error {
	if h.Interval < 0 {
		return fmt.Errorf("%s: host_cleanup.interval must not be negative", where)
	}
	if h.Delay < 0 {
		return fmt.Errorf("%s: host_cleanup.delay must not be negative", where)
	}
	if h.Enabled() && h.Interval == 0 {
		h.Interval = time.Hour
	}
	return nil
}

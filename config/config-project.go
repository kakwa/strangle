package cfg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	// Vars are template variables available in the project's strangle.yml
	// (working_dir, playbook, inventory and schedule) in addition to the
	// built-in Name and Branch variables.
	Vars map[string]string `yaml:"vars,omitempty"`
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

func readProject(path string) (ProjectInventory, error) {
	var project ProjectInventory
	if err := readYAML(path, &project); err != nil {
		return ProjectInventory{}, err
	}
	if len(project.Projects) == 0 {
		return ProjectInventory{}, fmt.Errorf("project %q: projects is required (non-empty list)", path)
	}
	return project, nil
}

// normalizeProjectSpecs checks the fields every loader needs. Path and policy
// validation are done only by Load.
func normalizeProjectSpecs(project *ProjectInventory) error {
	seen := map[string]struct{}{}
	for i := range project.Projects {
		spec := &project.Projects[i]
		if spec.Name == "" {
			return errors.New("project: every project needs a name")
		}
		if _, dup := seen[spec.Name]; dup {
			return fmt.Errorf("project: duplicate project name %q", spec.Name)
		}
		seen[spec.Name] = struct{}{}
		if err := validateProjectVars(spec); err != nil {
			return err
		}
	}
	return nil
}

// validateProjectVars checks the vars of one project.yml entry. Keys are
// referenced as template variables ({{ .key }}) in the project's
// strangle.yml, so they must be referenceable identifiers and must not
// shadow the built-in Name and Branch variables.
func validateProjectVars(spec *ProjectSpec) error {
	for k := range spec.Vars {
		if k == "Name" || k == "Branch" {
			return fmt.Errorf("project: project %q: vars key %q is reserved (Name and Branch are built-in)", spec.Name, k)
		}
		if !validPlaybookName(k) {
			return fmt.Errorf("project: project %q: invalid vars key %q (use letters, digits, '.', '_' or '-')", spec.Name, k)
		}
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
	project, err := readProject(projectPath)
	if err != nil {
		return Config{}, err
	}
	if err := normalizeProjectSpecs(&project); err != nil {
		return Config{}, err
	}

	// Relative project paths resolve against the project file's directory
	// (not the working directory), so a project.yml can be placed next to
	// the projects it lists.
	projectDir := filepath.Dir(projectPath)
	cfg.Projects = make([]ProjectConfig, 0, len(project.Projects))
	for i := range project.Projects {
		spec := &project.Projects[i]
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
			p = filepath.Join(projectDir, p)
		}
		path, err := filepath.Abs(p)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", label, err)
		}
		spec.Path = path
		keys, err := resolveSSHKeys(spec.SSHKeys, projectDir, label)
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
				Vars:        spec.Vars,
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

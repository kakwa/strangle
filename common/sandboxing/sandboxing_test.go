package sandboxing

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kakwa/strangle/config"
)

const (
	helperManifestEnv  = "STRANGLE_SANDBOX_TEST_MANIFEST"
	helperProjectEnv   = "STRANGLE_SANDBOX_TEST_COLLECTION"
	helperNeighborEnv  = "STRANGLE_SANDBOX_TEST_NEIGHBOR"
	helperScratchEnv   = "STRANGLE_SANDBOX_TEST_SCRATCH"
	helperAllowedEnv   = "STRANGLE_SANDBOX_TEST_EXEC_ALLOWED"
	helperForbiddenEnv = "STRANGLE_SANDBOX_TEST_EXEC_FORBIDDEN"
)

// TestSandboxHelperProcess is run as a child process by TestLandlockIsolation.
// Applying Landlock is irreversible, so the checks live in a subprocess.
func TestSandboxHelperProcess(t *testing.T) {
	manifestPath := os.Getenv(helperManifestEnv)
	if manifestPath == "" {
		return
	}
	m, err := ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(m); err != nil {
		t.Fatal(err)
	}

	project := os.Getenv(helperProjectEnv)
	neighbor := os.Getenv(helperNeighborEnv)
	scratch := os.Getenv(helperScratchEnv)

	if _, err := os.ReadFile(filepath.Join(project, "own.txt")); err != nil {
		fmt.Println("cannot read own project:", err)
		return
	}
	if _, err := os.ReadFile(neighbor); err == nil {
		fmt.Println("can read another project's secret")
		return
	}
	if err := os.WriteFile(filepath.Join(project, "new.txt"), []byte("x"), 0o600); err == nil {
		fmt.Println("can write to the project")
		return
	}
	if err := os.WriteFile(filepath.Join(scratch, "new.txt"), []byte("x"), 0o600); err != nil {
		fmt.Println("cannot write to scratch:", err)
		return
	}
	// Execution: an allow-listed binary must run (its exit status may be
	// non-zero, but it must not be denied), and a binary outside the allow
	// list must be denied by Landlock.
	if allowed := os.Getenv(helperAllowedEnv); allowed != "" {
		cmd := exec.Command(allowed)
		cmd.Stdin = strings.NewReader("") // do not let exec open /dev/null
		if err := cmd.Run(); err != nil && isPermissionDenied(err) {
			fmt.Println("allowed binary denied:", err)
			return
		}
	}
	if forbidden := os.Getenv(helperForbiddenEnv); forbidden != "" {
		cmd := exec.Command(forbidden)
		cmd.Stdin = strings.NewReader("")
		if err := cmd.Run(); !isPermissionDenied(err) {
			fmt.Println("non-allow-listed binary executable:", err)
			return
		}
	}
	fmt.Println("ok")
	// Avoid the test harness's PASS line; the parent compares exact output.
	os.Exit(0)
}

// isPermissionDenied reports whether err carries a kernel access denial.
// Landlock denials surface as EACCES ("permission denied"); older kernels or
// other LSMs may report EPERM ("operation not permitted").
func isPermissionDenied(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "permission denied") || strings.Contains(msg, "operation not permitted")
}

func TestLandlockIsolation(t *testing.T) {
	if !KernelSupported() {
		t.Skip("kernel does not support Landlock")
	}
	root := t.TempDir()
	project := filepath.Join(root, "project")
	neighborDir := filepath.Join(root, "neighbor")
	scratch := filepath.Join(root, "scratch")
	for _, dir := range []string{project, neighborDir, scratch} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	neighbor := filepath.Join(neighborDir, "secret.txt")
	for path, data := range map[string]string{
		filepath.Join(project, "own.txt"): "mine",
		neighbor:                          "theirs",
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	server := filepath.Join(root, "server.yml")
	collCfg := filepath.Join(root, "project.yml")
	for _, p := range []string{server, collCfg} {
		if err := os.WriteFile(p, []byte(""), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifests, err := Build(cfg.SandboxConfig{Enabled: true}, []cfg.ProjectConfig{{
		Name: "test", Path: project, WorkingDir: project,
	}}, server, collCfg, "")
	if err != nil {
		t.Fatal(err)
	}
	m := manifests["test"]
	m.Rules = append(m.Rules, Rule{Path: scratch, Mode: ModeRW, Kind: KindDir, Refer: true, ResolveUnix: true})
	mPath := filepath.Join(root, "manifest.json")
	if err := m.WriteFile(mPath); err != nil {
		t.Fatal(err)
	}

	// Pick an allow-listed binary (first existing exec rule) and a binary
	// that exists but is not allow-listed (for the exec-denied check).
	allowed, forbidden := "", ""
	for _, r := range m.Rules {
		if r.Mode == ModeExec {
			if _, err := os.Stat(r.Path); err == nil {
				allowed = r.Path
				break
			}
		}
	}
	allowSet := map[string]bool{}
	for _, r := range m.Rules {
		if r.Mode == ModeExec {
			allowSet[r.Path] = true
			if resolved, err := filepath.EvalSymlinks(r.Path); err == nil {
				allowSet[resolved] = true
			}
		}
	}
	for _, c := range []string{"/usr/bin/ls", "/bin/ls", "/usr/bin/find", "/bin/find"} {
		if _, err := os.Stat(c); err != nil {
			continue
		}
		resolved := c
		if r, err := filepath.EvalSymlinks(c); err == nil {
			resolved = r
		}
		if !allowSet[c] && !allowSet[resolved] {
			forbidden = c
			break
		}
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestSandboxHelperProcess$")
	cmd.Env = append(os.Environ(),
		helperManifestEnv+"="+mPath,
		helperProjectEnv+"="+project,
		helperNeighborEnv+"="+neighbor,
		helperScratchEnv+"="+scratch,
		helperAllowedEnv+"="+allowed,
		helperForbiddenEnv+"="+forbidden,
	)
	// Only the helper's stdout carries the verdict: it prints exactly one of
	// the "cannot ..."/"can ..."/"ok" lines above. Under -cover the re-run
	// test binary also tries to emit coverage files to GOCOVERDIR on exit,
	// which Landlock rightly denies; that noise goes to stderr and must not
	// affect the comparison.
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("sandbox helper failed: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
}

func TestBuildAllowsCertificateSecretsReadOnly(t *testing.T) {
	root := t.TempDir()
	secrets := filepath.Join(root, "secrets")
	if err := os.MkdirAll(secrets, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"key":      filepath.Join(secrets, "id_ed25519"),
		"ca":       filepath.Join(secrets, "ssh_ca_key"),
		"role":     filepath.Join(secrets, "role_id"),
		"secret":   filepath.Join(secrets, "secret_id"),
		"vault-ca": filepath.Join(secrets, "vault-ca.pem"),
	}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	project := cfg.ProjectConfig{
		Name: "home", Path: filepath.Join(root, "project"), WorkingDir: filepath.Join(root, "project"),
		Playbooks: []cfg.PlaybookConfig{{
			Name: "site",
			Options: cfg.PlaybookOptions{SSH: cfg.SSHConfig{
				Enabled:        true,
				PrivateKeyFile: paths["key"],
				Certificate: &cfg.CertificateConfig{
					Backend:  cfg.CertificateVault,
					Internal: cfg.InternalCAConfig{CAKeyFile: paths["ca"]},
					Vault: cfg.VaultCertificateConfig{
						CACertFile:   paths["vault-ca"],
						RoleIDFile:   paths["role"],
						SecretIDFile: paths["secret"],
					},
				},
			}},
		}},
	}
	manifests, err := Build(cfg.SandboxConfig{Enabled: true}, []cfg.ProjectConfig{project},
		filepath.Join(root, "server.yml"), filepath.Join(root, "project.yml"), "")
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]string{}
	for _, r := range manifests["home"].Rules {
		modes[r.Path] = r.Mode
	}
	for _, p := range paths {
		if modes[p] != ModeRO {
			t.Errorf("rule for %q = %q, want %q", p, modes[p], ModeRO)
		}
	}
}

func TestBuildKeepsProjectsReadOnly(t *testing.T) {
	root := t.TempDir()
	collDir := filepath.Join(root, "project")
	if err := os.MkdirAll(collDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(collDir, "site.auto.json")
	project := cfg.ProjectConfig{
		Name: "home", Path: collDir, WorkingDir: collDir,
		Playbooks: []cfg.PlaybookConfig{{
			Name: "site",
			Options: cfg.PlaybookOptions{SSH: cfg.SSHConfig{
				Enabled: true,
			}},
		}},
	}
	manifests, err := Build(cfg.SandboxConfig{
		Enabled:  true,
		Writable: []string{collDir},
	}, []cfg.ProjectConfig{project}, filepath.Join(root, "server.yml"), filepath.Join(root, "project.yml"), "")
	if err != nil {
		t.Fatal(err)
	}
	m := manifests["home"]

	if _, err := os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatalf("legacy host-key file exists or stat failed: %v", err)
	}
	for _, r := range m.Rules {
		if r.Path == collDir {
			if r.Mode != ModeRO {
				t.Errorf("project rule mode = %q, want %q", r.Mode, ModeRO)
			}
			continue
		}
		if r.Mode == ModeRW && strings.HasPrefix(r.Path, collDir+string(filepath.Separator)) {
			t.Errorf("unexpected writable path inside project: %q", r.Path)
		}
	}
}

func TestBuildAllowsSQLiteDatabase(t *testing.T) {
	root := t.TempDir()
	dbDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbFile := filepath.Join(dbDir, "strangle.db")
	if err := os.WriteFile(dbFile, []byte("sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	project := cfg.ProjectConfig{
		Name: "home", Path: filepath.Join(root, "project"), WorkingDir: filepath.Join(root, "project"),
	}
	build := func(dsn string) map[string]Rule {
		manifests, err := Build(cfg.SandboxConfig{Enabled: true}, []cfg.ProjectConfig{project},
			filepath.Join(root, "server.yml"), filepath.Join(root, "project.yml"), dsn)
		if err != nil {
			t.Fatalf("dsn %q: %v", dsn, err)
		}
		rules := map[string]Rule{}
		for _, r := range manifests["home"].Rules {
			rules[r.Path] = r
		}
		return rules
	}
	// Every shape the store opens must yield read/write rules for the file
	// and its directory (the journal and WAL files live there).
	for _, dsn := range []string{
		dbFile,
		"file:" + dbFile,
		"file:" + dbFile + "?_pragma=foreign_keys(1)",
		"file:" + dbFile + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate",
		"sqlite://" + dbFile,
		"sqlite3://" + dbFile,
	} {
		rules := build(dsn)
		file, ok := rules[dbFile]
		if !ok || file.Mode != ModeRW || file.Kind != KindFile {
			t.Errorf("dsn %q: rule for db file = %+v (present: %t), want rw file", dsn, file, ok)
		}
		dir, ok := rules[dbDir]
		if !ok || dir.Mode != ModeRW || dir.Kind != KindDir {
			t.Errorf("dsn %q: rule for db dir = %+v (present: %t), want rw dir", dsn, dir, ok)
		}
	}
	// A relative path resolves against the process working directory, the
	// same one the worker inherits.
	t.Chdir(root)
	rules := build("data/strangle.db")
	if file := rules[dbFile]; file.Mode != ModeRW || file.Kind != KindFile {
		t.Errorf("relative dsn: rule for db file = %+v, want rw file", file)
	}
	// A database that does not exist yet still gets rules, marked
	// ignore-missing so a worker can apply the sandbox before the file is
	// created and rely on the directory rule to create it.
	missing := filepath.Join(dbDir, "fresh.db")
	rules = build(missing)
	file := rules[missing]
	if file.Mode != ModeRW || !file.IgnoreMissing {
		t.Errorf("missing db file: rule = %+v, want rw ignore-missing", file)
	}
	if dir := rules[dbDir]; dir.Mode != ModeRW || !dir.IgnoreMissing {
		t.Errorf("missing db dir: rule = %+v, want rw ignore-missing", dir)
	}
	// A PostgreSQL DSN addresses a server, not a file: no database rules.
	rules = build("postgres://user:pass@localhost:5432/strangle")
	for _, p := range []string{dbFile, dbDir} {
		if r := rules[p]; r.Mode != "" {
			t.Errorf("postgres dsn: unexpected rule for %q: %+v", p, r)
		}
	}
}

func TestBuildEtcAllow(t *testing.T) {
	projectDir := t.TempDir()
	project := cfg.ProjectConfig{
		Name: "home", Path: projectDir, WorkingDir: projectDir,
	}
	manifests, err := Build(cfg.SandboxConfig{
		Enabled:  true,
		EtcAllow: []string{"machine-id", "/etc/ssl/certs"},
	}, []cfg.ProjectConfig{project}, filepath.Join(t.TempDir(), "server.yml"), filepath.Join(t.TempDir(), "project.yml"), "")
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]string{}
	for _, r := range manifests["home"].Rules {
		modes[r.Path] = r.Mode
	}
	// Relative entries resolve under /etc; absolute entries pass through.
	// Neither path exists in a container, so the rules must still be
	// present (marked ignore-missing) and read-only.
	for _, p := range []string{"/etc/machine-id", "/etc/ssl/certs"} {
		if modes[p] != ModeRO {
			t.Errorf("rule for %q = %q, want %q", p, modes[p], ModeRO)
		}
	}
}

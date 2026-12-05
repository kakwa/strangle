package auth

import (
	"testing"
)

func TestParseRole(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Role
	}{
		{"machine", RoleMachine},
		{"Machine", RoleMachine},
		{"viewer", RoleViewer},
		{"Viewer", RoleViewer},
		{" USER ", RoleUser},
		{"secret-manager", RoleSecretManager},
		{" Secret-Manager ", RoleSecretManager}, // case-insensitive, whitespace trimmed
		{"admin", RoleAdmin},
		{" viewer ", RoleViewer}, // surrounding whitespace is trimmed
	} {
		got, err := ParseRole(tc.in)
		if err != nil {
			t.Errorf("ParseRole(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseRole(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{"", "root", "owner", "superuser"} {
		if _, err := ParseRole(in); err == nil {
			t.Errorf("ParseRole(%q) succeeded, want error", in)
		}
	}
}

func TestRoleRanking(t *testing.T) {
	// The full order: viewer < machine < user < secret-manager < admin.
	cases := []struct {
		role     Role
		min      Role
		atLeast  bool
	}{
		{RoleAdmin, RoleSecretManager, true},
		{RoleAdmin, RoleUser, true},
		{RoleSecretManager, RoleUser, true},
		{RoleSecretManager, RoleAdmin, false},
		{RoleUser, RoleMachine, true},
		{RoleUser, RoleViewer, true},
		{RoleMachine, RoleViewer, true},
		{RoleMachine, RoleUser, false},
		{RoleViewer, RoleMachine, false},
		{RoleViewer, RoleUser, false},
		{RoleUser, RoleAdmin, false},
		{RoleViewer, RoleViewer, true},
		{RoleMachine, RoleMachine, true},
		{"", RoleViewer, true}, // the zero role ranks at viewer level
		{"", RoleUser, false},
		{"", RoleMachine, false},
	}
	for _, tc := range cases {
		if got := tc.role.AtLeast(tc.min); got != tc.atLeast {
			t.Errorf("(%q).AtLeast(%q) = %v, want %v", tc.role, tc.min, got, tc.atLeast)
		}
	}
	if err := RoleUser.Require(RoleViewer); err != nil {
		t.Errorf("Require(viewer) for user: %v", err)
	}
	if err := RoleViewer.Require(RoleUser); err == nil {
		t.Error("Require(user) for viewer succeeded, want error")
	}
}

func TestNewRoleSettings(t *testing.T) {
	rs, err := NewRoleSettings("", nil, nil)
	if err != nil {
		t.Fatalf("NewRoleSettings() error: %v", err)
	}
	if rs.Default != RoleViewer {
		t.Errorf("default role = %q, want viewer", rs.Default)
	}
	if rs.Resolve("alice", nil) != RoleViewer {
		t.Errorf("empty settings resolve %q, want viewer", rs.Resolve("alice", nil))
	}

	rs, err = NewRoleSettings("admin", map[string]string{"bob": "user"}, map[string]string{"admins": "admin"})
	if err != nil {
		t.Fatalf("NewRoleSettings() error: %v", err)
	}
	if rs.Resolve("anyone", nil) != RoleAdmin {
		t.Errorf("default admin: resolved %q, want admin", rs.Resolve("anyone", nil))
	}
	// A configured entry below the default never downgrades.
	if got := rs.Resolve("bob", nil); got != RoleAdmin {
		t.Errorf("bob = %q, want admin (resolution never downgrades)", got)
	}

	if _, err := NewRoleSettings("superuser", nil, nil); err == nil {
		t.Error("NewRoleSettings() accepted a bad default role")
	}
	if _, err := NewRoleSettings("viewer", map[string]string{"bob": "nope"}, nil); err == nil {
		t.Error("NewRoleSettings() accepted a bad user role")
	}
	if _, err := NewRoleSettings("viewer", nil, map[string]string{"g": "nope"}); err == nil {
		t.Error("NewRoleSettings() accepted a bad group role")
	}
}

func TestRoleResolution(t *testing.T) {
	rs, err := NewRoleSettings("viewer",
		map[string]string{"alice": "admin", "bob": "user", "bot": "machine", "dana": "secret-manager"},
		map[string]string{"ops": "user", "admins": "admin", "machines": "machine"},
	)
	if err != nil {
		t.Fatalf("NewRoleSettings() error: %v", err)
	}

	// Unknown identity: the default role.
	if got := rs.Resolve("carol", nil); got != RoleViewer {
		t.Errorf("carol = %q, want viewer", got)
	}
	// A configured user entry wins over the default.
	if got := rs.Resolve("alice", nil); got != RoleAdmin {
		t.Errorf("alice = %q, want admin", got)
	}
	if got := rs.Resolve("bob", nil); got != RoleUser {
		t.Errorf("bob = %q, want user", got)
	}
	// A group entry raises an unlisted user.
	if got := rs.Resolve("dave", []string{"ops"}); got != RoleUser {
		t.Errorf("dave via ops = %q, want user", got)
	}
	// The highest of user and group entries wins.
	if got := rs.Resolve("bob", []string{"admins"}); got != RoleAdmin {
		t.Errorf("bob via admins = %q, want admin", got)
	}
	// A lower group never downgrades a higher entry.
	if got := rs.Resolve("alice", []string{"ops"}); got != RoleAdmin {
		t.Errorf("alice + ops = %q, want admin", got)
	}
	// Unknown groups are ignored.
	if got := rs.Resolve("carol", []string{"nobody"}); got != RoleViewer {
		t.Errorf("carol + nobody = %q, want viewer", got)
	}
	// A machine mapping is kept even though it ranks below the viewer
	// default: the account is a deliberate machine identity.
	if got := rs.Resolve("bot", nil); got != RoleMachine {
		t.Errorf("bot = %q, want machine", got)
	}
	// A group entry can grant the machine role.
	if got := rs.Resolve("cron", []string{"machines"}); got != RoleMachine {
		t.Errorf("cron via machines = %q, want machine", got)
	}
	// ...but never overrides a higher entry.
	if got := rs.Resolve("alice", []string{"machines"}); got != RoleAdmin {
		t.Errorf("alice + machines = %q, want admin", got)
	}
	if got := rs.Resolve("dana", nil); got != RoleSecretManager {
		t.Errorf("dana = %q, want secret-manager", got)
	}
}

// Nil settings mean authentication is on but roles are unconfigured:
// everyone is admin, as before the role feature existed.
func TestNilRoleSettingsResolveAdmin(t *testing.T) {
	var rs *RoleSettings
	if got := rs.Resolve("alice", nil); got != RoleAdmin {
		t.Errorf("nil settings resolve %q, want admin", got)
	}
}

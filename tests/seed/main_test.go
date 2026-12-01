package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
)

type datasetCounts struct {
	projects int
	hosts    int
	runs     int
	failed   int
	// grants maps username -> project -> number of projects granted.
	grants    map[string]map[string]int
	passwords map[string]bool
}

func openAndList(ctx context.Context, dsn string) (datasetCounts, error) {
	var out datasetCounts
	d, err := store.Open(ctx, dsn)
	if err != nil {
		return out, err
	}
	defer d.Close()
	hosts, err := d.ListHosts(ctx)
	if err != nil {
		return out, err
	}
	runs, err := d.ListRuns(ctx, 0)
	if err != nil {
		return out, err
	}
	projects := map[string]struct{}{}
	for _, h := range hosts {
		projects[h.Project] = struct{}{}
	}
	for _, r := range runs {
		if !r.Success {
			out.failed++
		}
	}
	out.projects, out.hosts, out.runs = len(projects), len(hosts), len(runs)

	users, err := d.Users().ListUsers(ctx)
	if err != nil {
		return out, err
	}
	out.grants, out.passwords = map[string]map[string]int{}, map[string]bool{}
	for _, u := range users {
		out.grants[u.Name] = map[string]int{}
		out.passwords[u.Name] = auth.VerifyPassword(u.Hash, u.Name)
	}
	memberships, err := d.Access().List(ctx, "")
	if err != nil {
		return out, err
	}
	for _, m := range memberships {
		out.grants[m.Username][m.Project]++
	}
	return out, nil
}

func testOptions() options {
	return options{
		DSN: "unused", Seed: 1,
		ProjectsMin: 5, ProjectsMax: 10,
		PlaybooksMin: 1, PlaybooksMax: 5,
		HostsMin: 5, HostsMax: 1000,
		RunsMin: 2, RunsMax: 5,
		FailureRate: 0.25,
	}
}

func TestPlanShapeAndDeterminism(t *testing.T) {
	o := testOptions()
	if err := o.validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	specs := plan(o)
	if got := len(specs); got < o.ProjectsMin || got > o.ProjectsMax {
		t.Fatalf("projects = %d, want between %d and %d", got, o.ProjectsMin, o.ProjectsMax)
	}
	seen := map[string]struct{}{}
	for _, coll := range specs {
		if _, dup := seen[coll.Name]; dup {
			t.Fatalf("duplicate project name %q in plan", coll.Name)
		}
		seen[coll.Name] = struct{}{}
		if len(coll.Playbooks) < o.PlaybooksMin || len(coll.Playbooks) > o.PlaybooksMax {
			t.Errorf("%s playbooks = %d, want [%d,%d]", coll.Name, len(coll.Playbooks), o.PlaybooksMin, o.PlaybooksMax)
		}
		if len(coll.Hosts) < o.HostsMin || len(coll.Hosts) > o.HostsMax {
			t.Errorf("%s hosts = %d, want [%d,%d]", coll.Name, len(coll.Hosts), o.HostsMin, o.HostsMax)
		}
	}
	if got := len(specs[0].Hosts); got != o.HostsMin {
		t.Errorf("smallest project hosts = %d, want %d", got, o.HostsMin)
	}
	if got := len(specs[len(specs)-1].Hosts); got != o.HostsMax {
		t.Errorf("largest project hosts = %d, want %d", got, o.HostsMax)
	}
	if again := plan(o); !reflect.DeepEqual(specs, again) {
		t.Error("plan is not reproducible with the same seed")
	}
	o2 := o
	o2.Seed++
	if other := plan(o2); reflect.DeepEqual(specs, other) {
		t.Error("different seeds produced the same plan")
	}
}

func TestSeedEmitsLoadableConfig(t *testing.T) {
	ctx := context.Background()
	o := testOptions()
	o.DSN = filepath.Join(t.TempDir(), "seed.db")
	o.ConfigDir = filepath.Join(t.TempDir(), "config")
	o.ProjectsMin, o.ProjectsMax = 2, 2
	o.PlaybooksMin, o.PlaybooksMax = 2, 2
	o.HostsMin, o.HostsMax = 5, 5
	o.RunsMin, o.RunsMax = 1, 1

	if err := seed(ctx, o); err != nil {
		t.Fatalf("seed: %v", err)
	}
	conf, err := cfg.Load(filepath.Join(o.ConfigDir, "server.yml"), filepath.Join(o.ConfigDir, "project.yml"))
	if err != nil {
		t.Fatalf("load generated config: %v", err)
	}
	if conf.Server.Database.DSN != o.DSN {
		t.Errorf("server DSN = %q, want %q", conf.Server.Database.DSN, o.DSN)
	}
	if conf.Server.Schedule != "@every 87600h" {
		t.Errorf("server schedule = %q, want the no-op schedule", conf.Server.Schedule)
	}

	specs := plan(o)
	if len(conf.Projects) != len(specs) {
		t.Fatalf("projects = %d, want %d", len(conf.Projects), len(specs))
	}
	byName := make(map[string]projectSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
	}
	for _, got := range conf.Projects {
		want, ok := byName[got.Name]
		if !ok {
			t.Errorf("unexpected project %q", got.Name)
			continue
		}
		if len(got.Playbooks) != len(want.Playbooks) {
			t.Errorf("project %q playbooks = %d, want %d", got.Name, len(got.Playbooks), len(want.Playbooks))
			continue
		}
		for i, pb := range got.Playbooks {
			if pb.Name != want.Playbooks[i].Name {
				t.Errorf("project %q playbook %d = %q, want %q", got.Name, i, pb.Name, want.Playbooks[i].Name)
			}
			if pb.Schedule != "@every 87600h" {
				t.Errorf("project %q playbook %q schedule = %q, want the no-op schedule", got.Name, pb.Name, pb.Schedule)
			}
		}
		for _, pb := range got.Playbooks {
			if _, err := os.Stat(filepath.Join(got.Path, pb.Playbook)); err != nil {
				t.Errorf("generated playbook %s/%s: %v", got.Name, pb.Playbook, err)
			}
		}
	}
}

func TestSeedPopulatesStore(t *testing.T) {
	ctx := context.Background()
	o := testOptions()
	o.DSN = filepath.Join(t.TempDir(), "seed.db")
	o.ProjectsMin, o.ProjectsMax = 5, 5
	o.PlaybooksMin, o.PlaybooksMax = 1, 1
	o.HostsMin, o.HostsMax = 5, 5
	o.RunsMin, o.RunsMax = 2, 2
	o.FailureRate = 0 // only the forced first failure should fail

	if err := seed(ctx, o); err != nil {
		t.Fatalf("seed: %v", err)
	}

	data, err := openAndList(ctx, o.DSN)
	if err != nil {
		t.Fatal(err)
	}
	if data.projects != 5 || data.hosts != 25 {
		t.Errorf("dataset = %+v, want 5 projects, 25 hosts", data)
	}
	if data.runs != 10 || data.failed < 1 {
		t.Errorf("dataset = %+v, want 10 runs with at least 1 failure", data)
	}
	if data.failed >= data.runs {
		t.Errorf("dataset = %+v, want some successful runs too", data)
	}

	if len(data.grants) != 3 {
		t.Fatalf("users = %d, want 3 (%v)", len(data.grants), data.grants)
	}
	for _, name := range []string{"admin", "one", "two"} {
		if !data.passwords[name] {
			t.Errorf("user %q password is not its login", name)
		}
	}
	checkGrants := func(user string, want map[string]int) {
		t.Helper()
		if got := data.grants[user]; !reflect.DeepEqual(got, want) {
			t.Errorf("user %q grants = %v, want %v", user, got, want)
		}
	}
	checkGrants("admin", map[string]int{"c01": 1, "c02": 1, "c03": 1, "c04": 1, "c05": 1})
	checkGrants("one", map[string]int{"c01": 1})
	checkGrants("two", map[string]int{"c01": 1, "c02": 1})
}

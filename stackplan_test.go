package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"stackd/internal/docker"
	"stackd/internal/state"
)

func TestNeedsRecreate(t *testing.T) {
	tests := []struct {
		name    string
		changed []string
		want    bool
	}{
		{"nothing changed", nil, false},
		{"compose file only", []string{"stacks/app/compose.yaml"}, false},
		{"override and infisical", []string{"stacks/app/docker-compose.override.yml", "stacks/app/infisical.toml"}, false},
		{"docs", []string{"stacks/app/README.md"}, false},
		{"env file may be mounted", []string{"stacks/app/.env"}, true},
		{"readme in subdirectory", []string{"stacks/app/www/README.md"}, true},
		{"mounted config", []string{"stacks/app/config.yaml"}, true},
		{"compose and mounted config", []string{"stacks/app/compose.yaml", "stacks/app/config.yaml"}, true},
		{"compose filename in subdirectory", []string{"stacks/app/conf/compose.yaml"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := needsRecreate(tt.changed, "stacks/app"); got != tt.want {
				t.Fatalf("needsRecreate(%v)=%v want %v", tt.changed, got, tt.want)
			}
		})
	}
}

func TestBuildComposeCmdForceRecreate(t *testing.T) {
	tomlDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tomlDir, "infisical.toml"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		dir  string
		cfg  InfisicalConfig
	}{
		{"plain", t.TempDir(), InfisicalConfig{}},
		{"per-stack toml", tomlDir, InfisicalConfig{}},
		{"global token", t.TempDir(), InfisicalConfig{Token: "t", Env: "prod"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain := strings.Join(buildComposeCmd(context.Background(), tt.dir, "s", tt.cfg, false).Args, " ")
			if !strings.HasSuffix(plain, "docker compose up -d") {
				t.Fatalf("args=%q", plain)
			}
			forced := strings.Join(buildComposeCmd(context.Background(), tt.dir, "s", tt.cfg, true).Args, " ")
			if !strings.HasSuffix(forced, "docker compose up -d --force-recreate") {
				t.Fatalf("args=%q", forced)
			}
		})
	}
}

// syncFixture is a git repo with stacks "app" and "other", plus a fake docker
// binary that logs "<stack>: <args>" and fails while failFile exists.
type syncFixture struct {
	t        *testing.T
	repo     string
	log      string
	failFile string
}

func newSyncFixture(t *testing.T) *syncFixture {
	t.Helper()
	for _, bin := range []string{"git", "sh"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not available", bin)
		}
	}
	root := t.TempDir()
	f := &syncFixture{t: t, repo: filepath.Join(root, "repo"), log: filepath.Join(root, "log"), failFile: filepath.Join(root, "fail")}
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$(basename \"$PWD\"): $*\" >> '" + f.log + "'\n[ ! -e '" + f.failFile + "' ]\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.MkdirAll(f.repo, 0755); err != nil {
		t.Fatal(err)
	}
	f.git("init", "-q")
	return f
}

func (f *syncFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.repo, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *syncFixture) commit(files map[string]string) string {
	f.t.Helper()
	for name, content := range files {
		p := filepath.Join(f.repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			f.t.Fatal(err)
		}
	}
	f.git("add", "-A")
	f.git("commit", "-q", "-m", "c")
	return f.git("rev-parse", "HEAD")
}

// sync runs a stacks sync and returns the docker invocations it made.
func (f *syncFixture) sync(from, to string) []string {
	f.t.Helper()
	_ = os.Remove(f.log)
	runStacksSync(context.Background(), f.repo, filepath.Join(f.repo, "stacks"), "r", from, to,
		state.New(), docker.NewHolder(nil), InfisicalConfig{}, nil)
	out, err := os.ReadFile(f.log)
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

func (f *syncFixture) expect(from, to string, want ...string) {
	f.t.Helper()
	if got := f.sync(from, to); !slices.Equal(got, want) {
		f.t.Fatalf("docker calls=%q want %q", got, want)
	}
}

const (
	appUp         = "app: compose up -d"
	appRecreate   = "app: compose up -d --force-recreate"
	otherUp       = "other: compose up -d"
	otherRecreate = "other: compose up -d --force-recreate"
)

func TestRunStacksSyncRecreatesOnlyChangedStacks(t *testing.T) {
	f := newSyncFixture(t)
	a := f.commit(map[string]string{
		"stacks/app/compose.yaml": "1", "stacks/app/config.yaml": "1",
		"stacks/other/compose.yaml": "1", "stacks/other/config.yaml": "1",
	})
	f.expect("", a, appUp, otherUp) // fresh clone: changes unknown

	b := f.commit(map[string]string{"stacks/app/config.yaml": "2"})
	f.expect(a, b, appRecreate, otherUp)
	f.expect("", b, appUp, otherUp) // restart at the same commit must not recreate

	c := f.commit(map[string]string{"stacks/other/compose.yaml": "2"})
	f.expect(b, c, appUp, otherUp)

	f.git("mv", "stacks/other/config.yaml", "stacks/app/moved.yaml")
	d := f.commit(nil)
	f.expect(c, d, appRecreate, otherRecreate)
}

func TestRunStacksSyncRetriesRecreateAfterFailure(t *testing.T) {
	f := newSyncFixture(t)
	a := f.commit(map[string]string{"stacks/app/compose.yaml": "1", "stacks/app/config.yaml": "1"})
	b := f.commit(map[string]string{"stacks/app/config.yaml": "2"})

	c := f.commit(map[string]string{"stacks/app/config.yaml": "1"}) // reverts b

	if err := os.WriteFile(f.failFile, nil, 0644); err != nil {
		t.Fatal(err)
	}
	f.expect(a, b, appRecreate) // no recorded commit yet: falls back to a

	if err := os.Remove(f.failFile); err != nil {
		t.Fatal(err)
	}
	// Net diff a..c is empty, but the failed apply may have started b's config.
	f.expect(b, c, appRecreate)
	f.expect(c, c, appUp)
}

func TestRunStacksSyncRecreatesWhenBaselineIsMissing(t *testing.T) {
	f := newSyncFixture(t)
	a := f.commit(map[string]string{"stacks/app/compose.yaml": "1"})
	f.expect(strings.Repeat("1", 40), a, appRecreate)
	f.expect(a, a, appUp)
}

func TestRunStacksSyncSymlinkedStacksDir(t *testing.T) {
	f := newSyncFixture(t)
	if err := os.Symlink(filepath.Join("hosts", "a"), filepath.Join(f.repo, "stacks")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	a := f.commit(map[string]string{"hosts/a/app/compose.yaml": "1", "hosts/a/app/config.yaml": "1"})
	b := f.commit(map[string]string{"hosts/a/app/config.yaml": "2"})
	f.expect("", a, appUp)
	f.expect(a, b, appRecreate)
}

func TestRunStacksSyncKeepsBaselineWhenInterrupted(t *testing.T) {
	f := newSyncFixture(t)
	a := f.commit(map[string]string{"stacks/app/compose.yaml": "1", "stacks/app/config.yaml": "1"})
	b := f.commit(map[string]string{"stacks/app/config.yaml": "2"})
	// Planned but never applied, then restarted with the clone already at b.
	planStack(context.Background(), f.repo, filepath.Join(f.repo, "stacks", "app"), a, b)
	f.expect(b, b, appRecreate)
}

func TestPostponedPlanIsNotRecorded(t *testing.T) {
	f := newSyncFixture(t)
	a := f.commit(map[string]string{"stacks/app/compose.yaml": "1"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // git cannot run, which must not be mistaken for a missing commit
	plan := planStack(ctx, f.repo, filepath.Join(f.repo, "stacks", "app"), a, a)
	if !plan.postponed || plan.recreate {
		t.Fatalf("plan=%+v", plan)
	}
	if applyPlan(context.Background(), plan, f.repo, a, "r", state.New(), docker.NewHolder(nil), InfisicalConfig{}, nil) {
		t.Fatal("postponed stack reported as complete")
	}
	if refs := f.git("for-each-ref", "refs/stackd"); refs != "" {
		t.Fatalf("postponed stack was recorded: %s", refs)
	}
}

func TestDeclaredProjectName(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"none", map[string]string{"compose.yaml": "services:\n  a:\n    name: x\n"}, ""},
		{"compose", map[string]string{"compose.yaml": "name: \"infra\"\nservices: {}\n"}, "infra"},
		{"env wins", map[string]string{"compose.yaml": "name: infra\n", ".env": "A=1\nCOMPOSE_PROJECT_NAME=core\n"}, "core"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for n, c := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if got := declaredProjectName(dir); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

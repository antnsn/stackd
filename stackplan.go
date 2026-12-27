package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"stackd/internal/compose"
	"stackd/internal/docker"
	"stackd/internal/git"
	"stackd/internal/state"
)

const gitQueryTimeout = 10 * time.Second

// ignoredFiles never require --force-recreate: `docker compose up -d` already
// detects changes to the first group by itself, and the rest is documentation
// and repo metadata.
var ignoredFiles = func() map[string]bool {
	m := map[string]bool{
		"infisical.toml": true,
		"README.md":      true, "LICENSE": true, ".gitignore": true, ".gitattributes": true,
	}
	for _, name := range compose.Candidates {
		ext := path.Ext(name)
		m[name] = true
		m[strings.TrimSuffix(name, ext)+".override"+ext] = true
	}
	return m
}()

// stackPlan describes how one stack should be applied at a given commit.
type stackPlan struct {
	name     string
	dir      string   // absolute stack directory
	rel      string   // slash-separated path relative to the repo root; "" if not tracked in the repo
	changed  []string // files changed since the last successful apply, relative to the repo root
	recreate bool     // containers must be recreated even if compose sees no change
	// postponed means it could not be determined whether to recreate, or whether
	// that is safe. Nothing is recorded, so a later sync evaluates it again.
	postponed bool
}

// needsRecreate reports whether any changed file is one compose would not
// notice (e.g. a bind-mounted config file).
func needsRecreate(changed []string, stackRel string) bool {
	for _, f := range changed {
		if path.Dir(f) != stackRel || !ignoredFiles[path.Base(f)] {
			return true
		}
	}
	return false
}

// repoRelPath returns dir relative to repoDir with symlinks resolved, because
// git tracks files under their real path. It returns "" for a dir outside the repo.
func repoRelPath(repoDir, dir string) (string, error) {
	realRepo, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRepo, realDir)
	if err != nil {
		return "", err
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", nil
	}
	return rel, nil
}

// planStack compares headSHA with the commit the stack was last successfully
// applied at. fallbackSHA is used when no such commit is recorded; if that is
// empty too (fresh clone), the changes are unknown and no recreate is forced.
func planStack(ctx context.Context, repoDir, stackDir, fallbackSHA, headSHA string) stackPlan {
	plan := stackPlan{name: filepath.Base(stackDir), dir: stackDir}
	rel, err := repoRelPath(repoDir, stackDir)
	if err != nil || rel == "" {
		slog.Warn("stack is not inside the repo, config changes will not be detected", "stack", plan.name, "err", err)
		return plan
	}
	plan.rel = rel

	ctx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
	defer cancel()

	base, err := git.AppliedSHA(ctx, repoDir, rel)
	recorded := base != ""
	if err == nil && !recorded {
		base = fallbackSHA
	}
	if err == nil && base != "" && git.CommitMissing(ctx, repoDir, base) {
		// Force-pushed away, so we cannot tell what changed. Stale config is
		// worse than a restart.
		slog.Warn("last applied commit is gone, recreating stack", "stack", plan.name, "sha", base)
		plan.recreate = true
		return plan
	}
	if err == nil && base != "" && !recorded {
		// Record the baseline before anything is applied, so an interrupted sync
		// still compares from here after a restart.
		err = git.SetAppliedSHA(ctx, repoDir, rel, base)
	}
	if err == nil && base != "" && base != headSHA {
		plan.changed, err = git.ChangedFiles(ctx, repoDir, base, headSHA, rel)
	}
	var pending bool
	if err == nil {
		pending, err = git.RecreatePending(ctx, repoDir, rel)
	}
	if err != nil {
		slog.Warn("cannot determine stack changes, will retry", "stack", plan.name, "err", err)
		plan.postponed = true
		return plan
	}
	plan.recreate = pending || needsRecreate(plan.changed, rel)
	return plan
}

// skippedSelfRecreate remembers stacks whose recreate was skipped because stackd
// runs in them (key: stack dir), so the warning repeats until stackd is restarted.
var skippedSelfRecreate sync.Map

var (
	composeNameRe    = regexp.MustCompile(`(?m)^name:[ \t]*["']?([a-z0-9][a-z0-9_-]*)`)
	envProjectNameRe = regexp.MustCompile(`(?m)^COMPOSE_PROJECT_NAME=["']?([a-z0-9][a-z0-9_-]*)`)
)

// declaredProjectName returns the project name set explicitly in the stack's
// .env or compose file (in compose's order of precedence), or "".
func declaredProjectName(stackDir string) string {
	if data, err := os.ReadFile(filepath.Join(stackDir, ".env")); err == nil {
		if m := envProjectNameRe.FindSubmatch(data); m != nil {
			return string(m[1])
		}
	}
	for _, name := range compose.Candidates {
		data, err := os.ReadFile(filepath.Join(stackDir, name))
		if err != nil {
			continue
		}
		if m := composeNameRe.FindSubmatch(data); m != nil {
			return string(m[1])
		}
		return ""
	}
	return ""
}

// managesSelf reports whether stackd's own container belongs to the stack.
// Recreating it would kill the compose process before the replacement starts.
func managesSelf(ctx context.Context, holder *docker.ClientHolder, stackDir string) (bool, error) {
	id := docker.SelfContainerID()
	if id == "" {
		return false, nil
	}
	client := holder.Get()
	if client == nil {
		return false, errors.New("docker client unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return client.ContainerInStack(ctx, id, stackDir, declaredProjectName(stackDir))
}

// applyPlan applies a planned stack and, on success, records headSHA as its
// last applied commit. A forced recreate is marked as pending until it
// succeeds, so a half-finished one is redone even if the change is reverted. It returns
// false when the stack was postponed and must be synced again.
func applyPlan(ctx context.Context, plan stackPlan, repoDir, headSHA, repoName string, store *state.Store, holder *docker.ClientHolder, infisicalCfg InfisicalConfig, bus *state.ActivityBus) bool {
	if _, skipped := skippedSelfRecreate.Load(plan.dir); plan.recreate || skipped {
		self, err := managesSelf(ctx, holder, plan.dir)
		switch {
		case err != nil:
			slog.Warn("cannot tell whether stackd runs in this stack, postponing recreate", "repo", repoName, "stack", plan.name, "err", err)
			plan.postponed = plan.postponed || plan.recreate
			plan.recreate = false
		case self:
			slog.Warn("not recreating the stack stackd itself runs in, recreate it manually to pick up changed files", "repo", repoName, "stack", plan.name)
			skippedSelfRecreate.Store(plan.dir, struct{}{})
			plan.recreate = false
		}
	}
	if len(plan.changed) > 0 {
		slog.Info("stack has changes", "repo", repoName, "stack", plan.name, "sha", headSHA, "files", plan.changed, "forceRecreate", plan.recreate)
	}
	track := plan.rel != "" && headSHA != "" && !plan.postponed
	record := func(what string, fn func(context.Context) error) {
		refCtx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
		defer cancel()
		if err := fn(refCtx); err != nil {
			slog.Warn("failed to record "+what, "repo", repoName, "stack", plan.name, "err", err)
		}
	}
	if track && plan.recreate {
		record("pending recreate", func(c context.Context) error {
			return git.SetRecreatePending(c, repoDir, plan.rel, headSHA)
		})
	}
	if err := applyStack(ctx, plan.dir, plan.name, repoName, store, holder, infisicalCfg, bus, plan.recreate); err != nil {
		return !plan.postponed // already logged and recorded by applyStack
	}
	if !track {
		return !plan.postponed
	}
	record("applied commit", func(c context.Context) error {
		if err := git.SetAppliedSHA(c, repoDir, plan.rel, headSHA); err != nil {
			return err
		}
		return git.ClearRecreatePending(c, repoDir, plan.rel)
	})
	return true
}

// discoverStacks returns the directories under stacksDir that contain a
// compose file.
func discoverStacks(stacksDir, repoName string) ([]string, error) {
	entries, err := os.ReadDir(stacksDir)
	if err != nil {
		return nil, fmt.Errorf("read stacks dir: %w", err)
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(stacksDir, entry.Name())
		found := false
		for _, candidate := range compose.Candidates {
			if _, err := os.Stat(filepath.Join(dir, candidate)); err == nil {
				found = true
				break
			}
		}
		if !found {
			slog.Warn("no compose file found, skipping stack", "stack", entry.Name(), "repo", repoName)
			continue
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// runStacksSync applies every stack in stacksDir at commit toSHA, after logging
// which commits the sync moved between and which stacks have changes. It returns
// false when a stack was postponed and the sync must be repeated.
func runStacksSync(ctx context.Context, repoDir, stacksDir, repoName, fromSHA, toSHA string, store *state.Store, holder *docker.ClientHolder, infisicalCfg InfisicalConfig, bus *state.ActivityBus) bool {
	dirs, err := discoverStacks(stacksDir, repoName)
	if err != nil {
		slog.Error("failed to read stacks dir", "repo", repoName, "dir", stacksDir, "err", err)
		return true
	}
	plans := make([]stackPlan, 0, len(dirs))
	changed, recreated := []string{}, []string{}
	for _, dir := range dirs {
		plan := planStack(ctx, repoDir, dir, fromSHA, toSHA)
		plans = append(plans, plan)
		if len(plan.changed) > 0 {
			changed = append(changed, plan.name)
		}
		if plan.recreate {
			recreated = append(recreated, plan.name)
		}
	}
	slog.Info("repo synced", "repo", repoName, "from", fromSHA, "to", toSHA,
		"stacks", len(plans), "changedStacks", changed, "forceRecreate", recreated)
	complete := true
	for _, plan := range plans {
		if !applyPlan(ctx, plan, repoDir, toSHA, repoName, store, holder, infisicalCfg, bus) {
			complete = false
		}
	}
	return complete
}

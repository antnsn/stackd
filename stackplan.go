package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"time"

	"stackd/internal/compose"
	"stackd/internal/docker"
	"stackd/internal/git"
	"stackd/internal/state"
)

const gitQueryTimeout = 10 * time.Second

// composeHandledFiles are files whose changes `docker compose up -d` already
// detects by itself, so they never require --force-recreate.
var composeHandledFiles = func() map[string]bool {
	m := map[string]bool{"infisical.toml": true}
	for _, name := range compose.Candidates {
		ext := path.Ext(name)
		m[name] = true
		m[name[:len(name)-len(ext)]+".override"+ext] = true
	}
	return m
}()

// stackPlan describes how one stack should be applied at a given commit.
type stackPlan struct {
	name     string
	dir      string   // absolute stack directory
	rel      string   // slash-separated path relative to the repo root
	changed  []string // files changed since the last successful apply, relative to the repo root
	recreate bool     // a changed file is invisible to compose, so containers must be recreated
	// diffFailed is set when the changes could not be determined. The recorded
	// commit is then left alone so the next sync compares from it again.
	diffFailed bool
}

// needsRecreate reports whether any changed file is one compose would not
// notice (e.g. a bind-mounted config file).
func needsRecreate(changed []string, stackRel string) bool {
	for _, f := range changed {
		if path.Dir(f) != stackRel || !composeHandledFiles[path.Base(f)] {
			return true
		}
	}
	return false
}

// planStack compares headSHA with the commit the stack was last successfully
// applied at. fallbackSHA is used when no such commit is recorded; if that is
// empty too (fresh clone), the changes are unknown and no recreate is forced.
func planStack(ctx context.Context, repoDir, stackDir, fallbackSHA, headSHA string) stackPlan {
	plan := stackPlan{name: filepath.Base(stackDir), dir: stackDir}
	rel, err := filepath.Rel(repoDir, stackDir)
	if err != nil {
		slog.Warn("cannot determine stack changes", "stack", plan.name, "err", err)
		plan.diffFailed = true
		return plan
	}
	plan.rel = filepath.ToSlash(rel)

	ctx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
	defer cancel()

	base, err := git.AppliedSHA(ctx, repoDir, plan.rel)
	if err == nil && base == "" && fallbackSHA != "" {
		base = fallbackSHA
		// Record the baseline before applying: if the apply fails, the next
		// sync must still compare from here, not from the commit that failed.
		err = git.SetAppliedSHA(ctx, repoDir, plan.rel, base)
	}
	if err == nil && base != "" && base != headSHA {
		plan.changed, err = git.ChangedFiles(ctx, repoDir, base, headSHA, plan.rel)
	}
	if err != nil {
		slog.Warn("cannot determine stack changes", "stack", plan.name, "err", err)
		plan.diffFailed = true
		return plan
	}
	plan.recreate = needsRecreate(plan.changed, plan.rel)
	return plan
}

// applyPlan applies a planned stack and, on success, records headSHA as its
// last applied commit.
func applyPlan(ctx context.Context, plan stackPlan, repoDir, headSHA, repoName string, store *state.Store, holder *docker.ClientHolder, infisicalCfg InfisicalConfig, bus *state.ActivityBus) {
	if len(plan.changed) > 0 {
		slog.Info("stack has changes", "repo", repoName, "stack", plan.name, "sha", headSHA, "files", plan.changed, "forceRecreate", plan.recreate)
	}
	if err := applyStack(ctx, plan.dir, plan.name, repoName, store, holder, infisicalCfg, bus, plan.recreate); err != nil {
		return // already logged and recorded by applyStack
	}
	if plan.diffFailed || headSHA == "" {
		return
	}
	refCtx, cancel := context.WithTimeout(ctx, gitQueryTimeout)
	defer cancel()
	if err := git.SetAppliedSHA(refCtx, repoDir, plan.rel, headSHA); err != nil {
		slog.Warn("failed to record applied commit", "repo", repoName, "stack", plan.name, "err", err)
	}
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
// which commits the sync moved between and which stacks have changes.
func runStacksSync(ctx context.Context, repoDir, stacksDir, repoName, fromSHA, toSHA string, store *state.Store, holder *docker.ClientHolder, infisicalCfg InfisicalConfig, bus *state.ActivityBus) {
	dirs, err := discoverStacks(stacksDir, repoName)
	if err != nil {
		slog.Error("failed to read stacks dir", "repo", repoName, "dir", stacksDir, "err", err)
		return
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
	for _, plan := range plans {
		applyPlan(ctx, plan, repoDir, toSHA, repoName, store, holder, infisicalCfg, bus)
	}
}

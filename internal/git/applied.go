package git

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"stackd/internal/execpg"
)

// appliedRef names the ref recording the last commit at which the stack in
// stackRel was successfully applied. Keeping it in the clone means it survives
// restarts exactly when the clone does, and stops git from garbage-collecting
// the commit after a force-push. The path is hashed because directory names
// may contain characters that are not valid in a ref.
func appliedRef(stackRel string) string { return stackRef("applied", stackRel) }

// pendingRef names the ref that exists while a forced recreate of the stack has
// been started but not completed.
func pendingRef(stackRel string) string { return stackRef("pending", stackRel) }

func stackRef(kind, stackRel string) string {
	sum := sha256.Sum256([]byte(stackRel))
	return "refs/stackd/" + kind + "/" + hex.EncodeToString(sum[:])
}

// AppliedSHA returns the commit recorded by SetAppliedSHA for a stack, or ""
// when none has been recorded.
func AppliedSHA(ctx context.Context, repoDir, stackRel string) (string, error) {
	return readRef(ctx, repoDir, appliedRef(stackRel))
}

// RecreatePending reports whether an earlier forced recreate never completed.
func RecreatePending(ctx context.Context, repoDir, stackRel string) (bool, error) {
	sha, err := readRef(ctx, repoDir, pendingRef(stackRel))
	return sha != "", err
}

// SetRecreatePending marks a forced recreate at sha as started.
func SetRecreatePending(ctx context.Context, repoDir, stackRel, sha string) error {
	return updateRef(ctx, repoDir, pendingRef(stackRel), sha)
}

// ClearRecreatePending removes the mark; it is a no-op when none is set.
func ClearRecreatePending(ctx context.Context, repoDir, stackRel string) error {
	return updateRef(ctx, repoDir, "-d", pendingRef(stackRel))
}

func readRef(ctx context.Context, repoDir, ref string) (string, error) {
	cmd := execpg.CommandContext(ctx, "git", "-C", repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", fmt.Errorf("git rev-parse %s: %w", ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// SetAppliedSHA records sha as the last applied commit for a stack.
func SetAppliedSHA(ctx context.Context, repoDir, stackRel, sha string) error {
	return updateRef(ctx, repoDir, appliedRef(stackRel), sha)
}

func updateRef(ctx context.Context, repoDir string, args ...string) error {
	cmd := execpg.CommandContext(ctx, "git", append([]string{"-C", repoDir, "update-ref"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git update-ref: %w\noutput: %s", err, out)
	}
	return nil
}

// CommitMissing reports whether the object is confirmed absent from the clone,
// as opposed to git failing for another reason.
func CommitMissing(ctx context.Context, repoDir, sha string) bool {
	err := execpg.CommandContext(ctx, "git", "-C", repoDir, "cat-file", "-e", sha).Run()
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

// ChangedFiles lists files under dir (relative to the repo root) that differ
// between two commits. Paths are relative to the repo root. Renames are
// reported as a deletion plus an addition so a file moved out of dir counts.
func ChangedFiles(ctx context.Context, repoDir, from, to, dir string) ([]string, error) {
	cmd := execpg.CommandContext(ctx, "git", "-C", repoDir, "--literal-pathspecs",
		"diff", "--name-only", "--no-renames", "-z", from, to, "--", dir)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, fmt.Errorf("git diff %s..%s: %w: %s", from, to, err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, fmt.Errorf("git diff %s..%s: %w", from, to, err)
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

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
func appliedRef(stackRel string) string {
	sum := sha256.Sum256([]byte(stackRel))
	return "refs/stackd/applied/" + hex.EncodeToString(sum[:])
}

// AppliedSHA returns the commit recorded by SetAppliedSHA for a stack, or ""
// when none has been recorded.
func AppliedSHA(ctx context.Context, repoDir, stackRel string) (string, error) {
	cmd := execpg.CommandContext(ctx, "git", "-C", repoDir, "rev-parse", "--verify", "--quiet", appliedRef(stackRel)+"^{commit}")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", fmt.Errorf("read applied commit for %s: %w", stackRel, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// SetAppliedSHA records sha as the last applied commit for a stack.
func SetAppliedSHA(ctx context.Context, repoDir, stackRel, sha string) error {
	cmd := execpg.CommandContext(ctx, "git", "-C", repoDir, "update-ref", appliedRef(stackRel), sha)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("record applied commit for %s: %w\noutput: %s", stackRel, err, out)
	}
	return nil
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

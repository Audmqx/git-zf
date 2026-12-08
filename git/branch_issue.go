package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// exitCode returns the exit code of the git process behind err, or -1 when
// err is not a process exit (git not started, a canceled context).
func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}

	return -1
}

// HeadBranch returns the branch HEAD points to, on an unborn branch too. It
// returns "" with no error when there is none: a detached HEAD, or a HEAD
// pointing outside refs/heads/. Any other failure of git is an error.
//
// Unlike CurrentBranch it never answers "HEAD", and a tag named like the
// branch does not turn the name into "heads/<name>".
func (c *Client) HeadBranch(ctx context.Context) (string, error) {
	out, err := c.output(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		if exitCode(err) == 1 {
			return "", nil
		}

		return "", fmt.Errorf("read the current branch: %w", err)
	}

	name, _ := strings.CutPrefix(out, "refs/heads/")
	if name == out {
		return "", nil
	}

	return name, nil
}

// branchIssueKey is the config key holding the issue the commits of a plain
// branch refer to. It lives in the clone's own config: every call passes
// --local, a key in the user's global config must never be read.
func branchIssueKey(branchName string) string {
	return "branch." + branchName + ".zf-issue"
}

// BranchIssue returns the issue stored for branchName, "" when none is (the
// key is not set, or holds no value).
func (c *Client) BranchIssue(ctx context.Context, branchName string) (string, error) {
	out, err := c.output(ctx, "config", "--local", "--get", branchIssueKey(branchName))
	if err != nil {
		if exitCode(err) == 1 {
			return "", nil
		}

		return "", fmt.Errorf("read the branch's issue: %w", err)
	}

	return out, nil
}

// SetBranchIssue stores id as the issue of branchName, in place of any value
// already there. It validates nothing: the caller refuses a bad ID.
func (c *Client) SetBranchIssue(ctx context.Context, branchName, id string) error {
	if _, err := c.output(ctx, "config", "--local", "--replace-all", branchIssueKey(branchName), id); err != nil {
		return fmt.Errorf("store the branch's issue: %w", err)
	}

	return nil
}

// UnsetBranchIssue forgets the issue of branchName. No issue stored is not an
// error.
func (c *Client) UnsetBranchIssue(ctx context.Context, branchName string) error {
	_, err := c.output(ctx, "config", "--local", "--unset-all", branchIssueKey(branchName))
	if err != nil && exitCode(err) != 5 { // git config: 5 is "no such key"
		return fmt.Errorf("forget the branch's issue: %w", err)
	}

	return nil
}

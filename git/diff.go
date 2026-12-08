package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// DiffOptions are the commit toggles a diff follows.
type DiffOptions struct {
	All              bool // --all
	Amend            bool // --amend
	IncludeUntracked bool // --include-untracked
	// StagedOnly is a merge in progress: the index against HEAD, whatever
	// the other three say, and no untracked file.
	StagedOnly bool
}

const (
	maxDiffBytes  = 200 << 10
	diffCutNotice = "[git-zf: diff cut at 200 KB, the rest is not shown]"
)

// Diff returns what a commit with opts would record, as text for a reader.
// "" when there is nothing. It is computed from the repository as it stands,
// and cut at maxDiffBytes on a line boundary, a last line saying so.
//
// A git that dies (a signal, a cancelled ctx) is an error, never an answer:
// a killed probe must not read as "unborn" or "nothing staged" and send the
// wrong diff.
func (c *Client) Diff(ctx context.Context, opts DiffOptions) (string, error) {
	head, err := c.commitOrEmptyTree(ctx, "HEAD")
	if err != nil {
		return "", err
	}

	// base is what the commit is compared with: with --amend the parent of
	// HEAD, so the diff is the whole amended commit.
	base := head
	if opts.Amend && !opts.StagedOnly {
		if base, err = c.commitOrEmptyTree(ctx, "HEAD^"); err != nil {
			return "", err
		}
	}

	var untracked []string
	if opts.IncludeUntracked && !opts.StagedOnly {
		if untracked, err = c.renderableUntracked(ctx); err != nil {
			return "", err
		}
	}

	// Without --all a commit records the index. When nothing is staged the
	// working tree is the only thing to describe, except for an amend, which
	// then records HEAD's own changes, and for untracked files the commit
	// stages: they are what it records, the unstaged edits stay behind.
	// "Staged" compares the index with HEAD, never with base: the index
	// always differs from HEAD^.
	cached := opts.StagedOnly || (!opts.All && (opts.Amend || len(untracked) > 0))
	if !cached && !opts.All {
		same, err := c.succeeds(ctx, "diff", "--cached", "--quiet", head, "--")
		if err != nil {
			return "", fmt.Errorf("compare the index with HEAD: %w", err)
		}
		cached = !same
	}

	args := []string{"diff", "--no-color", "--no-ext-diff"}
	if cached {
		args = append(args, "--cached")
	}

	var buf bytes.Buffer
	if err := c.appendDiff(ctx, &buf, 0, append(args, base, "--")...); err != nil {
		return "", err
	}

	if err := c.appendUntracked(ctx, &buf, untracked); err != nil {
		return "", err
	}

	if buf.Len() <= maxDiffBytes {
		return buf.String(), nil
	}

	kept := buf.Bytes()[:maxDiffBytes]
	kept = kept[:bytes.LastIndexByte(kept, '\n')+1] // nothing when it holds no whole line

	return string(kept) + diffCutNotice + "\n", nil
}

// commitOrEmptyTree returns rev when it names a commit, the empty tree
// otherwise: an unborn HEAD, the parent of the root commit.
func (c *Client) commitOrEmptyTree(ctx context.Context, rev string) (string, error) {
	ok, err := c.succeeds(ctx, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", rev, err)
	}
	if ok {
		return rev, nil
	}

	// Asked of git, not a constant: the hash differs in a SHA-256 repository.
	tree, err := c.output(ctx, "hash-object", "-t", "tree", "/dev/null")
	if err != nil {
		return "", fmt.Errorf("empty tree: %w", err)
	}

	return tree, nil
}

// renderableUntracked returns the untracked, non-ignored files a diff can
// show. A path ending in "/" is a nested repository, which git lists as a
// directory and --no-index cannot render: it is left out.
func (c *Client) renderableUntracked(ctx context.Context) ([]string, error) {
	raw, err := c.untrackedPaths(ctx)
	if err != nil {
		return nil, err
	}

	var paths []string
	for path := range strings.SplitSeq(string(raw), "\x00") {
		if path != "" && !strings.HasSuffix(path, "/") {
			paths = append(paths, path)
		}
	}

	return paths, nil
}

// appendUntracked appends the untracked files at paths to buf as git renders
// a new file: a binary one is one line, not its bytes.
//
// ponytail: one git process per untracked file (--no-index takes two paths);
// the cap stops the loop. Batch through a temporary index if it is slow.
func (c *Client) appendUntracked(ctx context.Context, buf *bytes.Buffer, paths []string) error {
	for _, path := range paths {
		if buf.Len() > maxDiffBytes {
			return nil
		}
		// --no-index exits 1 when the two files differ: its normal answer.
		err := c.appendDiff(ctx, buf, 1,
			"diff", "--no-color", "--no-ext-diff", "--no-index", "--", "/dev/null", path)
		if err != nil {
			return err
		}
	}

	return nil
}

// appendDiff runs git with args and appends its stdout to buf, which never
// grows past maxDiffBytes+1 bytes: past that git is killed and its exit status
// ignored. Otherwise an exit status over okExit, a signal included, is an
// error carrying git's stderr.
func (c *Client) appendDiff(ctx context.Context, buf *bytes.Buffer, okExit int, args ...string) error {
	var stderr bytes.Buffer
	cmd := c.gitCmd(ctx, args...)
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git diff: %w", err)
	}

	_, copyErr := io.CopyN(buf, stdout, int64(maxDiffBytes+1-buf.Len()))
	if copyErr == nil {
		// The cap is reached: the rest is not read.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()

		return nil
	}

	err = cmd.Wait()

	var ee *exec.ExitError
	switch {
	case err == nil, errors.As(err, &ee) && ee.ExitCode() >= 0 && ee.ExitCode() <= okExit:
		if !errors.Is(copyErr, io.EOF) {
			return fmt.Errorf("git diff: %w", copyErr)
		}

		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("git diff: %w", ctx.Err())
	default:
		if s := strings.TrimSpace(stderr.String()); s != "" {
			return fmt.Errorf("git diff: %w: %s", err, s)
		}

		return fmt.Errorf("git diff: %w", err)
	}
}

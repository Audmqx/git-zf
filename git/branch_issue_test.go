package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// issueKeyLines returns the values git holds for branch.<name>.zf-issue in
// the config of the repository at dir, nil when the key is not set.
func issueKeyLines(t *testing.T, dir, name string) []string {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "git", "-C", dir,
		"config", "--local", "--get-all", "branch."+name+".zf-issue").Output()
	if err != nil {
		return nil
	}

	return strings.Split(strings.TrimRight(string(out), "\n"), "\n")
}

func TestHeadBranch(t *testing.T) {
	t.Parallel()

	t.Run("on master", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t)

		name, err := c.HeadBranch(t.Context())
		if name != "master" || err != nil {
			t.Fatalf("HeadBranch = %q, %v; want master, nil", name, err)
		}
	})

	t.Run("on an unborn branch", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitInDir(t, dir, "init", "-q", "-b", "master")
		c, err := NewClientAt(nil, dir)
		if err != nil {
			t.Fatalf("NewClientAt: %v", err)
		}

		name, err := c.HeadBranch(t.Context())
		if name != "master" || err != nil {
			t.Fatalf("HeadBranch = %q, %v; want master, nil", name, err)
		}
	})

	t.Run("a detached HEAD is no branch and no error", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "checkout", "-q", "--detach")

		name, err := c.HeadBranch(t.Context())
		if name != "" || err != nil {
			t.Fatalf("HeadBranch = %q, %v; want \"\", nil", name, err)
		}
	})

	t.Run("a canceled context is an error", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		name, err := c.HeadBranch(ctx)
		if name != "" || err == nil {
			t.Fatalf("HeadBranch = %q, %v; want \"\" and an error", name, err)
		}
	})

	t.Run("a tag of the same name does not change the answer", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "tag", "master")

		name, err := c.HeadBranch(t.Context())
		if name != "master" || err != nil {
			t.Fatalf("HeadBranch = %q, %v; want master, nil", name, err)
		}
	})

	t.Run("HEAD outside refs/heads is no branch", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "symbolic-ref", "HEAD", "refs/other/foo")

		name, err := c.HeadBranch(t.Context())
		if name != "" || err != nil {
			t.Fatalf("HeadBranch = %q, %v; want \"\", nil", name, err)
		}
	})
}

func TestBranchIssue(t *testing.T) {
	t.Parallel()

	read := func(t *testing.T, c *Client, name string) string {
		t.Helper()
		id, err := c.BranchIssue(t.Context(), name)
		if err != nil {
			t.Fatalf("BranchIssue: %v", err)
		}

		return id
	}

	t.Run("not set", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t)

		if id := read(t, c, "master"); id != "" {
			t.Fatalf("BranchIssue = %q, want empty", id)
		}
	})

	t.Run("set, read back, replaced", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)

		if err := c.SetBranchIssue(t.Context(), "master", "12"); err != nil {
			t.Fatalf("SetBranchIssue: %v", err)
		}
		if id := read(t, c, "master"); id != "12" {
			t.Fatalf("BranchIssue = %q, want 12", id)
		}
		if got := issueKeyLines(t, dir, "master"); !slices.Equal(got, []string{"12"}) {
			t.Fatalf("config = %v, want [12]", got)
		}

		if err := c.SetBranchIssue(t.Context(), "master", "13"); err != nil {
			t.Fatalf("SetBranchIssue on top: %v", err)
		}
		if got := issueKeyLines(t, dir, "master"); !slices.Equal(got, []string{"13"}) {
			t.Fatalf("config = %v, want [13]", got)
		}
	})

	t.Run("two values: the last is read, a set leaves one", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "config", "--local", "--add", "branch.master.zf-issue", "12")
		runGitInDir(t, dir, "config", "--local", "--add", "branch.master.zf-issue", "14")

		if id := read(t, c, "master"); id != "14" {
			t.Fatalf("BranchIssue = %q, want 14", id)
		}
		if err := c.SetBranchIssue(t.Context(), "master", "13"); err != nil {
			t.Fatalf("SetBranchIssue: %v", err)
		}
		if got := issueKeyLines(t, dir, "master"); !slices.Equal(got, []string{"13"}) {
			t.Fatalf("config = %v, want [13]", got)
		}
	})

	t.Run("unset removes two values", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "config", "--local", "--add", "branch.master.zf-issue", "12")
		runGitInDir(t, dir, "config", "--local", "--add", "branch.master.zf-issue", "14")

		if err := c.UnsetBranchIssue(t.Context(), "master"); err != nil {
			t.Fatalf("UnsetBranchIssue: %v", err)
		}
		if got := issueKeyLines(t, dir, "master"); got != nil {
			t.Fatalf("config = %v, want nothing", got)
		}
	})

	t.Run("unset with no key is a no-op", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t)

		if err := c.UnsetBranchIssue(t.Context(), "master"); err != nil {
			t.Fatalf("UnsetBranchIssue: %v", err)
		}
	})

	t.Run("an empty value is not set", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "config", "--local", "branch.master.zf-issue", "")

		if id := read(t, c, "master"); id != "" {
			t.Fatalf("BranchIssue = %q, want empty", id)
		}
	})

	t.Run("a valueless key is not set", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		f, err := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("[branch \"master\"]\n\tzf-issue\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}

		if id := read(t, c, "master"); id != "" {
			t.Fatalf("BranchIssue = %q, want empty", id)
		}
	})

	t.Run("a branch name with a slash, a dot and capitals", func(t *testing.T) {
		t.Parallel()
		c, dir := newTestClient(t)
		runGitInDir(t, dir, "checkout", "-q", "-b", "Feat/Login.v2")

		if err := c.SetBranchIssue(t.Context(), "Feat/Login.v2", "12"); err != nil {
			t.Fatalf("SetBranchIssue: %v", err)
		}
		if id := read(t, c, "Feat/Login.v2"); id != "12" {
			t.Fatalf("BranchIssue = %q, want 12", id)
		}
		if got := issueKeyLines(t, dir, "Feat/Login.v2"); !slices.Equal(got, []string{"12"}) {
			t.Fatalf("config = %v, want [12]", got)
		}
		if err := c.UnsetBranchIssue(t.Context(), "Feat/Login.v2"); err != nil {
			t.Fatalf("UnsetBranchIssue: %v", err)
		}
		if got := issueKeyLines(t, dir, "Feat/Login.v2"); got != nil {
			t.Fatalf("config = %v, want nothing", got)
		}
	})

	t.Run("a linked worktree shares the key with the main tree", func(t *testing.T) {
		t.Parallel()
		main, dir := newTestClient(t)
		wtDir := filepath.Join(t.TempDir(), "wt")
		runGitInDir(t, dir, "worktree", "add", "-q", "-b", "side", wtDir)
		wt, err := NewClientAt(nil, wtDir)
		if err != nil {
			t.Fatalf("NewClientAt: %v", err)
		}

		if err := wt.SetBranchIssue(t.Context(), "side", "12"); err != nil {
			t.Fatalf("SetBranchIssue in the worktree: %v", err)
		}
		if id := read(t, main, "side"); id != "12" {
			t.Fatalf("main tree reads %q, want 12", id)
		}
		if err := main.SetBranchIssue(t.Context(), "side", "13"); err != nil {
			t.Fatalf("SetBranchIssue in the main tree: %v", err)
		}
		if id := read(t, wt, "side"); id != "13" {
			t.Fatalf("worktree reads %q, want 13", id)
		}
	})
}

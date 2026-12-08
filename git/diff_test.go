package git

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// newUnbornClient is a repository with no commit yet.
func newUnbornClient(t *testing.T) (*Client, string) {
	t.Helper()

	dir := t.TempDir()
	runGitInDir(t, dir, "init", "-q", "-b", "master")

	c, err := NewClientAt(nil, dir)
	if err != nil {
		t.Fatalf("NewClientAt: %v", err)
	}

	return c, dir
}

func TestDiff(t *testing.T) {
	t.Parallel()

	// second adds a second commit, which holds second.txt.
	second := func(t *testing.T, dir string) {
		t.Helper()
		writeFile(t, dir, "second.txt", "second\n")
		runGitInDir(t, dir, "add", "second.txt")
		runGitInDir(t, dir, "commit", "-q", "-m", "feat: second")
	}
	staged := func(t *testing.T, dir string) {
		t.Helper()
		writeFile(t, dir, "base.txt", "staged\n")
		runGitInDir(t, dir, "add", "base.txt")
	}
	unstaged := func(name string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, name, "unstaged\n")
		}
	}
	file := func(name, content string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, name, content)
		}
	}
	add := func(name string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			t.Helper()
			runGitInDir(t, dir, "add", "--", name)
		}
	}
	nested := func(t *testing.T, dir string) {
		t.Helper()
		runGitInDir(t, dir, "init", "-q", "nested")
		runGitInDir(t, dir, "-C", "nested", "-c", "user.name=T", "-c", "user.email=t@t", "-c", "commit.gpgsign=false",
			"commit", "-q", "--allow-empty", "-m", "init")
	}
	type setup = []func(*testing.T, string)

	for _, tc := range []struct {
		name   string
		unborn bool
		setup  setup
		opts   DiffOptions
		holds  []string
		lacks  []string
		empty  bool
	}{
		{
			name: "--all takes staged and unstaged", setup: setup{second, staged, unstaged("second.txt")},
			opts: DiffOptions{All: true}, holds: []string{"+staged", "+unstaged"},
		},
		{
			name: "staged alone without --all", setup: setup{second, staged, unstaged("second.txt")},
			holds: []string{"+staged"}, lacks: []string{"unstaged"},
		},
		{
			name: "nothing staged: the working tree", setup: setup{unstaged("base.txt")},
			holds: []string{"+unstaged"},
		},
		{
			name: "amend with a staged fix-up is against HEAD^", setup: setup{second, staged},
			opts: DiffOptions{Amend: true}, holds: []string{"second.txt", "+staged"},
		},
		{
			name: "amend with nothing staged leaves the edits out", setup: setup{second, unstaged("second.txt")},
			opts: DiffOptions{Amend: true}, holds: []string{"second.txt"}, lacks: []string{"unstaged"},
		},
		{
			name: "amend with --all", setup: setup{second, unstaged("second.txt")},
			opts: DiffOptions{All: true, Amend: true}, holds: []string{"second.txt", "+unstaged"},
		},
		{
			name: "amend of the root commit",
			opts: DiffOptions{Amend: true}, holds: []string{"new file", "base.txt"},
		},
		{
			name: "unborn HEAD, a staged file", unborn: true, setup: setup{file("f.txt", "hello\n"), add("f.txt")},
			holds: []string{"new file", "f.txt"},
		},
		{
			name: "unborn HEAD with amend toggled", unborn: true, setup: setup{file("f.txt", "hello\n"), add("f.txt")},
			opts: DiffOptions{Amend: true}, holds: []string{"new file", "f.txt"},
		},
		{
			name: "unborn HEAD, nothing staged, untracked on", unborn: true, setup: setup{file("u.txt", "hello\n")},
			opts: DiffOptions{IncludeUntracked: true}, holds: []string{"u.txt", "+hello"},
		},
		{name: "untracked off", setup: setup{file("u.txt", "hello\n")}, empty: true},
		{
			name: "untracked on", setup: setup{file("u.txt", "hello\n")},
			opts: DiffOptions{IncludeUntracked: true}, holds: []string{"new file", "+hello"},
		},
		{
			name:  "untracked on, nothing staged: the unstaged edits are not committed",
			setup: setup{unstaged("base.txt"), file("u.txt", "hello\n")},
			opts:  DiffOptions{IncludeUntracked: true}, holds: []string{"u.txt", "+hello"}, lacks: []string{"unstaged"},
		},
		{
			name:  "untracked on with a staged edit: the index and the untracked file",
			setup: setup{second, staged, unstaged("second.txt"), file("u.txt", "hello\n")},
			opts:  DiffOptions{IncludeUntracked: true}, holds: []string{"+staged", "u.txt"}, lacks: []string{"unstaged"},
		},
		{
			name: "untracked on, no untracked file: the working tree", setup: setup{unstaged("base.txt")},
			opts: DiffOptions{IncludeUntracked: true}, holds: []string{"+unstaged"},
		},
		{
			name:  "untracked on with --all takes the edits too",
			setup: setup{unstaged("base.txt"), file("u.txt", "hello\n")},
			opts:  DiffOptions{All: true, IncludeUntracked: true}, holds: []string{"+unstaged", "u.txt"},
		},
		{
			name:  "a nested repository alone keeps the working tree",
			setup: setup{nested, unstaged("base.txt")},
			opts:  DiffOptions{IncludeUntracked: true}, holds: []string{"+unstaged"}, lacks: []string{"nested"},
		},
		{
			name: "a binary untracked file is one line", setup: setup{file("bin.dat", "\x00\x01BINARYMARK\x00")},
			opts: DiffOptions{IncludeUntracked: true}, holds: []string{"Binary files", "bin.dat"}, lacks: []string{"BINARYMARK"},
		},
		{
			name:  "an ignored file stays out",
			setup: setup{file(".gitignore", "secret.txt\n"), file("secret.txt", "TOPSECRET\n")},
			opts:  DiffOptions{IncludeUntracked: true}, holds: []string{".gitignore"}, lacks: []string{"TOPSECRET"},
		},
		{
			name: "a name starting with a dash", setup: setup{file("-n.txt", "dashed\n")},
			opts: DiffOptions{IncludeUntracked: true}, holds: []string{"-n.txt", "+dashed"},
		},
		{
			name: "an untracked nested repository is left out", setup: setup{nested, file("plain.txt", "hello\n")},
			opts: DiffOptions{IncludeUntracked: true}, holds: []string{"plain.txt"}, lacks: []string{"nested"},
		},
		{name: "a clean tree", empty: true},
		{name: "a clean tree with --all", opts: DiffOptions{All: true}, empty: true},
		{
			name: "a merge is the staged diff", setup: setup{second, staged, unstaged("second.txt")},
			opts: DiffOptions{StagedOnly: true, All: true}, holds: []string{"+staged"}, lacks: []string{"unstaged"},
		},
		{
			name: "a merge with nothing staged", setup: setup{unstaged("base.txt")},
			opts: DiffOptions{StagedOnly: true}, empty: true,
		},
		{
			name: "a merge never takes the untracked files", setup: setup{staged, file("u.txt", "hello\n")},
			opts: DiffOptions{StagedOnly: true, IncludeUntracked: true}, holds: []string{"+staged"}, lacks: []string{"u.txt"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c, dir := newTestClient(t)
			if tc.unborn {
				c, dir = newUnbornClient(t)
			}
			for _, step := range tc.setup {
				step(t, dir)
			}

			out, err := c.Diff(t.Context(), tc.opts)
			if err != nil {
				t.Fatalf("Diff: %v", err)
			}
			if tc.empty && out != "" {
				t.Errorf("Diff = %q, want empty", out)
			}
			for _, s := range tc.holds {
				if !strings.Contains(out, s) {
					t.Errorf("no %q in:\n%s", s, out)
				}
			}
			for _, s := range tc.lacks {
				if strings.Contains(out, s) {
					t.Errorf("%q in:\n%s", s, out)
				}
			}
		})
	}

	t.Run("a cancelled context is an error, never an empty diff", func(t *testing.T) {
		t.Parallel()

		c, dir := newTestClient(t)
		staged(t, dir)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if out, err := c.Diff(ctx, DiffOptions{All: true}); err == nil {
			t.Errorf("Diff = %q, nil; want an error", out)
		}
	})

	t.Run("a diff over the cap is cut on a line boundary, with its notice", func(t *testing.T) {
		t.Parallel()

		c, dir := newTestClient(t)
		var b strings.Builder
		for i := range 5000 {
			fmt.Fprintf(&b, "line %04d %s\n", i, strings.Repeat("x", 60))
		}
		writeFile(t, dir, "base.txt", b.String())

		out, err := c.Diff(t.Context(), DiffOptions{All: true})
		if err != nil {
			t.Fatalf("Diff: %v", err)
		}
		body, ok := strings.CutSuffix(out, diffCutNotice+"\n")
		if !ok {
			t.Fatalf("no notice at the end of: …%q", out[max(0, len(out)-120):])
		}
		if len(out) > maxDiffBytes+len(diffCutNotice)+1 {
			t.Errorf("len = %d, over the cap", len(out))
		}
		if strings.Count(out, diffCutNotice) != 1 {
			t.Errorf("notice count = %d, want 1", strings.Count(out, diffCutNotice))
		}
		if !strings.HasSuffix(body, "\n") {
			t.Fatalf("the cut is not on a line boundary: …%q", body[len(body)-80:])
		}
		lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
		if last := lines[len(lines)-1]; !regexp.MustCompile(`^\+line \d{4} x{60}$`).MatchString(last) {
			t.Errorf("last line is not a whole one: %q", last)
		}
		if len(body) < maxDiffBytes-100 {
			t.Errorf("len of the kept diff = %d, far under the cap", len(body))
		}
	})
}

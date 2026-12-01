package issue

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/piprim/git-zf/branch"
	"github.com/piprim/git-zf/branch/branchtest"
	commitpkg "github.com/piprim/git-zf/commit"
	reviewpkg "github.com/piprim/git-zf/review"
)

// A branch tracked under a free name (issueflow.TrackPlain, in place) closes
// as any issue branch: the candidates and the review gate come from the
// chains, never from the name.
func TestClose_PlainNamedBranch(t *testing.T) {
	t.Parallel()

	const name = "feat/login"

	newRig := func(t *testing.T) (*closeTestRig, *branch.Row) {
		t.Helper()

		rig := newCloseRig(t)
		mustRunGitAt(t, rig.dir, "checkout", "-q", "-b", name)
		if err := os.WriteFile(filepath.Join(rig.dir, "login.txt"), []byte("login\n"), 0o644); err != nil {
			t.Fatalf("write login.txt: %v", err)
		}
		mustRunGitAt(t, rig.dir, "add", "login.txt")
		mustRunGitAt(t, rig.dir, "commit", "-q", "-m", "feat: login")
		mustRunGitAt(t, rig.dir, "checkout", "-q", "main")
		branchtest.SeedAs(t, rig.client, "L1",
			branch.Op{Branch: name, BranchType: "feat", Title: "Login"}, branch.StatusInProgress)

		return rig, &branch.Row{
			IssueSlug: "L1", Title: "Login", BranchName: name, Type: "feat", Status: branch.StatusInProgress,
		}
	}

	t.Run("it is merged and recorded merged", func(t *testing.T) {
		t.Parallel()

		rig, row := newRig(t)
		err := runClose(t.Context(), rig.deps(), &scriptedPrompter{
			Branch: row, Strategy: commitpkg.MergeStrategySquash, Confirm: true,
			Message: []byte("feat(login): close L1\n"),
		})
		if err != nil {
			t.Fatalf("runClose: %v", err)
		}
		if got := rig.headSubject(t, "main"); got != "feat(login): close L1" {
			t.Errorf("main = %q", got)
		}
		st, err := branch.Load(t.Context(), rig.client, "L1")
		if err != nil || st == nil || st.Entry(name) == nil || st.Entry(name).Status != branch.StatusMerged {
			t.Errorf("state = %+v, %v", st, err)
		}
	})
	t.Run("in review, the close is refused", func(t *testing.T) {
		t.Parallel()

		rig, row := newRig(t)
		// A second branch of the issue, listed first: a request that named no
		// branch would be read as its review, and feat/login would not be gated.
		branchtest.Seed(t, rig.client, branch.Op{Branch: "L1@feat@other"}, branch.StatusInProgress)
		tip, err := rig.client.ResolveRef("refs/heads/" + name)
		if err != nil {
			t.Fatalf("ResolveRef: %v", err)
		}
		op := &reviewpkg.Op{Type: reviewpkg.OpRequest, FeatureSHA: tip.String(), Branch: name}
		if err := reviewpkg.Append(t.Context(), rig.client, "L1", op, false); err != nil {
			t.Fatalf("Append: %v", err)
		}

		err = runClose(t.Context(), rig.deps(), &scriptedPrompter{
			Branch: row, Strategy: commitpkg.MergeStrategySquash, Confirm: true,
			Message: []byte("feat(login): close L1\n"),
		})
		if !errors.Is(err, ErrBranchLockedForReview) {
			t.Errorf("err = %v, want ErrBranchLockedForReview", err)
		}
		if got := rig.headSubject(t, "main"); got != "chore: init" {
			t.Errorf("main = %q", got)
		}
	})
}

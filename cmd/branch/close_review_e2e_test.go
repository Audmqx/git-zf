package branch

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piprim/git-zf/branch"
	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/review"
	"github.com/piprim/git-zf/review/reviewtest"
)

// headOf returns the commit HEAD points at in the rig.
func (r *pruneTestRig) headOf(t *testing.T) string {
	t.Helper()

	h, err := r.client.ResolveRef("HEAD")
	if err != nil {
		t.Fatalf("resolve HEAD: %v", err)
	}

	return h.String()
}

// reviewOf returns the review of slug, which must exist.
func reviewOf(t *testing.T, c *git.Client, slug string) *review.State {
	t.Helper()

	st, err := review.Load(t.Context(), c, slug)
	if err != nil || st == nil {
		t.Fatalf("review.Load(%s) = %v, %v", slug, st, err)
	}

	return st
}

// requestReview appends a review request to slug's chain, naming branchName.
func requestReview(t *testing.T, c *git.Client, slug, branchName, sha string) {
	t.Helper()

	op := review.Op{Type: review.OpRequest, Branch: branchName, FeatureSHA: sha}
	if err := review.Append(t.Context(), c, slug, &op, false); err != nil {
		t.Fatalf("request review of %s: %v", slug, err)
	}
}

// writeLegacyReview leaves at refs/zf/reviews/<slug> the JSON blob an older
// git-zf wrote.
func writeLegacyReview(t *testing.T, dir, slug string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", "-C", dir, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader(`{"status":"in_review","round":1}`)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("hash-object: %v", err)
	}
	if out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "update-ref",
		"refs/zf/reviews/"+slug, strings.TrimSpace(string(out))).CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %v\n%s", err, out)
	}
}

func TestRunCloseBranch_Review(t *testing.T) {
	t.Parallel()

	const (
		slug   = "R-1"
		name   = "R-1@feat@rev"
		reason = "Branch closed outside git-zf"
	)

	// seeded returns a rig tracking name, with a review of it at status.
	seeded := func(t *testing.T, origin, status string) *pruneTestRig {
		t.Helper()

		rig := newPruneRigWithOrigin(t, origin)
		rig.seedIssueAndBranch(t, slug, name, "feat")
		rig.createGitBranch(t, name)
		reviewtest.Seed(t, rig.client, slug, status, 1, rig.headOf(t))

		return rig
	}

	t.Run("a branch in review", func(t *testing.T) {
		t.Parallel()

		rig := seeded(t, "", review.StatusInReview)
		err := runCloseBranch(t.Context(), rig.client, name)

		t.Run("the close succeeds", func(t *testing.T) {
			if err != nil {
				t.Fatalf("runCloseBranch: %v", err)
			}
		})
		t.Run("the round is rejected with the reason, then closed", func(t *testing.T) {
			st := reviewOf(t, rig.client, slug)
			if !st.Closed || st.Status != review.StatusChangesRequested || st.Comment != reason {
				t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
			}
		})
		t.Run("the close of the review is announced", func(t *testing.T) {
			if out := rig.stdout.String(); !strings.Contains(out, `Review of issue "R-1" closed: `+reason+".") {
				t.Errorf("stdout = %q", out)
			}
		})

		requestReview(t, rig.client, slug, name, rig.headOf(t))

		t.Run("a later request starts round 2", func(t *testing.T) {
			st := reviewOf(t, rig.client, slug)
			if st.Round != 2 || st.Status != review.StatusInReview || st.Closed {
				t.Errorf("round %d, status %q, closed %v", st.Round, st.Status, st.Closed)
			}
		})
	})

	t.Run("an approved branch", func(t *testing.T) {
		t.Parallel()

		rig := seeded(t, "", review.StatusApproved)
		if err := runCloseBranch(t.Context(), rig.client, name); err != nil {
			t.Fatalf("runCloseBranch: %v", err)
		}

		t.Run("the review is closed and keeps its decision", func(t *testing.T) {
			st := reviewOf(t, rig.client, slug)
			if !st.Closed || st.Status != review.StatusApproved || st.Comment != "" {
				t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
			}
		})
	})

	t.Run("a variant, the review on the main branch", func(t *testing.T) {
		t.Parallel()

		rig := newPruneRig(t)
		rig.seedIssueAndBranch(t, "V-1", "V-1@feat@thing", "feat")
		rig.seedIssueAndBranch(t, "V-1", "V-1@feat@thing@spike", "feat")
		requestReview(t, rig.client, "V-1", "V-1@feat@thing", rig.headOf(t))
		if err := runCloseBranch(t.Context(), rig.client, "V-1@feat@thing@spike"); err != nil {
			t.Fatalf("runCloseBranch: %v", err)
		}

		t.Run("the review stays open and in review", func(t *testing.T) {
			st := reviewOf(t, rig.client, "V-1")
			if st.Closed || st.Status != review.StatusInReview {
				t.Errorf("closed %v, status %q", st.Closed, st.Status)
			}
		})
		t.Run("no review is announced", func(t *testing.T) {
			if out := rig.stdout.String(); strings.Contains(out, "Review of issue") {
				t.Errorf("stdout = %q", out)
			}
		})
	})

	t.Run("a branch already closed", func(t *testing.T) {
		t.Parallel()

		rig := seeded(t, "", review.StatusInReview)
		if err := branch.SetStatus(t.Context(), rig.client, slug, name, branch.StatusClosed); err != nil {
			t.Fatalf("SetStatus: %v", err)
		}
		before, _ := rig.client.ChainTip(t.Context(), git.ReviewRefs, slug)
		if err := runCloseBranch(t.Context(), rig.client, name); err != nil {
			t.Fatalf("runCloseBranch: %v", err)
		}

		t.Run("no op is written on the review", func(t *testing.T) {
			if after, _ := rig.client.ChainTip(t.Context(), git.ReviewRefs, slug); after != before || before == "" {
				t.Errorf("review tip %q, was %q", after, before)
			}
		})
	})

	t.Run("a branch without a review", func(t *testing.T) {
		t.Parallel()

		rig := newPruneRig(t)
		rig.seedIssueAndBranch(t, slug, name, "feat")
		err := runCloseBranch(t.Context(), rig.client, name)

		t.Run("the close succeeds", func(t *testing.T) {
			if err != nil {
				t.Fatalf("runCloseBranch: %v", err)
			}
		})
		t.Run("nothing is said of a review", func(t *testing.T) {
			if out, errOut := rig.stdout.String(), rig.stderr.String(); strings.Contains(out, "Review of issue") || errOut != "" {
				t.Errorf("stdout = %q, stderr = %q", out, errOut)
			}
		})
	})

	t.Run("the close of the review is pushed", func(t *testing.T) {
		t.Parallel()

		rig := seeded(t, newPruneOrigin(t), review.StatusInReview)
		if err := runCloseBranch(t.Context(), rig.client, name); err != nil {
			t.Fatalf("runCloseBranch: %v", err)
		}

		t.Run("the remote holds the review chain", func(t *testing.T) {
			pushed, err := rig.client.ChainRefPushed(t.Context(), git.ReviewRefs, slug)
			if err != nil || !pushed {
				t.Errorf("ChainRefPushed = %v, %v", pushed, err)
			}
		})
	})

	t.Run("the remote does not answer", func(t *testing.T) {
		t.Parallel()

		rig := seeded(t, filepath.Join(t.TempDir(), "unreachable.git"), review.StatusInReview)
		err := runCloseBranch(t.Context(), rig.client, name)

		t.Run("the close succeeds", func(t *testing.T) {
			if err != nil {
				t.Fatalf("runCloseBranch: %v", err)
			}
		})
		t.Run("the branch is recorded closed", func(t *testing.T) {
			if got := rig.statusOf(t, name); got != branch.StatusClosed {
				t.Errorf("status = %q, want closed", got)
			}
		})
		t.Run("the review is closed in the clone", func(t *testing.T) {
			if st := reviewOf(t, rig.client, slug); !st.Closed {
				t.Error("the review is still open")
			}
		})
		t.Run("a warning says the reviews were not synced", func(t *testing.T) {
			if errOut := rig.stderr.String(); !strings.Contains(errOut, "warning: sync review refs") {
				t.Errorf("stderr = %q", errOut)
			}
		})
	})

	t.Run("a review in the old blob format", func(t *testing.T) {
		t.Parallel()

		rig := newPruneRig(t)
		rig.seedIssueAndBranch(t, slug, name, "feat")
		writeLegacyReview(t, rig.dir, slug)
		err := runCloseBranch(t.Context(), rig.client, name)

		t.Run("the close succeeds", func(t *testing.T) {
			if err != nil {
				t.Fatalf("runCloseBranch: %v", err)
			}
		})
		t.Run("the branch is recorded closed", func(t *testing.T) {
			if got := rig.statusOf(t, name); got != branch.StatusClosed {
				t.Errorf("status = %q, want closed", got)
			}
		})
		t.Run("a warning names the review", func(t *testing.T) {
			if errOut := rig.stderr.String(); !strings.Contains(errOut, `warning: close review of issue "R-1"`) {
				t.Errorf("stderr = %q", errOut)
			}
		})
	})
}

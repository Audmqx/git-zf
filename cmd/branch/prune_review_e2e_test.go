package branch

import (
	"strings"
	"testing"

	"github.com/piprim/git-zf/review"
	"github.com/piprim/git-zf/review/reviewtest"
)

func TestRunPrune_ClosesReviews(t *testing.T) {
	t.Parallel()

	rig := newPruneRig(t)
	sha := rig.headOf(t)

	// M-1: merged into master, in review. G-1: gone, approved. K-1: still
	// worked on, in review. T-1: two branches gone, the review names the first.
	rig.seedIssueAndBranch(t, "M-1", "M-1@feat@merged", "feat")
	rig.seedIssueAndBranch(t, "G-1", "G-1@feat@gone", "feat")
	rig.seedIssueAndBranch(t, "K-1", "K-1@feat@kept", "feat")
	rig.seedIssueAndBranch(t, "T-1", "T-1@feat@two", "feat")
	rig.seedIssueAndBranch(t, "T-1", "T-1@feat@two@spike", "feat")
	rig.mergeBranchIntoMaster(t, "M-1@feat@merged", "merged\n")
	rig.createGitBranch(t, "K-1@feat@kept")
	reviewtest.Seed(t, rig.client, "M-1", review.StatusInReview, 1, sha)
	reviewtest.Seed(t, rig.client, "G-1", review.StatusApproved, 1, sha)
	reviewtest.Seed(t, rig.client, "K-1", review.StatusInReview, 1, sha)
	requestReview(t, rig.client, "T-1", "T-1@feat@two", sha)

	err := runPrune(t.Context(), rig.stdout, rig.client, &autoConfirmPrunePrompter{}, pruneFlags{})

	t.Run("the prune succeeds", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runPrune: %v", err)
		}
	})
	t.Run("the review of the merged branch is rejected as merged outside, then closed", func(t *testing.T) {
		st := reviewOf(t, rig.client, "M-1")
		if !st.Closed || st.Status != review.StatusChangesRequested || st.Comment != "Branch merged outside git-zf" {
			t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
		}
	})
	t.Run("the approved review of the gone branch is closed and keeps its decision", func(t *testing.T) {
		st := reviewOf(t, rig.client, "G-1")
		if !st.Closed || st.Status != review.StatusApproved || st.Comment != "" {
			t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
		}
	})
	t.Run("the review of the branch still worked on stays open", func(t *testing.T) {
		st := reviewOf(t, rig.client, "K-1")
		if st.Closed || st.Status != review.StatusInReview {
			t.Errorf("closed %v, status %q", st.Closed, st.Status)
		}
	})
	t.Run("the review of an issue with two branches gone is closed", func(t *testing.T) {
		st := reviewOf(t, rig.client, "T-1")
		if !st.Closed || st.Comment != "Branch closed outside git-zf" {
			t.Errorf("closed %v, comment %q", st.Closed, st.Comment)
		}
	})
	t.Run("it is announced once", func(t *testing.T) {
		if n := strings.Count(rig.stdout.String(), `Review of issue "T-1" closed`); n != 1 {
			t.Errorf("announced %d times, want 1", n)
		}
	})
	t.Run("nothing warns", func(t *testing.T) {
		if errOut := rig.stderr.String(); strings.Contains(errOut, "warning:") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	requestReview(t, rig.client, "M-1", "M-1@feat@merged", sha)

	t.Run("a later request starts round 2", func(t *testing.T) {
		st := reviewOf(t, rig.client, "M-1")
		if st.Round != 2 || st.Status != review.StatusInReview || st.Closed {
			t.Errorf("round %d, status %q, closed %v", st.Round, st.Status, st.Closed)
		}
	})
}

// A local branch with no commit of its own (the work was pushed from another
// machine) is "merged" for prune: its review is not on a commit that landed.
func TestRunPrune_StaleBranchKeepsReview(t *testing.T) {
	t.Parallel()

	rig := newPruneRig(t)
	rig.seedIssueAndBranch(t, "S-1", "S-1@feat@work", "feat")
	rig.runPruneGit(t, "branch", "S-1@feat@work")
	rig.createGitBranch(t, "elsewhere")
	submitted, err := rig.client.ResolveRef("refs/heads/elsewhere")
	if err != nil {
		t.Fatalf("resolve elsewhere: %v", err)
	}
	reviewtest.Seed(t, rig.client, "S-1", review.StatusInReview, 1, submitted.String())

	err = runPrune(t.Context(), rig.stdout, rig.client, &autoConfirmPrunePrompter{}, pruneFlags{})

	t.Run("the prune succeeds", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runPrune: %v", err)
		}
	})
	t.Run("the review stays open and in review", func(t *testing.T) {
		if st := reviewOf(t, rig.client, "S-1"); st.Closed || st.Status != review.StatusInReview {
			t.Errorf("closed %v, status %q", st.Closed, st.Status)
		}
	})
	t.Run("the output says why", func(t *testing.T) {
		if out := rig.stdout.String(); !strings.Contains(out, `Review of issue "S-1" left open`) {
			t.Errorf("stdout = %q", out)
		}
	})
}

// A merged variant the review does not name says nothing of that review.
func TestRunPrune_MergedVariantOfAReviewedBranch(t *testing.T) {
	t.Parallel()

	rig := newPruneRig(t)
	rig.seedIssueAndBranch(t, "V-1", "V-1@feat@thing", "feat")
	rig.seedIssueAndBranch(t, "V-1", "V-1@feat@thing@spike", "feat")
	rig.createGitBranch(t, "V-1@feat@thing")
	submitted, err := rig.client.ResolveRef("refs/heads/V-1@feat@thing")
	if err != nil {
		t.Fatalf("resolve the reviewed branch: %v", err)
	}
	requestReview(t, rig.client, "V-1", "V-1@feat@thing", submitted.String())
	rig.mergeBranchIntoMaster(t, "V-1@feat@thing@spike", "spike\n")

	err = runPrune(t.Context(), rig.stdout, rig.client, &autoConfirmPrunePrompter{}, pruneFlags{})

	t.Run("the prune succeeds", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runPrune: %v", err)
		}
	})
	t.Run("the review stays open", func(t *testing.T) {
		if st := reviewOf(t, rig.client, "V-1"); st.Closed || st.Status != review.StatusInReview {
			t.Errorf("closed %v, status %q", st.Closed, st.Status)
		}
	})
	t.Run("the output says nothing of the review", func(t *testing.T) {
		if out := rig.stdout.String(); strings.Contains(out, "Review of issue") {
			t.Errorf("stdout = %q", out)
		}
	})
}

func TestRunPrune_DryRun_KeepsReviews(t *testing.T) {
	t.Parallel()

	rig := newPruneRig(t)
	rig.seedIssueAndBranch(t, "M-1", "M-1@feat@merged", "feat")
	rig.mergeBranchIntoMaster(t, "M-1@feat@merged", "merged\n")
	reviewtest.Seed(t, rig.client, "M-1", review.StatusInReview, 1, rig.headOf(t))

	if err := runPrune(t.Context(), rig.stdout, rig.client, nil, pruneFlags{dryRun: true}); err != nil {
		t.Fatalf("runPrune: %v", err)
	}

	t.Run("the review stays open", func(t *testing.T) {
		if st := reviewOf(t, rig.client, "M-1"); st.Closed || st.Status != review.StatusInReview {
			t.Errorf("closed %v, status %q", st.Closed, st.Status)
		}
	})
}

func TestPruneTracker_Reviews(t *testing.T) {
	t.Parallel()

	const (
		slug = "ABC-42"
		name = "ABC-42@feat@x"
	)

	cases := []struct {
		label      string
		divergent  bool
		prompter   TrackerPrunePrompter
		flags      pruneTrackerFlags
		wantClosed bool
	}{
		{"safe-delete of a merged branch", false, newFixedActionPrompter("safe"), pruneTrackerFlags{safeDelete: true}, true},
		{"skip, which still records the branch closed", false, newFixedActionPrompter("skip"), pruneTrackerFlags{skipDelete: true}, true},
		{"safe-delete git refuses: the branch is kept", true, newFixedActionPrompter("safe"), pruneTrackerFlags{safeDelete: true}, false},
		{"dry-run", false, nil, pruneTrackerFlags{dryRun: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()

			rig := newPruneTrackerRig(t)
			if tc.divergent {
				rig.seedDivergentBranch(t, slug, name)
			} else {
				rig.seedMergedBranch(t, slug, name)
			}
			rig.fake.Closed[slug] = true
			head, err := rig.client.ResolveRef("HEAD")
			if err != nil {
				t.Fatalf("resolve HEAD: %v", err)
			}
			reviewtest.Seed(t, rig.client, slug, review.StatusInReview, 1, head.String())

			err = runPruneTracker(t.Context(), rig.stdout, rig.client, rig.client, rig.fake, tc.prompter, tc.flags)

			t.Run("the command succeeds", func(t *testing.T) {
				if err != nil {
					t.Fatalf("runPruneTracker: %v", err)
				}
			})
			t.Run("the review", func(t *testing.T) {
				st := reviewOf(t, rig.client, slug)
				wantComment := ""
				if tc.wantClosed {
					wantComment = "Branch closed outside git-zf"
				}
				if st.Closed != tc.wantClosed || st.Comment != wantComment {
					t.Errorf("closed %v, comment %q; want %v, %q", st.Closed, st.Comment, tc.wantClosed, wantComment)
				}
			})
		})
	}
}

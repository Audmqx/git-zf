package issueflow

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/piprim/git-zf/branch"
	"github.com/piprim/git-zf/branch/branchtest"
	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/review"
	"github.com/piprim/git-zf/review/reviewtest"
)

// absentSHA is a well-formed SHA no object has.
const absentSHA = "1234567890123456789012345678901234567890"

// tipOf returns the commit ref points at.
func tipOf(t *testing.T, c *git.Client, ref string) string {
	t.Helper()

	h, err := c.ResolveRef(ref)
	if err != nil {
		t.Fatalf("resolve %s: %v", ref, err)
	}

	return h.String()
}

func TestRemoteOf(t *testing.T) {
	t.Parallel()

	const name = "7@feat@x"
	commit := func(run func(...string), msg string) { run("commit", "-q", "--allow-empty", "-m", msg) }
	// pushed leaves name with two commits of its own, checked out and pushed.
	pushed := func(run func(...string)) {
		run("checkout", "-q", "-b", name)
		commit(run, "feat: one")
		commit(run, "feat: two")
		run("push", "-q", "origin", name)
	}

	cases := []struct {
		label   string
		origin  bool
		setup   func(run func(...string))
		want    RemoteRelation
		wantRef string
	}{
		{"no remote", false, func(run func(...string)) { run("branch", name) }, RemoteNoRemote, ""},
		{"not pushed", true, func(run func(...string)) { run("branch", name) }, RemoteNotPushed, "origin/" + name},
		{"neither local nor on the remote", true, func(func(...string)) {}, RemoteNotPushed, "origin/" + name},
		{"on the remote, no local branch", true, func(run func(...string)) {
			pushed(run)
			run("checkout", "-q", "main")
			run("branch", "-q", "-D", name)
		}, RemoteLocalMissing, "origin/" + name},
		{"same", true, pushed, RemoteSame, "origin/" + name},
		{"local ahead", true, func(run func(...string)) {
			pushed(run)
			commit(run, "feat: three")
		}, RemoteLocalAhead, "origin/" + name},
		{"behind", true, func(run func(...string)) {
			pushed(run)
			run("reset", "-q", "--hard", "HEAD~1")
		}, RemoteBehind, "origin/" + name},
		{"diverged", true, func(run func(...string)) {
			pushed(run)
			run("reset", "-q", "--hard", "HEAD~1")
			commit(run, "feat: other")
		}, RemoteDiverged, "origin/" + name},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()

			origin := ""
			if tc.origin {
				origin = newBareOrigin(t)
			}
			c, run := newChainRepo(t, origin)
			tc.setup(run)

			rel, ref, err := RemoteOf(t.Context(), c, name)
			if err != nil {
				t.Fatalf("RemoteOf: %v", err)
			}
			if rel != tc.want {
				t.Errorf("relation = %d, want %d", rel, tc.want)
			}
			if ref != tc.wantRef {
				t.Errorf("remoteRef = %q, want %q", ref, tc.wantRef)
			}
		})
	}
}

func TestReviewedBranch(t *testing.T) {
	t.Parallel()

	c, _ := newChainRepo(t, "")
	branchtest.Seed(t, c, branch.Op{Branch: "7@feat@x"}, branch.StatusInProgress)

	t.Run("the recorded branch wins", func(t *testing.T) {
		t.Parallel()

		got, err := ReviewedBranch(t.Context(), c, &review.State{Slug: "7", Branch: "7@feat@x@v2"})
		if err != nil || got != "7@feat@x@v2" {
			t.Errorf("ReviewedBranch = %q, %v; want 7@feat@x@v2", got, err)
		}
	})

	t.Run("a recorded plain branch wins", func(t *testing.T) {
		t.Parallel()

		got, err := ReviewedBranch(t.Context(), c, &review.State{Slug: "7", Branch: "feat/login"})
		if err != nil || got != "feat/login" {
			t.Errorf("ReviewedBranch = %q, %v; want feat/login", got, err)
		}
	})

	t.Run("no recorded branch: the issue's tracked branch", func(t *testing.T) {
		t.Parallel()

		got, err := ReviewedBranch(t.Context(), c, &review.State{Slug: "7"})
		if err != nil || got != "7@feat@x" {
			t.Errorf("ReviewedBranch = %q, %v; want 7@feat@x", got, err)
		}
	})

	t.Run("BranchNameForIssue: an issue without a branch", func(t *testing.T) {
		t.Parallel()

		got, err := BranchNameForIssue(t.Context(), c, "404")
		if err != nil || got != "" {
			t.Errorf("BranchNameForIssue = %q, %v; want empty", got, err)
		}
	})
}

// approvalRepo builds main: c0 - c1 - c2, and side: c0 - cX, with a merge of
// c2 and cX on "both".
func approvalRepo(t *testing.T) (c *git.Client, c1, c2, cX, merged string) {
	t.Helper()

	c, run := newChainRepo(t, "")
	run("branch", "side")
	run("commit", "-q", "--allow-empty", "-m", "feat: one")
	c1 = tipOf(t, c, "HEAD")
	run("commit", "-q", "--allow-empty", "-m", "feat: two")
	c2 = tipOf(t, c, "HEAD")
	run("checkout", "-q", "side")
	run("commit", "-q", "--allow-empty", "-m", "feat: other")
	cX = tipOf(t, c, "HEAD")
	run("checkout", "-q", "-b", "both", "main")
	run("merge", "-q", "--no-ff", "-m", "merge", "side")
	merged = tipOf(t, c, "HEAD")
	run("checkout", "-q", "main")

	return c, c1, c2, cX, merged
}

func TestApprovedCommit(t *testing.T) {
	t.Parallel()

	c, c1, c2, cX, merged := approvalRepo(t)
	of := func(shas ...string) []review.Approval {
		out := make([]review.Approval, len(shas))
		for i, s := range shas {
			out[i] = review.Approval{ApprovedSHA: s}
		}

		return out
	}

	cases := []struct {
		label     string
		approvals []review.Approval
		want      string
		wantErr   error
	}{
		{"one approval", of(c1), c1, nil},
		{"two on the same commit", of(c2, c2), c2, nil},
		{"the second contains the first", of(c1, c2), c2, nil},
		{"the first contains the second", of(c2, c1), c2, nil},
		{"a merge contains two diverged ones", of(c2, cX, merged), merged, nil},
		{"two diverged", of(c2, cX), "", ErrApprovalsDiverged},
		{"an empty SHA", of(c1, ""), "", ErrApprovalMissing},
		{"a SHA absent from the clone", of(absentSHA), "", ErrApprovalMissing},
		{"no approval", nil, "", ErrApprovalMissing},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()

			got, err := ApprovedCommit(t.Context(), c, tc.approvals)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("approved = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckApprovedTip(t *testing.T) {
	t.Parallel()

	// main is at c2: c1 is behind it, cX is elsewhere.
	c, c1, c2, cX, merged := approvalRepo(t)

	cases := []struct {
		label    string
		approved string
		wantErr  error
	}{
		{"A is not in the clone", absentSHA, ErrApprovalMissing},
		{"T is A", c2, nil},
		{"T is a strict ancestor of A", merged, ErrApprovedAhead},
		{"T is a strict descendant of A", c1, ErrCommitsAfterApproval},
		{"anything else", cX, ErrNotApprovedBranch},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()

			err := CheckApprovedTip(t.Context(), c, "main", tc.approved)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), tc.approved[:10]) {
				t.Errorf("message %q does not name %s", err, tc.approved[:10])
			}
		})
	}

	t.Run("no local branch is an error", func(t *testing.T) {
		t.Parallel()

		if err := CheckApprovedTip(t.Context(), c, "nope", c2); err == nil {
			t.Error("err = nil, want an error")
		}
	})
}

// closeReviewOfBranch closes the review ReviewOfBranch returns, as the branch
// commands do, and reports whether there was one.
func closeReviewOfBranch(ctx context.Context, c *git.Client, slug, branchName, reason string) (bool, error) {
	st, err := ReviewOfBranch(ctx, c, slug, branchName)
	if err != nil || st == nil {
		return false, err
	}

	return true, CloseReview(ctx, c, st, reason)
}

func TestReviewOfBranch(t *testing.T) {
	t.Parallel()

	const (
		slug   = "7"
		name   = "7@feat@x"
		reason = "Branch merged outside git-zf"
	)

	// rig returns a repo tracking name, and the commit a review covers.
	rig := func(t *testing.T) (c *git.Client, sha string) {
		t.Helper()

		c, _ = newChainRepo(t, "")
		branchtest.Seed(t, c, branch.Op{Branch: name}, branch.StatusInProgress)

		return c, tipOf(t, c, "HEAD")
	}
	load := func(t *testing.T, c *git.Client) *review.State {
		t.Helper()

		st, err := review.Load(t.Context(), c, slug)
		if err != nil || st == nil {
			t.Fatalf("Load = %v, %v", st, err)
		}

		return st
	}
	add := func(t *testing.T, c *git.Client, op review.Op) {
		t.Helper()

		if err := review.Append(t.Context(), c, slug, &op, false); err != nil {
			t.Fatalf("Append %s: %v", op.Type, err)
		}
	}

	t.Run("in review", func(t *testing.T) {
		t.Parallel()

		c, sha := rig(t)
		reviewtest.Seed(t, c, slug, review.StatusInReview, 1, sha)
		closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)

		t.Run("it reports the close", func(t *testing.T) {
			if !closed || err != nil {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
		t.Run("the round is rejected with the reason, then closed", func(t *testing.T) {
			st := load(t, c)
			if !st.Closed || st.Status != review.StatusChangesRequested || st.Comment != reason {
				t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
			}
		})

		add(t, c, review.Op{Type: review.OpRequest, FeatureSHA: sha})

		t.Run("a later request starts round 2", func(t *testing.T) {
			st := load(t, c)
			if st.Round != 2 || st.Status != review.StatusInReview || st.Closed {
				t.Errorf("round %d, status %q, closed %v", st.Round, st.Status, st.Closed)
			}
		})
	})

	for _, status := range []string{review.StatusApproved, review.StatusChangesRequested} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()

			c, sha := rig(t)
			reviewtest.Seed(t, c, slug, status, 1, sha)
			closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)

			t.Run("it reports the close", func(t *testing.T) {
				if !closed || err != nil {
					t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
				}
			})
			t.Run("the review is closed and keeps its decision", func(t *testing.T) {
				st := load(t, c)
				if !st.Closed || st.Status != status || st.Comment != "" {
					t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
				}
			})
		})
	}

	t.Run("a variant of the reviewed branch", func(t *testing.T) {
		t.Parallel()

		c, sha := rig(t)
		branchtest.Seed(t, c, branch.Op{Branch: name + "@spike"}, branch.StatusInProgress)
		add(t, c, review.Op{Type: review.OpRequest, Branch: name, FeatureSHA: sha})
		closed, err := closeReviewOfBranch(t.Context(), c, slug, name+"@spike", reason)

		t.Run("nothing is closed", func(t *testing.T) {
			if closed || err != nil {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
		t.Run("the review stays open and in review", func(t *testing.T) {
			st := load(t, c)
			if st.Closed || st.Status != review.StatusInReview {
				t.Errorf("closed %v, status %q", st.Closed, st.Status)
			}
		})
	})

	t.Run("a request that recorded no branch: the tracked branch", func(t *testing.T) {
		t.Parallel()

		c, sha := rig(t)
		reviewtest.Seed(t, c, slug, review.StatusInReview, 1, sha)

		t.Run("the review is closed", func(t *testing.T) {
			closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)
			if !closed || err != nil {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
	})

	t.Run("a request that recorded no branch, another branch in progress", func(t *testing.T) {
		t.Parallel()

		c, sha := rig(t)
		branchtest.Seed(t, c, branch.Op{Branch: name + "@spike"}, branch.StatusInProgress)
		reviewtest.Seed(t, c, slug, review.StatusInReview, 1, sha)
		closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)

		t.Run("nothing is closed: the reviewed branch is a guess", func(t *testing.T) {
			if closed || err != nil {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
		t.Run("the review stays open and in review", func(t *testing.T) {
			st := load(t, c)
			if st.Closed || st.Status != review.StatusInReview {
				t.Errorf("closed %v, status %q", st.Closed, st.Status)
			}
		})
	})

	t.Run("a request that recorded no branch, the branches closed one after the other", func(t *testing.T) {
		t.Parallel()

		// Whatever the order: the review goes with the last branch in progress.
		for _, order := range [][2]string{{name, name + "@spike"}, {name + "@spike", name}} {
			t.Run(order[0]+" first", func(t *testing.T) {
				t.Parallel()

				c, sha := rig(t)
				branchtest.Seed(t, c, branch.Op{Branch: name + "@spike"}, branch.StatusInProgress)
				reviewtest.Seed(t, c, slug, review.StatusInReview, 1, sha)
				end := func(branchName string) (bool, error) {
					if err := branch.SetStatus(t.Context(), c, slug, branchName, branch.StatusClosed); err != nil {
						t.Fatalf("SetStatus: %v", err)
					}

					return closeReviewOfBranch(t.Context(), c, slug, branchName, reason)
				}
				firstClosed, firstErr := end(order[0])
				lastClosed, lastErr := end(order[1])

				t.Run("the first branch leaves the review open", func(t *testing.T) {
					if firstClosed || firstErr != nil {
						t.Errorf("closeReviewOfBranch = %v, %v", firstClosed, firstErr)
					}
				})
				t.Run("the last one closes it", func(t *testing.T) {
					if !lastClosed || lastErr != nil {
						t.Errorf("closeReviewOfBranch = %v, %v", lastClosed, lastErr)
					}
				})
			})
		}
	})

	t.Run("no review", func(t *testing.T) {
		t.Parallel()

		c, _ := rig(t)

		t.Run("nothing is closed", func(t *testing.T) {
			closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)
			if closed || err != nil {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
	})

	t.Run("a review already closed", func(t *testing.T) {
		t.Parallel()

		c, sha := rig(t)
		reviewtest.Seed(t, c, slug, review.StatusApproved, 1, sha)
		add(t, c, review.Op{Type: review.OpClose})
		before, _ := c.ChainTip(t.Context(), git.ReviewRefs, slug)
		closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)

		t.Run("nothing is closed", func(t *testing.T) {
			if closed || err != nil {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
		t.Run("no op is written", func(t *testing.T) {
			if after, _ := c.ChainTip(t.Context(), git.ReviewRefs, slug); after != before || before == "" {
				t.Errorf("chain tip %q, was %q", after, before)
			}
		})
	})

	t.Run("a review in the old blob format", func(t *testing.T) {
		t.Parallel()

		c, _ := newChainRepo(t, "")
		writeLegacyBlob(t, c, slug, `{"status":"in_review","round":1}`)
		mv := exec.CommandContext(t.Context(), "git", "-C", c.WorkingTreeRoot(), "update-ref",
			"refs/zf/reviews/"+slug, "refs/zf/branches/"+slug)
		if out, err := mv.CombinedOutput(); err != nil {
			t.Fatalf("update-ref: %v\n%s", err, out)
		}

		t.Run("the error is ErrLegacyReview", func(t *testing.T) {
			closed, err := closeReviewOfBranch(t.Context(), c, slug, name, reason)
			if closed || !errors.Is(err, review.ErrLegacyReview) {
				t.Fatalf("closeReviewOfBranch = %v, %v", closed, err)
			}
		})
	})
}

// The local branch is built on b2 (b1 under it); side is a commit on b1 that
// the local branch does not hold. Whatever the positions the remote branch
// had before it was forced to x, the base is b2: rebasing from b1 would replay
// b2, which a rewrite dropped.
func TestRewrittenRemote_SeveralPositions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		label string
		// The positions of the remote branch, oldest first, before x.
		positions []string
	}{
		{"pushed b1 then b2", []string{"b1", "b2"}},
		{"at b2, forced back to b1", []string{"b2", "b1"}},
		{"a position the local branch lacks in between", []string{"b2", "side", "b1"}},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()

			c, run := newChainRepo(t, "")
			sha := map[string]string{}
			commit := func(name string) {
				run("commit", "-q", "--allow-empty", "-m", "feat: "+name)
				sha[name] = tipOf(t, c, "HEAD")
			}
			run("checkout", "-q", "-b", "feat")
			commit("b1")
			commit("b2")
			commit("mine")
			run("checkout", "-q", "-b", "side", sha["b1"])
			commit("side")
			run("checkout", "-q", "-b", "rewritten", "main")
			commit("x")
			for _, name := range append(tc.positions, "x") {
				run("update-ref", "refs/remotes/origin/feat", sha[name])
			}

			old, own := RewrittenRemote(t.Context(), c, "feat", "origin/feat")
			if old != sha["b2"] {
				t.Errorf("oldRemote = %s, want b2 %s (b1 is %s)", old, sha["b2"], sha["b1"])
			}
			if !own {
				t.Error("own = false, want true")
			}
		})
	}
}

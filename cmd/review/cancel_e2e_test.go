package review

import (
	"strings"
	"testing"

	reviewpkg "github.com/piprim/git-zf/review"
)

// reviewOf returns the review of issue 77 in the rig's clone.
func reviewOf(t *testing.T, rig *reviewE2ERig) *reviewpkg.State {
	t.Helper()

	st, err := reviewpkg.Load(t.Context(), rig.client, "77")
	if err != nil || st == nil {
		t.Fatalf("Load = %v, %v", st, err)
	}

	return st
}

func TestReviewCancel_InReview(t *testing.T) {
	t.Parallel()

	rig := newReviewE2ERig(t)
	picked := bringRigToInReview(t, rig)
	err := runReviewCancel(t.Context(), rig.deps(), "77")

	t.Run("cancel succeeds", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runReviewCancel: %v", err)
		}
	})
	t.Run("the review is closed", func(t *testing.T) {
		if st := reviewOf(t, rig); !st.Closed {
			t.Errorf("state = %+v, want closed", st)
		}
	})
	t.Run("the round is recorded as changes requested, with the reason", func(t *testing.T) {
		st := reviewOf(t, rig)
		if st.Round != 1 || st.Status != reviewpkg.StatusChangesRequested || st.Comment != cancelReason {
			t.Errorf("round %d, status %q, comment %q", st.Round, st.Status, st.Comment)
		}
	})
	t.Run("the output names the next round", func(t *testing.T) {
		if out := rig.stdout.String(); !strings.Contains(out, "starts round 2") {
			t.Errorf("output lacks the next round:\n%s", out)
		}
	})

	// The reason for the reject op: a close alone would leave the status
	// in_review, and the request below would be refused.
	reqErr := runReviewRequestInteractive(t.Context(), rig.deps(), &scriptedReviewPrompter{Branch: &picked})

	t.Run("a later request is accepted", func(t *testing.T) {
		if reqErr != nil {
			t.Fatalf("runReviewRequestInteractive: %v", reqErr)
		}
	})
	t.Run("it starts round 2, open and in review", func(t *testing.T) {
		st := reviewOf(t, rig)
		if st.Round != 2 || st.Status != reviewpkg.StatusInReview || st.Closed {
			t.Errorf("round %d, status %q, closed %v", st.Round, st.Status, st.Closed)
		}
	})
}

func TestReviewCancel_Approved(t *testing.T) {
	t.Parallel()

	rig := newReviewE2ERig(t)
	bringRigToInReview(t, rig)
	if err := runReviewApprove(t.Context(), rig.deps(), "77"); err != nil {
		t.Fatalf("runReviewApprove: %v", err)
	}
	err := runReviewCancel(t.Context(), rig.deps(), "77")

	t.Run("cancel succeeds", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runReviewCancel: %v", err)
		}
	})
	t.Run("the review is closed and keeps its decision", func(t *testing.T) {
		st := reviewOf(t, rig)
		if !st.Closed || st.Status != reviewpkg.StatusApproved || st.Comment != "" {
			t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
		}
	})
}

func TestReviewCancel_ChangesRequested(t *testing.T) {
	t.Parallel()

	rig := newReviewE2ERig(t)
	bringRigToInReview(t, rig)
	if _, err := runReviewReject(t.Context(), rig.deps(), "77", "needs tests"); err != nil {
		t.Fatalf("runReviewReject: %v", err)
	}
	err := runReviewCancel(t.Context(), rig.deps(), "77")

	t.Run("cancel succeeds", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runReviewCancel: %v", err)
		}
	})
	t.Run("the review is closed and keeps the reviewer's reason alone", func(t *testing.T) {
		st := reviewOf(t, rig)
		if !st.Closed || st.Status != reviewpkg.StatusChangesRequested || st.Comment != "needs tests" {
			t.Errorf("closed %v, status %q, comment %q", st.Closed, st.Status, st.Comment)
		}
	})
}

func TestReviewCancel_NoOpenReview(t *testing.T) {
	t.Parallel()

	t.Run("an issue without a review is refused", func(t *testing.T) {
		t.Parallel()

		rig := newReviewE2ERig(t)
		if err := runReviewCancel(t.Context(), rig.deps(), "77"); err == nil ||
			!strings.Contains(err.Error(), "no open review") {
			t.Errorf("err = %v, want one holding %q", err, "no open review")
		}
	})

	t.Run("a review already canceled is refused", func(t *testing.T) {
		t.Parallel()

		rig := newReviewE2ERig(t)
		bringRigToInReview(t, rig)
		if err := runReviewCancel(t.Context(), rig.deps(), "77"); err != nil {
			t.Fatalf("first cancel: %v", err)
		}
		if err := runReviewCancel(t.Context(), rig.deps(), "77"); err == nil ||
			!strings.Contains(err.Error(), "no open review") {
			t.Errorf("err = %v, want one holding %q", err, "no open review")
		}
	})
}

func TestReviewCancelInteractive(t *testing.T) {
	t.Parallel()

	rig := newReviewE2ERig(t)
	picked := bringRigToInReview(t, rig)
	p := &scriptedReviewPrompter{Branch: &picked}
	err := runReviewCancelInteractive(t.Context(), rig.deps(), p)

	t.Run("the picker offers the open review", func(t *testing.T) {
		if len(p.Offered) != 1 || p.Offered[0].IssueSlug != "77" {
			t.Errorf("offered = %+v", p.Offered)
		}
	})
	t.Run("the picked review is canceled", func(t *testing.T) {
		if err != nil {
			t.Fatalf("runReviewCancelInteractive: %v", err)
		}
		if st := reviewOf(t, rig); !st.Closed {
			t.Errorf("state = %+v, want closed", st)
		}
	})

	rig.stdout.Reset()
	p.Offered = nil
	err = runReviewCancelInteractive(t.Context(), rig.deps(), p)

	t.Run("with nothing open the picker is not shown", func(t *testing.T) {
		if err != nil || p.Offered != nil || !strings.Contains(rig.stdout.String(), "No open review.") {
			t.Errorf("err = %v, offered = %+v, output:\n%s", err, p.Offered, rig.stdout.String())
		}
	})
}

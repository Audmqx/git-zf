package branch

import (
	"context"
	"fmt"

	"github.com/piprim/git-zf/cmd/issueflow"
	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/review"
)

// The comment a round still in review gets when its branch ends without a
// merge by git zf issue close.
const (
	reasonMergedOutside = "Branch merged outside git-zf"
	reasonClosedOutside = "Branch closed outside git-zf"
)

// endedBranch is a branch a command just recorded as merged or closed. base
// is set for a branch found merged into it: its review is closed only when
// the commit submitted is in base too.
type endedBranch struct{ slug, name, reason, base string }

// closeReviews closes the open review of every ended branch, so that none
// stays open on a branch nobody works on. Best effort: the branches are
// recorded already, so a failure is a warning.
func closeReviews(ctx context.Context, client *git.Client, ended []endedBranch) {
	if len(ended) == 0 {
		return
	}

	// CloseReview decides from the state it is given: read the reviewer's
	// latest decision first.
	if err := review.Sync(ctx, client); err != nil {
		fmt.Fprintf(client.IO().Err, "warning: sync review refs: %v\n", err)
	}

	for _, e := range ended {
		st, err := issueflow.ReviewOfBranch(ctx, client, e.slug, e.name)
		if err != nil {
			fmt.Fprintf(client.IO().Err, "warning: close review of issue %q: %v\n", e.slug, err)

			continue
		}
		if st == nil {
			continue
		}
		if e.base != "" && !reviewLanded(ctx, client, st, e.base) {
			fmt.Fprintf(client.IO().Out,
				"Review of issue %q left open: the commit it covers is not in %s.\n", e.slug, e.base)

			continue
		}

		if err := issueflow.CloseReview(ctx, client, st, e.reason); err != nil {
			fmt.Fprintf(client.IO().Err, "warning: close review of issue %q: %v\n", e.slug, err)

			continue
		}
		fmt.Fprintf(client.IO().Out, "Review of issue %q closed: %s.\n", e.slug, e.reason)
	}
}

// reviewLanded reports whether the commit st's round covers is in base.
// "Merged" for prune is "the local tip is in base", which a local branch with
// no commit of its own also is: the work may be on another machine, and its
// review alive.
func reviewLanded(ctx context.Context, client *git.Client, st *review.State, base string) bool {
	baseTip, err := client.ResolveBranchRef(base)
	if err != nil || !client.HasCommit(ctx, st.FeatureSHA) {
		return false
	}
	landed, err := client.IsAncestor(ctx, st.FeatureSHA, baseTip.String())

	return err == nil && landed
}

package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/piprim/git-zf/branch"
	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/review"
)

// BranchNameForIssue returns the name of issueSlug's most recent tracked
// branch, or "" when the issue has none (a ref in the old blob format counts
// as none).
func BranchNameForIssue(ctx context.Context, c *git.Client, issueSlug string) (string, error) {
	st, err := branch.Load(ctx, c, issueSlug)
	if (err == nil && st == nil) || errors.Is(err, branch.ErrLegacyBranch) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("list branches: %w", err)
	}

	if rows := branch.Rows([]branch.State{*st}, branch.StatusAll); len(rows) > 0 {
		return rows[0].BranchName, nil
	}

	return "", nil
}

// ReviewedBranch returns the branch st's round reviews: the one its request
// recorded, else (a request written before the field existed) the issue's
// most recent tracked branch.
func ReviewedBranch(ctx context.Context, c *git.Client, st *review.State) (string, error) {
	if st.Branch != "" {
		return st.Branch, nil
	}

	return BranchNameForIssue(ctx, c, st.Slug)
}

// RemoteRelation is how a local branch stands against its remote one.
type RemoteRelation int

const (
	RemoteNoRemote     RemoteRelation = iota // the clone has no remote
	RemoteNotPushed                          // a remote, but the branch is not on it
	RemoteLocalMissing                       // on the remote, no local branch
	RemoteSame
	RemoteLocalAhead
	RemoteBehind
	RemoteDiverged
)

// RemoteOf compares refs/heads/<branchName> with
// refs/remotes/<remote>/<branchName>. remoteRef is "<remote>/<branchName>"
// whenever the clone has a remote, even for RemoteNotPushed (messages name
// it); "" for RemoteNoRemote. It reads refs only: no fetch. A branch that is
// neither local nor on the remote is RemoteNotPushed.
func RemoteOf(ctx context.Context, c *git.Client, branchName string) (rel RemoteRelation, remoteRef string, err error) {
	remote, err := c.Remote()
	if err != nil {
		return RemoteNoRemote, "", fmt.Errorf("resolve remote: %w", err)
	}
	if remote == "" {
		return RemoteNoRemote, "", nil
	}

	remoteRef = remote + "/" + branchName
	fullRemote, fullLocal := "refs/remotes/"+remoteRef, "refs/heads/"+branchName
	remoteTip, err := c.ResolveRef(fullRemote)
	if err != nil {
		return RemoteNotPushed, remoteRef, nil //nolint:nilerr // no such ref: not pushed
	}
	localTip, err := c.ResolveRef(fullLocal)
	if err != nil {
		return RemoteLocalMissing, remoteRef, nil //nolint:nilerr // no such ref: no local branch
	}
	if localTip == remoteTip {
		return RemoteSame, remoteRef, nil
	}

	ahead, err := c.IsAncestor(ctx, fullRemote, fullLocal)
	if err != nil {
		return RemoteDiverged, remoteRef, err //nolint:wrapcheck // names the command
	}
	if ahead {
		return RemoteLocalAhead, remoteRef, nil
	}
	behind, err := c.IsAncestor(ctx, fullLocal, fullRemote)
	if err != nil {
		return RemoteDiverged, remoteRef, err //nolint:wrapcheck // names the command
	}
	if behind {
		return RemoteBehind, remoteRef, nil
	}

	return RemoteDiverged, remoteRef, nil
}

// maxRefLog bounds the reflog entries RewrittenRemote looks at.
const maxRefLog = 50

// RewrittenRemote tells a remote branch that was rewritten (a forced push)
// from one that only gained commits, for a local branch that diverged from
// it. It reads the reflog of the remote-tracking ref, so it knows only what
// this clone fetched or pushed. oldRemote is "" when nothing shows a rewrite;
// otherwise it is a position the remote branch once had and no longer
// contains, and own says whether the local branch holds commits on top of it
// (false: the local branch is an old copy, nothing in it is the user's alone).
func RewrittenRemote(ctx context.Context, c *git.Client, name, remoteRef string) (oldRemote string, own bool) {
	local, remote := "refs/heads/"+name, "refs/remotes/"+remoteRef
	// ponytail: up to three git processes per entry; batch with rev-list if a
	// tracking ref's reflog ever gets long enough to matter.
	entries := c.RefLog(ctx, remote)
	entries = entries[:min(len(entries), maxRefLog)]

	// The local branch is contained in an old position: an old copy. It is
	// not contained in the remote branch, so that position is gone from it.
	for _, old := range entries {
		if in, _ := c.IsAncestor(ctx, local, old); in {
			return old, false
		}
	}
	// The local branch is built on an old position the remote no longer holds.
	// After several rewrites more than one entry matches: the one containing
	// the others is the closest to the local tip, and rebasing from any other
	// would replay commits a rewrite dropped. (Of two unrelated ones, merged
	// in the local branch, the newest stays.) An entry containing one that is
	// gone from the remote is gone from it too: only the first match asks.
	for _, old := range entries {
		if oldRemote == "" {
			if kept, err := c.IsAncestor(ctx, old, remote); err != nil || kept {
				continue
			}
		} else if above, _ := c.IsAncestor(ctx, oldRemote, old); !above {
			continue
		}
		if under, _ := c.IsAncestor(ctx, old, local); under {
			oldRemote = old
		}
	}
	// A scan cut short may have missed the closest position.
	if ctx.Err() != nil {
		return "", false
	}

	return oldRemote, oldRemote != ""
}

// What rule A refuses. The errors returned wrap these with the message the
// user reads.
var (
	ErrApprovalMissing      = errors.New("approved commit not in this clone")
	ErrApprovedAhead        = errors.New("approved commit is ahead of the local branch")
	ErrCommitsAfterApproval = errors.New("commits made after the approval")
	ErrNotApprovedBranch    = errors.New("local branch is not the approved one")
	ErrApprovalsDiverged    = errors.New("approvals name diverged commits")
)

// shortLen is how much of a SHA a message shows.
const shortLen = 10

func shortSHA(sha string) string { return sha[:min(len(sha), shortLen)] }

// ApprovedCommit returns the approved_sha that contains every other one of
// the round. Several approvals may name it (two reviewers on one commit): the
// caller checks signatures over all of those. Its errors carry the message
// the user reads: ErrApprovalMissing when a SHA is empty or not in the clone,
// ErrApprovalsDiverged when none contains the others.
func ApprovedCommit(ctx context.Context, c *git.Client, approvals []review.Approval) (approvedSHA string, err error) {
	if len(approvals) == 0 {
		return "", fmt.Errorf("%w: the review holds no approval", ErrApprovalMissing)
	}
	for _, a := range approvals {
		if !c.HasCommit(ctx, a.ApprovedSHA) {
			return "", fmt.Errorf("%w (%q): fetch the branch first", ErrApprovalMissing, shortSHA(a.ApprovedSHA))
		}
	}

	// A handful of approvals at most: every pair is cheap.
	for _, candidate := range approvals {
		containsAll := true
		for _, other := range approvals {
			ok, err := c.IsAncestor(ctx, other.ApprovedSHA, candidate.ApprovedSHA)
			if err != nil {
				return "", err //nolint:wrapcheck // names the command
			}
			if !ok {
				containsAll = false

				break
			}
		}
		if containsAll {
			return candidate.ApprovedSHA, nil
		}
	}

	return "", fmt.Errorf("%w: run git zf review request for a new round", ErrApprovalsDiverged)
}

// CheckApprovedTip applies rule A to branchName's local tip: nil means the
// tip is approvedSHA. Its errors wrap the sentinels above with the message.
func CheckApprovedTip(ctx context.Context, c *git.Client, branchName, approvedSHA string) error {
	short := shortSHA(approvedSHA)
	// First, and explicitly: IsAncestor errors on a missing object.
	if !c.HasCommit(ctx, approvedSHA) {
		return fmt.Errorf("%w (%s): fetch the branch first", ErrApprovalMissing, short)
	}

	tip, err := c.ResolveRef("refs/heads/" + branchName)
	if err != nil {
		return fmt.Errorf("resolve %q: %w", branchName, err)
	}
	if tip.String() == approvedSHA {
		return nil
	}

	behind, err := c.IsAncestor(ctx, tip.String(), approvedSHA)
	if err != nil {
		return err //nolint:wrapcheck // names the command
	}
	if behind {
		return fmt.Errorf("%w %q: move to it with git merge --ff-only %s", ErrApprovedAhead, branchName, short)
	}
	after, err := c.IsAncestor(ctx, approvedSHA, tip.String())
	if err != nil {
		return err //nolint:wrapcheck // names the command
	}
	if after {
		return fmt.Errorf("%w of %s on %q: run git zf review request for a new round",
			ErrCommitsAfterApproval, short, branchName)
	}

	return fmt.Errorf("%w: %q is not at the approved commit %s", ErrNotApprovedBranch, branchName, short)
}

// CloseReview closes st's review, whatever its status, and pushes it. A
// review still in review is rejected first, with reason as the comment: a
// close op alone would leave the status in_review, and Fold ignores a request
// made on top of that as a duplicate. After the reject, a later `git zf review
// request` starts the next round on every binary, old ones included.
//
// The caller must have synced the reviews (review.Sync) before loading st. A
// reject wins over an approve in the fold: written from a stale in_review
// state, it would cancel an approval the remote already holds.
//
// A push that fails is a warning on Err: the ops are written, and the next
// sync sends them.
func CloseReview(ctx context.Context, c *git.Client, st *review.State, reason string) error {
	ops := []*review.Op{{Type: review.OpClose}}
	if st.Status == review.StatusInReview {
		ops = []*review.Op{{Type: review.OpReject, Round: st.Round, Comment: reason}, ops[0]}
	}
	for _, op := range ops {
		if err := review.Append(ctx, c, st.Slug, op, false); err != nil {
			return fmt.Errorf("write review ref: %w", err)
		}
	}

	if err := review.Push(ctx, c, st.Slug); err != nil {
		fmt.Fprintf(c.IO().Err, "warning: push review ref: %v\n", err)
	}

	return nil
}

// ReviewOfBranch returns the open review of slug that ends with branchName,
// nil when there is none: no review, a closed one, or one of another branch
// (a variant of the reviewed branch takes no review with it). A request that
// recorded no branch names none: its review ends with the issue's last branch
// in progress, whichever it is. The caller syncs the reviews first, then
// closes the review with CloseReview.
func ReviewOfBranch(ctx context.Context, c *git.Client, slug, branchName string) (*review.State, error) {
	st, err := review.Load(ctx, c, slug)
	if err != nil {
		return nil, fmt.Errorf("read review ref: %w", err)
	}
	if st == nil || st.Closed || st.Status == "" {
		return nil, nil //nolint:nilnil // no open review is not an error
	}

	if st.Branch != "" {
		if st.Branch != branchName {
			return nil, nil //nolint:nilnil // the review of another branch
		}

		return st, nil
	}

	others, err := othersInProgress(ctx, c, slug, branchName)
	if err != nil || others {
		return nil, err
	}

	return st, nil
}

// othersInProgress reports whether issueSlug has a branch in progress other
// than branchName.
func othersInProgress(ctx context.Context, c *git.Client, issueSlug, branchName string) (bool, error) {
	st, err := branch.Load(ctx, c, issueSlug)
	if (err == nil && st == nil) || errors.Is(err, branch.ErrLegacyBranch) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("list branches: %w", err)
	}

	rows := branch.Rows([]branch.State{*st}, branch.StatusInProgress)

	return slices.ContainsFunc(rows, func(r branch.Row) bool { return r.BranchName != branchName }), nil
}

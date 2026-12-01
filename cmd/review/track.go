package review

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/piprim/git-zf/branch"
	"github.com/piprim/git-zf/cmd/issueflow"
	"github.com/piprim/git-zf/config"
	"github.com/piprim/git-zf/git"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// TrackCmd returns the cobra command for both `git zf review track` and
// `git zf issue track`. Both command groups call this constructor — one
// implementation, two aliases in different namespaces.
func TrackCmd(appConfig *config.AppConfig) *cobra.Command {
	return &cobra.Command{
		Use:   "track",
		Short: "Track the current branch with git-zf (for branches created with plain git checkout)",
		Long: `Register the current branch without creating a new branch: it is recorded
as in progress for its issue.

Use this when you checked out a branch with plain 'git checkout' instead of
'git zf issue start'.

A branch with a free name (feat/login) opens a form that asks its issue. When
the branch is on the remote it keeps its name and is recorded under it;
otherwise it is renamed <ID>@<type>@<slug>.

  git checkout -b X.2@feat@part-two origin/X.2@feat@part-two
  git zf review track
  git zf review request`,
		Args: cobra.NoArgs,
		RunE: withDeps(appConfig, func(ctx context.Context, deps reviewDeps) error {
			// No terminal, no form: a free-named branch is refused.
			var sp issueflow.StartPrompter
			if term.IsTerminal(int(os.Stdin.Fd())) {
				sp = issueflow.NewHuhStartPrompter()
			}

			return runTrack(ctx, deps, sp)
		}),
	}
}

// runTrack tracks the current branch. sp answers the form a free-named branch
// needs; nil (no terminal) refuses such a branch.
func runTrack(ctx context.Context, deps reviewDeps, sp issueflow.StartPrompter) error {
	currentBranch, err := deps.client.CurrentBranch()
	if err != nil {
		return fmt.Errorf("get current branch: %w", err)
	}

	// go-git reports a detached HEAD as the branch name "HEAD".
	if currentBranch == "" || currentBranch == "HEAD" {
		return errors.New("checkout a branch before tracking it (HEAD is detached)")
	}

	if err := trackBranch(ctx, deps, currentBranch); errors.Is(err, ErrNotTrackable) {
		if sp != nil {
			//nolint:wrapcheck // words it; huh.ErrUserAborted must stay detectable
			return issueflow.TrackPlain(ctx, deps.client, deps.cfg, sp, currentBranch)
		}

		return fmt.Errorf(
			"current branch %q does not match the git-zf naming convention\n"+
				"(expected <ID>@<type>@<slug>)",
			currentBranch)
	} else if err != nil {
		return err
	}

	return nil
}

// ErrNotTrackable is TrackBranch's answer for a name that is not
// <id>@<type>@<slug>.
var ErrNotTrackable = errors.New("branch name is not <id>@<type>@<slug>")

// TrackBranch records name as review track does for the current branch: a
// feature branch is recorded in progress (a closed one reopened), any other
// name is ErrNotTrackable.
func TrackBranch(ctx context.Context, cfg *config.AppConfig, client *git.Client, name string) error {
	return trackBranch(ctx, newReviewDeps(client, cfg), name)
}

func trackBranch(ctx context.Context, deps reviewDeps, name string) error {
	if b, err := branch.Parse(name); err == nil {
		return runTrackDeveloper(ctx, deps, name, b)
	}

	return ErrNotTrackable
}

// runTrackDeveloper records a feature branch that was checked out with plain
// git as an in-progress branch of its issue.
func runTrackDeveloper(ctx context.Context, deps reviewDeps, branchName string, b *branch.Branch) error {
	// Idempotency: check if already tracked. The chains are fetched first:
	// another clone may have tracked or closed the branch. A closed branch is
	// tracked again below: checking it out and running track is how its owner
	// reopens a branch that a prune closed.
	fetchBranchRefs(ctx, deps)
	if _, e, err := branch.Find(ctx, deps.client, branchName); err != nil {
		return fmt.Errorf("list branches: %w", err)
	} else if e != nil && e.Status != branch.StatusClosed {
		fmt.Fprintf(deps.client.IO().Out,
			"Branch %q is already tracked (status: %s).\n", branchName, e.Status)

		return nil
	}

	// The title is derived from the branch name. A ref in the old blob format
	// is replaced, keeping its parent and tracker type.
	op := &branch.Op{Branch: branchName, BranchType: b.Type(), Title: branch.TitleFromName(branchName)}
	if err := branch.Start(ctx, deps.client, b.IssueID(), op); err != nil {
		return fmt.Errorf("track branch: %w", err)
	}
	if err := branch.Push(ctx, deps.client, b.IssueID()); err != nil {
		fmt.Fprintf(deps.client.IO().Err, "warning: push branch ref: %v\n", err)
	}

	fmt.Fprintf(deps.client.IO().Out,
		"Branch %q is now tracked (issue %s, type %s).\n"+
			"You can run 'git zf review request'\n",
		branchName, b.IssueID(), b.Type())

	return nil
}

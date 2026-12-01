package branch

import (
	"context"
	"errors"

	"github.com/piprim/git-zf/cmd/issueflow"
	"github.com/piprim/git-zf/cmd/review"
)

// trackBranch is the table's track entry: a git-zf name goes through
// review.TrackBranch, any other name through issueflow.TrackPlain and the
// branch new form.
func trackBranch(ctx context.Context, d tableDeps, sp issueflow.StartPrompter, name string) error {
	err := review.TrackBranch(ctx, d.cfg, d.client, name)
	if errors.Is(err, review.ErrNotTrackable) {
		return issueflow.TrackPlain(ctx, d.client, d.cfg, sp, name) //nolint:wrapcheck // words it, keeps huh.ErrUserAborted
	}

	return err //nolint:wrapcheck // the review package words it
}

package issueflow

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/piprim/git-zf/branch"
	"github.com/piprim/git-zf/config"
	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/issue"
)

// defaultIssueIDPattern matches a leading issue ID at the start of a branch name.
// First non-empty capture wins.
//
//	Pattern A: leading numeric ID before a delimiter      ([0-9]+)[-@_|+=.]
//	Pattern B: alphanumeric ID before @ or |              ([^@|]+)[@|]
//
// Intentionally narrow for v1. Lift to AppConfig.Branch.IssueIDPattern in a
// follow-up if user-extensibility is needed.
var defaultIssueIDPattern = regexp.MustCompile(`^(?:(\d+)[-@_|+=.]|([^@|]+)[@|]).+`)

// ExtractIssueID returns the first non-empty regex capture from name.
// Returns ("", false) if the name does not match the pattern.
func ExtractIssueID(name string) (string, bool) {
	m := defaultIssueIDPattern.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}

	for _, g := range m[1:] {
		if g != "" {
			return g, true
		}
	}

	return "", false
}

// validID reports whether id can name a branch chain and the first segment of
// a branch name: no path, no segment separator, no space.
func validID(id string) bool {
	return !strings.ContainsAny(id, "/@") && !strings.ContainsFunc(id, unicode.IsSpace)
}

// trackBound is TrackPlain for a name the entry e of st already binds: nothing
// to do for a branch in progress, a closed one is reopened.
func trackBound(ctx context.Context, c *git.Client, st *branch.State, e *branch.Entry) error {
	if e.Status == branch.StatusInProgress {
		fmt.Fprintf(c.IO().Out, "Branch %q is already tracked (issue %s).\n", e.Name, st.Slug)

		return nil
	}
	if err := branch.Start(ctx, c, st.Slug, &branch.Op{Branch: e.Name, BranchType: e.Type}); err != nil {
		return fmt.Errorf("track branch: %w", err)
	}
	if err := branch.Push(ctx, c, st.Slug); err != nil {
		fmt.Fprintf(c.IO().Err, "warning: push branch ref: %v\n", err)
	}
	fmt.Fprintf(c.IO().Out, "Branch %q is tracked again (issue %s).\n", e.Name, st.Slug)

	return nil
}

// askIssue opens the branch new form for the branch called name, with the
// leading issue ID of the name when the form would accept it. A nil issue is
// a form left without an answer.
func askIssue(ctx context.Context, cfg *config.AppConfig, sp StartPrompter, name string) (*issue.Issue, error) {
	var types []string
	for _, ct := range cfg.CommitTypes {
		types = append(types, ct.Name)
	}
	id, _ := ExtractIssueID(name)
	if !validID(id) {
		id = ""
	}

	got, err := sp.PickIssueFromUser(ctx, id, branch.TitleFromName(name), types)
	if err != nil {
		return nil, err //nolint:wrapcheck // huh.ErrUserAborted must stay detectable
	}
	if got != nil && !validID(got.ID) {
		return nil, fmt.Errorf("issue ID %q cannot hold '/', '@' or a space", got.ID)
	}

	return got, nil
}

// renameToIssue renames the branch called name to <slug>@<type>@<subject> and
// returns the new name.
func renameToIssue(ctx context.Context, c *git.Client, name, slug string, got *issue.Issue) (string, error) {
	b, err := branch.New(slug, got.Type, got.Subject, "")
	if err != nil {
		return "", fmt.Errorf("branch name: %w", err)
	}
	if exists, err := c.BranchExists(b.Name()); err != nil || exists {
		return "", fmt.Errorf("branch %q already exists", b.Name())
	}
	if err := c.RenameBranch(ctx, name, b.Name()); err != nil {
		return "", err //nolint:wrapcheck // names both branches
	}

	return b.Name(), nil
}

// publishMinted saves and pushes the repo issue prepared for the branch; a
// failure is a warning, the branch is tracked all the same.
func publishMinted(ctx context.Context, c *git.Client, recID string) {
	if err := issue.Publish(ctx, c, recID); err != nil {
		fmt.Fprintf(c.IO().Err, "warning: branch tracked but the repo issue could not be saved: %v\n", err)
	} else if err := issue.Push(ctx, c, recID); err != nil {
		fmt.Fprintf(c.IO().Err,
			"warning: issue saved locally but not pushed (run `git zf issue sync` later): %v\n", err)
	}
}

// onRemote reports whether the branch called name is on the remote: what the
// remote has now, by exact name. A remote that does not answer leaves the
// last fetch: a branch it had then is on it (recorded under its own name,
// nothing is renamed, so no harm if it is gone since). One never seen there
// is an error: read as "not there", a branch that is there would be renamed.
func onRemote(ctx context.Context, c *git.Client, name string) (bool, error) {
	names, err := c.LsRemoteBranches(ctx)
	if err == nil {
		return names[name], nil
	}

	remote, _ := c.Remote()
	if _, rerr := c.ResolveRef("refs/remotes/" + remote + "/" + name); rerr == nil {
		return true, nil
	}

	return false, fmt.Errorf("cannot tell whether %q is on the remote, nothing was changed: %w", name, err)
}

// TrackPlain records a free-named branch in progress after the branch new
// form. A branch that is not on the remote is renamed <id>@<type>@<slug>; one
// that is there keeps its name (a rename would leave the old name on the
// remote) and is recorded under it. An empty ID mints a repo issue: prepared
// before the rename (nothing left behind on an abort), published after it.
//
// A name a record already binds opens no form: in progress, nothing is done;
// closed, the record is reopened. A name merged once is bound by nothing
// (branch.Bound): it is tracked anew.
func TrackPlain(ctx context.Context, c *git.Client, cfg *config.AppConfig, sp StartPrompter, name string) error {
	// A detached HEAD reads as the branch "HEAD".
	if name == "" || name == "HEAD" {
		return errors.New("checkout a branch before tracking it (HEAD is detached)")
	}

	base := cfg.Branch.Base
	if base == "" {
		base, _ = c.DefaultBaseBranch()
	}
	if base == name {
		return fmt.Errorf("branch %q is the base branch: it is not tracked", name)
	}

	// Another clone may have tracked or closed the branch.
	if err := branch.Fetch(ctx, c); err != nil {
		fmt.Fprintf(c.IO().Err, "warning: fetch branch refs: %v\n", err)
	}
	st, e, err := branch.Find(ctx, c, name)
	if err != nil {
		return fmt.Errorf("list branches: %w", err)
	}
	if e != nil {
		return trackBound(ctx, c, st, e)
	}

	inPlace, err := onRemote(ctx, c, name)
	if err != nil {
		return err
	}

	got, err := askIssue(ctx, cfg, sp, name)
	if err != nil || got == nil {
		return err
	}

	slug, recID := got.ID, ""
	if slug == "" {
		if recID, err = issue.Prepare(ctx, c, issue.NewIssue{Title: got.Subject, BranchType: got.Type}); err != nil {
			return fmt.Errorf("prepare repo issue: %w", err)
		}
		slug = (&issue.Record{ID: recID}).DisplayID()
	}

	recorded := name
	if !inPlace {
		if recorded, err = renameToIssue(ctx, c, name, slug, got); err != nil {
			return err
		}
	}

	if recID != "" {
		publishMinted(ctx, c, recID)
	}

	op := &branch.Op{Branch: recorded, BranchType: got.Type, Title: got.Subject, IssueID: recID}
	if err := branch.Start(ctx, c, slug, op); err != nil {
		return fmt.Errorf("track branch: %w", err)
	}
	if err := branch.Push(ctx, c, slug); err != nil {
		fmt.Fprintf(c.IO().Err, "warning: push branch ref: %v\n", err)
	}
	if inPlace {
		remote, _ := c.Remote()
		fmt.Fprintf(c.IO().Out,
			"Branch %q tracked under its own name (issue %s): it is on %s, where a rename would leave the old name.\n",
			name, slug, remote)

		return nil
	}
	fmt.Fprintf(c.IO().Out, "Branch %q renamed to %q and tracked (issue %s).\n", name, recorded, slug)

	return nil
}

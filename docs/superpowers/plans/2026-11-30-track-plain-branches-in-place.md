# Track Plain-Named Remote Branches In Place — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A branch a teammate pushed with plain git under a free name (`feat/login`, `42-login`) can be tracked, reviewed and closed by git-zf without being renamed.

**Architecture:** The branch chain already stores any name (`branch.Entry.Name`) under an issue slug; only the code that derives the slug *from the name* (`branch.Parse`) shuts plain names out. Five places change: `branch.Find` scans the chains for a name that does not parse, the review fold keeps a ref-safe plain name, the track flow (moved to `issueflow.TrackPlain`, shared by the branch table and `review track`) records a branch that is on the remote under its own name, and `currentIssueSlug` / `mergeFetched` fall back to `branch.Find`.

**Tech Stack:** Go (run through `mise exec -- go …`), real on-disk repos in tests, no new dependency.

**Spec:** `asymmetric-review.md` — "Gap 4 / Option 4A" and "Step 5 (Optional slice)". Steps 1–4 are in `git log` (`664c6bf`, `b5b1a1c`, `52e1eb0`, `3d1aaaa`).

## Global Constraints

- A branch that parses as `<ID>@<type>@<slug>[@<variant>]` behaves exactly as today everywhere. Only names that do **not** parse take the new paths.
- A plain branch that is **not** on the remote is still renamed to `<id>@<type>@<slug>` (today's `trackPlain`). In place is for a branch that is on the remote only: renaming it would leave the old name there.
- No op type, no op field, no `OpVersion` bump. An older binary folds a review request naming a plain branch to `Branch == ""` and falls back to the issue's most recent tracked branch (`issueflow.BranchNameForIssue`): the same branch.
- Non-goal (from the spec): an older binary's `branch merge` does not know a plain-named tracked branch and will merge it past the review. Not preventable client-side.
- Tests: every assertion or scenario in a named `t.Run` (user's global rule). Seed chains with `branchtest` / `reviewtest`, never by writing refs by hand.
- GitNexus (CLAUDE.md): the index is not registered right now (`No indexed repositories`). Before the first edit run `node .gitnexus/run.cjs analyze --index-only`, then `impact … --direction upstream` on each symbol a task edits, and `detect-changes --scope all` before each checkpoint. Callers found by text search while planning, to compare against:
  - `branch.Find`: `cmd/branch/close.go:54`, `cmd/branch/pr.go:86`, `cmd/review/track.go:80`
  - `reviewedBranch`: `review/record.go:191` (`apply`) only
  - `trackPlain`: `cmd/branch/track.go:21` + `cmd/branch/track_e2e_test.go`
  - `extractIssueID`: `cmd/branch/prune_tracker.go:103` + `prune_tracker_test.go:32`
  - `currentIssueSlug`: 7 pickers in `cmd/review` (`request`, `start`, `approve`, `reject`, `cancel`, `sync`, `status_cmd`)
  - `mergeFetched`: `runMergeSource` and `runMerge` in `cmd/branch/merge.go`
- Commits: the user commits themselves. Each task ends with a checkpoint (tests green, `detect-changes`, a suggested message), not a `git commit`.

## Review Focus

Inputs the spec implies but does not spell out; each has its test in the task named.

1. **One plain name on two chains** (two clones tracked `feat/login` offline under different IDs, or the name was merged once and is reused): `branch.Find` and `branch.TableRows` must return the record in progress, not the merged one, whichever op sorts first (op times have a 1-second resolution). A merged record leaves a plain name free everywhere: the table shows the branch plain, `TrackPlain` asks its new issue, the pull request draft and the home screen do not show the old issue. → Tasks 1, 3 and 7.
2. **An ID that cannot name a chain**: `feat/login@v2` prefills the ID `feat/login`; a typed `a@b` would parse back as another issue. `TrackPlain` refuses an ID holding `/`, `@` or a space before anything is written or renamed. → Task 3.
3. **A hostile branch name in a request op** now that the `<ID>@<type>@<slug>` filter is gone for plain names: `-x`, `a..b`, `x@{1}`, a control character must still fold to `""`, and a *parseable* name of another issue must still be ignored. → Task 2.
4. **A merged plain-named record whose name an untracked branch reuses**: `branch merge` must merge it, not send the user to `issue close`. → Task 5.
5. **`git zf review track` on a plain branch without a terminal** (a script): the naming-convention error of today, never a form. → Task 4.

## File Structure

| File | Change |
| --- | --- |
| `branch/record.go` | `Bound`: the one rule for the record that binds a name |
| `branch/repo.go` | `Find` scans the chains (`List` + `Bound`) for a name that does not parse |
| `branch/table.go` | `TableRows` binds a name to its record through `Bound` |
| `branch/branchtest/branchtest.go` | `SeedAs` (explicit slug); `Seed` delegates |
| `review/record.go` | `reviewedBranch` keeps a ref-safe plain name |
| `cmd/issueflow/track.go` (new) | `TrackPlain`, `ExtractIssueID` (both moved from `cmd/branch`) |
| `cmd/branch/track.go` | `trackBranch` calls `issueflow.TrackPlain`; `trackPlain` deleted |
| `cmd/branch/prune_tracker.go` | uses `issueflow.ExtractIssueID`; regexp and func deleted |
| `cmd/review/track.go` | `runTrack` hands a plain branch to `issueflow.TrackPlain` |
| `cmd/review/deps.go` | `currentIssueSlug(ctx, client)` falls back to `branch.Find` |
| `cmd/branch/merge.go` | `mergeFetched` refuses a plain-named branch tracked in progress |
| `cmd/commit/commit.go` | `issueHintFromClient` falls back to `branch.Find` |
| `cmd/branch/pr.go` | `PullRequestDraftFor` prefills from a plain name's record only when in progress |
| `cmd/home_data.go` | `branchIssue` goes through `branch.Bound` |
| `CLAUDE.md` | the three sections that describe this behavior |

---

### Task 1: one rule for "the record that binds a branch name" — `branch.Bound`, `Find`, `TableRows`

A plain name can be recorded on several chains (tracked offline twice, or reused after a merge). Every reader must answer the same way, so the rule lives in one pure function and `Find`, `TableRows` and the home screen (Task 6) go through it.

**The rule — `Bound(states, name)`:**
1. an entry in progress, if any chain has one (several: the first in `states` order);
2. else the first entry of that name in `states` order, **skipping** — not stopping at — every entry that is `StatusMerged` when `name` does not `Parse`: a merged record leaves a plain name free (`spike`, `hotfix` get reused; a git-zf name does not), so an earlier merged chain must not hide a later closed one;
3. else nil.

So for a plain name: in progress → bound; closed → bound (track reopens it); merged → not bound, the branch is plain again. The price: a merged plain-named branch that was not deleted reads as a plain branch.

**Files:**
- Modify: `branch/record.go` (`Bound`), `branch/repo.go:144-167` (`Find`), `branch/table.go:26-31` (`TableRows`)
- Modify: `branch/branchtest/branchtest.go` (`SeedAs`)
- Test: `branch/record_test.go`, `branch/repo_test.go`, `branch/table_test.go`

**Interfaces:**
- Produces: `branch.Bound(states []State, name string) (*State, *Entry)` — pure; pointers into `states`.
- Produces: `branch.Find(ctx, c, name) (*State, *Entry, error)` — unchanged signature and unchanged for a name that parses (one `Load` of its own chain); for a name `Parse` rejects: `List` then `Bound`.
- Produces: `branchtest.SeedAs(t testing.TB, c *git.Client, slug string, op branch.Op, status string)` — `Seed` with the slug given instead of read from the name; `op.BranchType` is used as given.

- [ ] **Step 1: Write the failing test of the rule** in `branch/record_test.go` (pure: build the states by hand). The merged or closed chain always comes **first** in `states` (slug `A1`), the one in progress second (`B2`): a "first match" implementation must fail.

```go
func TestBound(t *testing.T) {
	entry := func(name, status string) Entry { return Entry{Name: name, Status: status} }
	states := []State{
		{Slug: "A1", Entries: []Entry{entry("spike", StatusMerged), entry("shut", StatusClosed), entry("done", StatusMerged), entry("9@feat@x", StatusMerged)}},
		{Slug: "B2", Entries: []Entry{entry("spike", StatusInProgress)}},
		{Slug: "C3", Entries: []Entry{entry("done2", StatusMerged)}},
		{Slug: "D4", Entries: []Entry{entry("done2", StatusClosed)}},
	}
	for _, tc := range []struct{ name, branch, wantSlug, wantStatus string }{
		{"the record in progress wins over an earlier merged one", "spike", "B2", StatusInProgress},
		{"a closed record binds a plain name", "shut", "A1", StatusClosed},
		{"a merged record leaves a plain name free", "done", "", ""},
		{"an earlier merged record does not hide a later closed one", "done2", "D4", StatusClosed},
		{"a merged record keeps a git-zf name", "9@feat@x", "A1", StatusMerged},
		{"a name no chain records", "nope", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, e := Bound(states, tc.branch)
			// wantSlug == "" → st == nil && e == nil; else st.Slug, e.Status as given
		})
	}
}
```

- [ ] **Step 2: Run** — `mise exec -- go test ./branch/... -run "TestBound" -v` → FAIL (`Bound` undefined).

- [ ] **Step 3: Implement `Bound`** in `branch/record.go`, next to `Rows`.

- [ ] **Step 4: Write the failing `Find` test** in `branch/repo_test.go`. The file is `package branch`: seed with its `mustStart(t, c, slug, Op{…})` and `SetStatus`, not with `branchtest` (import cycle).

```go
func TestFind_PlainName(t *testing.T) {
	// mustStart "A1" {Branch: "spike", BranchType: "feat"}, then SetStatus(…, "A1", "spike", StatusMerged)
	// mustStart "B2" {Branch: "spike", BranchType: "fix"}
	// mustStart "X7" {Branch: "feat/login", BranchType: "feat"}
	t.Run("a plain name is found on the chain that records it", func(t *testing.T) {
		// Find("feat/login") → err nil, st.Slug == "X7", e.Status == StatusInProgress
	})
	t.Run("of two chains recording the name, the one in progress wins", func(t *testing.T) {
		// Find("spike") → st.Slug == "B2", e.Type == "fix"   (A1 sorts first and is merged)
	})
	t.Run("a plain name no chain records is not tracked", func(t *testing.T) {
		// Find("nope") → nil, nil, nil
	})
	t.Run("a git-zf name is still looked up on its own chain only", func(t *testing.T) {
		// Find("X7@feat@other") → nil, nil, nil: X7 exists but does not record that name
	})
}
```

- [ ] **Step 5: Run** — `mise exec -- go test ./branch/... -run "TestFind_PlainName" -v` → the first two subtests FAIL.

- [ ] **Step 6: Extend `Find`.** When `Parse(name)` fails, instead of returning nil: `List(ctx, c)` (one read of every chain — never a loop of `Load`), then `Bound(states, name)`. A `List` error is returned. Doc comment: "nil when no chain binds the name (see Bound)".

- [ ] **Step 7: Add `SeedAs`** in `branchtest.go` (for Tasks 3–6): the body of `Seed` from `branch.Start` on, with `slug` in place of `b.IssueID()`. `Seed` keeps its parse and default type, then calls `SeedAs(t, c, b.IssueID(), op, status)`.

- [ ] **Step 8: Write the failing `TableRows` test** in `branch/table_test.go` (the rig of `TestTableRows`; local git branches `spike`, `done`, `shut`, `9@feat@x` exist; chains seeded as in `TestBound`, with `mustStart` / `SetStatus`):

```go
func TestTableRows_PlainNames(t *testing.T) {
	t.Run("of two records of a plain name, the one in progress is the row", func(t *testing.T) {
		// row "spike": !Plain, IssueSlug == "B2", Status == StatusInProgress
	})
	t.Run("a merged record does not bind a plain name: the branch is plain", func(t *testing.T) {
		// row "done": Plain, IssueSlug == "", Status == ""
	})
	t.Run("a closed record still binds a plain name", func(t *testing.T) {
		// row "shut": !Plain, Status == StatusClosed (its menu offers track: a reopen)
	})
	t.Run("a merged git-zf name keeps its record", func(t *testing.T) {
		// row "9@feat@x": !Plain, Status == StatusMerged
	})
}
```

- [ ] **Step 9: Run** — `mise exec -- go test ./branch/... -run "TestTableRows" -v` → the first two subtests FAIL.

- [ ] **Step 10: Make `byName` in `TableRows` follow `Bound`** (`branch/table.go:26-31`): keep, for each name, the row of the entry `Bound(states, name)` returns, and no row when it returns nil. The `NoBranch` loop is untouched.

- [ ] **Step 11: Run** — `mise exec -- go test ./branch/... ./cmd/branch/... -v` → PASS.

- [ ] **Step 12: Checkpoint.** `node .gitnexus/run.cjs detect-changes --scope all --repo .`; suggested message: `feat(branch): find a tracked branch whose name is not a git-zf name`.

---

### Task 2: the review fold keeps a plain branch name

**Files:**
- Modify: `review/record.go:116-129` (`reviewedBranch`)
- Test: `review/record_test.go` (the branch-name table of `TestFold`, ~line 415), `cmd/issueflow/reviewed_test.go` (`TestReviewedBranch`)

**Interfaces:**
- Produces: `review.State.Branch` holds the request's branch name when it is ref-safe and either does not parse as a git-zf name, or parses as a branch of the review's slug.

- [ ] **Step 1: Add the table rows** to the existing `for _, tc := range []struct{ name, branch, want string }` in `TestFold`:

```go
{"a plain branch name is kept", "feat/login", "feat/login"},
{"a plain name with a leading ID is kept", "42-login", "42-login"},
{"a plain name with a reflog expression is ignored", "login@{1}", ""},
{"a plain name with a range is ignored", "a..b", ""},
{"a plain name with a control character is ignored", "feat/\x1blogin", ""},
{"HEAD is not a branch", "HEAD", ""},
{"@ is not a branch", "@", ""},
{"a leading slash is ignored", "/login", ""},
{"a trailing slash is ignored", "feat/", ""},
{"an empty path segment is ignored", "feat//login", ""},
```

The existing rows stay as they are: `"43@feat@other"` (a git-zf name of another issue) and `"--upload-pack=x"` must still give `""`. Note `DecodeOp` is not on this path (the test builds the `Op` directly), so the control character reaches `reviewedBranch`.

And one subtest in `TestReviewedBranch`:

```go
t.Run("a recorded plain branch wins", func(t *testing.T) {
	got, err := ReviewedBranch(t.Context(), c, &review.State{Slug: "7", Branch: "feat/login"})
	// want "feat/login", nil
})
```

- [ ] **Step 2: Run** — `mise exec -- go test ./review/... -run "TestFold" -v` → the first two new rows FAIL.

- [ ] **Step 3: Relax `reviewedBranch`.** Reject only when the name is empty, or parses **and** its `IssueID()` differs from `slug`; the ref-safety test below it stays and gains, now that `Parse` no longer filters plain names: `HEAD`, `@`, a leading or trailing `/`, and `//` are refused (`RemoteOf` would read `HEAD` as `refs/remotes/<remote>/HEAD`). Doc comment: "name when it is a branch a review of slug may name: a git-zf name of that issue, or any other ref-safe name (a plain branch tracked in place)".

- [ ] **Step 4: Run** — `mise exec -- go test ./internal/chain/... ./review/... ./cmd/issueflow/... -v` → PASS.

- [ ] **Step 5: Checkpoint.** Suggested message: `feat(review): let a request name a plain branch`.

---

### Task 3: `issueflow.TrackPlain` records a branch that is on the remote under its own name

**Files:**
- Create: `cmd/issueflow/track.go`
- Modify: `cmd/branch/branch.go:69-70` (the `Long` help: track "records a plain branch after the branch new form and renames it `<id>@<type>@<slug>`" gains "or, when the branch is on the remote, records it under its own name"), `cmd/branch/track.go` (delete `trackPlain`, call `issueflow.TrackPlain`), `cmd/branch/prune_tracker.go:20-45` (delete `defaultIssueIDPattern` and `extractIssueID`, call `issueflow.ExtractIssueID` at line 103)
- Test: `cmd/branch/track_e2e_test.go` (stays here: it uses `newTableRig`), `cmd/branch/prune_tracker_test.go:32`

**Interfaces:**
- Consumes: `branch.Find` from Task 1; `branchtest.SeedAs`.
- Produces:
  - `issueflow.TrackPlain(ctx context.Context, c *git.Client, cfg *config.AppConfig, sp StartPrompter, name string) error`
  - `issueflow.ExtractIssueID(name string) (string, bool)` — `extractIssueID` moved verbatim with its regexp and comment.

Order of `TrackPlain` (each line is a decision; the rest is today's `trackPlain`, moved):

1. Base branch → today's refusal, before anything.
2. `branch.Fetch` best-effort (warning on Err), then `branch.Find(name)`:
   - entry in progress → print `Branch %q is already tracked (issue %s).`, return nil, no form;
   - entry closed → `branch.Start(ctx, c, st.Slug, &branch.Op{Branch: name, BranchType: e.Type})` (it reopens), `branch.Push` (warning), print `Branch %q is tracked again (issue %s).`, no form. Closed only, as `runTrackDeveloper` and the table's menu do;
   - no entry — which is also what `Find` answers for a plain name merged once (`Bound`, Task 1): the name is reused, the form asks its new issue (points 3–9).
3. `inPlace := c.RemoteBranchExists(ctx, name)` — this replaces today's "exists on origin" refusal.
4. The form: `sp.PickIssueFromUser(ctx, id, branch.TitleFromName(name), types)` with `id` from `ExtractIssueID(name)`, in both cases. `id` is `""` when the name does not match **or when the extracted ID fails point 5's test** (`feat/login@v2` extracts `feat/login`): the form never opens on an ID it would refuse. One unexported `validID(id string) bool` serves points 4 and 5; `ExtractIssueID` and its regexp are not changed (`prune-tracker` uses them).
5. After the form, a typed ID holding `/`, `@` or a space → `fmt.Errorf("issue ID %q cannot hold '/', '@' or a space", got.ID)`, before `issue.Prepare` and before any rename.
6. Empty ID → `issue.Prepare` as today.
7. `inPlace` false → today's `branch.New`, clash check and `RenameBranch`; the recorded name is `b.Name()`. `inPlace` true → nothing is renamed; the recorded name is `name`.
8. `issue.Publish` / `issue.Push`, `branch.Start` with the recorded name, `branch.Push` — as today.
9. In place, the last line is `Branch %q tracked under its own name (issue %s): it is on %s, where a rename would leave the old name.` (`%s`: the remote name).

- [ ] **Step 1: Move, no behavior change.** Create `cmd/issueflow/track.go` with `TrackPlain` (today's body) and `ExtractIssueID`; point `cmd/branch/track.go`, `prune_tracker.go`, `track_e2e_test.go` (`trackPlain(` → `issueflow.TrackPlain(`) and `prune_tracker_test.go` at them. Run `mise exec -- go test ./cmd/branch/... ./cmd/issueflow/... -run "TestTrackPlain|TestExtractIssueID|TestPruneTracker" -v` → PASS (use the real name of the test at `prune_tracker_test.go:32`).

- [ ] **Step 2: Write the failing tests** in `TestTrackPlain`. Give `scriptedTrackPrompter` an `OfferedID string` recorded like `OfferedSubject`. Replace the subtest `"a branch on the remote is refused untouched"` and add the others:

```go
t.Run("a branch on the remote is tracked under its own name", func(t *testing.T) {
	rig := newTableRig(t)
	gitIn(t, rig.dir, "push", "-q", "origin", "spike")
	err := issueflow.TrackPlain(t.Context(), rig.client, trackCfg(), &scriptedTrackPrompter{Issue: typed}, "spike")
	st, e, _ := branch.Find(t.Context(), rig.client, "spike")
	// want err == nil, rig.hasBranch(t, "spike"), !rig.hasBranch(t, "X7@feat@spike"),
	//      st.Slug == "X7", e.Status == StatusInProgress, e.Type == "feat"
})
t.Run("in place, an empty ID mints a repo issue linked to the branch", func(t *testing.T) {
	// push spike; Issue{Type: "feat", Subject: "Spike it"} with no ID
	// want one issue record titled "Spike it"; Find("spike") → st.IssueID == recs[0].ID,
	//      st.Slug == recs[0].DisplayID()
})
t.Run("the leading issue ID of the name is offered", func(t *testing.T) {
	rig := newTableRig(t)
	rig.createGitBranch(t, "42-login")
	p := &scriptedTrackPrompter{Err: huh.ErrUserAborted}
	_ = issueflow.TrackPlain(t.Context(), rig.client, trackCfg(), p, "42-login")
	// want p.OfferedID == "42"
})
t.Run("an ID the form would refuse is not offered", func(t *testing.T) {
	// branch "feat/login@v2", prompter Err: huh.ErrUserAborted
	// want p.OfferedID == ""
})
t.Run("an ID that cannot name a chain is refused, nothing written", func(t *testing.T) {
	// one run each for ID "feat/x", "a@b", "a b"; branch "spike" local only
	// want err contains "cannot hold", rig.hasBranch(t, "spike"), no issue record,
	//      Find("spike") entry nil, no branch renamed
})
t.Run("a plain branch already tracked opens no form", func(t *testing.T) {
	// branchtest.SeedAs(t, rig.client, "X7", branch.Op{Branch: "spike", BranchType: "feat"}, StatusInProgress)
	// want err == nil, !p.Opened, stdout contains "already tracked"
})
t.Run("a closed plain branch is reopened without the form", func(t *testing.T) {
	// SeedAs(… StatusClosed)
	// want err == nil, !p.Opened, Find("spike") entry Status == StatusInProgress
})
t.Run("a name merged once is tracked anew, under the issue the form gives", func(t *testing.T) {
	// SeedAs(t, rig.client, "OLD", branch.Op{Branch: "spike", BranchType: "feat"}, StatusMerged);
	// push spike (in place); Issue: typed (X7)
	// want p.Opened; Find("spike") → st.Slug == "X7", in progress;
	//      branch.Load("OLD").Entry("spike").Status still StatusMerged
})
```

The other existing subtests (rename with a typed ID, name clash, worktree, base branch, esc) stay unchanged and must stay green: they are the not-on-remote path.

- [ ] **Step 3: Run** — `mise exec -- go test ./cmd/branch/... -run "^TestTrackPlain" -v` → the eight new subtests FAIL.

- [ ] **Step 4: Implement** the nine points above in `TrackPlain`.

- [ ] **Step 5: Run** — `mise exec -- go test ./cmd/branch/... ./cmd/issueflow/... -v` → PASS.

- [ ] **Step 6: Checkpoint.** Suggested message: `feat(branch): track a branch that is on the remote under its own name`.

---

### Task 4: `review track` and the review pickers know a plain-named branch

**Files:**
- Modify: `cmd/review/track.go` (`TrackCmd`, `runTrack`), `cmd/review/deps.go:349-361` (`currentIssueSlug`) and its 7 callers
- Test: `cmd/review/review_e2e_test.go` (next to `TestTrackBranch`)

**Interfaces:**
- Consumes: `issueflow.TrackPlain`, `branch.Find`, the relaxed fold of Task 2.
- Produces:
  - `runTrack(ctx context.Context, deps reviewDeps, sp issueflow.StartPrompter) error` — `sp == nil` means no terminal.
  - `currentIssueSlug(ctx context.Context, client *git.Client) string`.
  - `TrackBranch` and `ErrNotTrackable` are unchanged (`TestTrackBranch`, `TestReviewTrack_ReviewBranchNameRefused` stay green).

- [ ] **Step 1: Write the failing tests.** A test prompter that answers the one form:

```go
type trackForm struct {
	issueflow.StartPrompter // nil: any other method panics, none is called
	issue *issue.Issue
}

func (p trackForm) PickIssueFromUser(context.Context, string, string, []string) (*issue.Issue, error) {
	return p.issue, nil
}
```

```go
func TestReviewTrack_PlainBranch(t *testing.T) {
	// rig := newReviewE2ERigWithOrigin(t); create "feat/login" with one commit, push it, stay on it
	t.Run("without a terminal it is refused as before", func(t *testing.T) {
		err := runTrack(t.Context(), rig.deps(), nil)
		// want err contains "does not match the git-zf naming convention"; Find("feat/login") entry nil
	})
	t.Run("on the remote it is tracked under its own name", func(t *testing.T) {
		// issue: ID "L1", Type "feat", Subject "login"
		err := runTrack(t.Context(), rig.deps(), trackForm{issue: …})
		// want err == nil; Find("feat/login") → st.Slug == "L1", in progress
	})
	t.Run("the pickers preselect its issue", func(t *testing.T) {
		// want currentIssueSlug(t.Context(), rig.client) == "L1"
	})
	t.Run("a request records the plain branch", func(t *testing.T) {
		// runReviewRequest(t.Context(), rig.deps(), "L1", "feat/login")
		// st, _ := reviewpkg.Load(…, "L1"); want st.Status == StatusInReview, st.Branch == "feat/login"
	})
	t.Run("the approval covers its tip", func(t *testing.T) {
		// recordReviewDecision(t.Context(), rig.deps(), "L1", reviewpkg.StatusApproved, "")
		// want err == nil, d.featureBranch == "feat/login",
		//      the loaded state's last Approval.ApprovedSHA == rev-parse feat/login
	})
}
```

The subtests share the rig and run in this order (no `t.Parallel` inside).

- [ ] **Step 2: Run** — `mise exec -- go test ./cmd/review/... -run "^TestReviewTrack_PlainBranch" -v` → FAIL to compile (`runTrack` arity, `currentIssueSlug` arity).

- [ ] **Step 3: Implement.**
  - `TrackCmd`'s `RunE`: build `sp` as `issueflow.NewHuhStartPrompter()` when `term.IsTerminal(int(os.Stdin.Fd()))`, else a nil `issueflow.StartPrompter`; call `runTrack(ctx, deps, sp)`. Update `Long`: a branch with a free name that is on the remote is recorded under its own name after a form asks its issue.
  - The six existing calls `runTrack(ctx, rig.deps())` become `runTrack(ctx, rig.deps(), nil)`: `cmd/review/review_e2e_test.go:902`, `:945`, `:971` and `cmd/review/legacy_branch_e2e_test.go:40`, `:133`, `:167`. With nil they keep today's behavior, `TestTrack_Developer_ErrorOnUnrecognizedBranch` included.
  - `runTrack`: on `ErrNotTrackable`, `sp == nil` → today's error; otherwise `return issueflow.TrackPlain(ctx, deps.client, deps.cfg, sp, currentBranch)` (no wrap: `huh.ErrUserAborted` must stay detectable for the menu).
  - `currentIssueSlug`: when `branch.Parse` fails, `branch.Find(ctx, client, name)`; an entry in progress gives `st.Slug`, anything else `""`. Pass `ctx` at the 7 call sites.

- [ ] **Step 4: Run** — `mise exec -- go test ./cmd/review/... -v` → PASS.

- [ ] **Step 5: Checkpoint.** Suggested message: `feat(review): track and review a plain-named branch`.

---

### Task 5: `branch merge` sends a tracked plain-named branch to `issue close`, which closes it

**Files:**
- Modify: `cmd/branch/merge.go:181-193` (`mergeFetched`)
- Test: `cmd/branch/merge_e2e_test.go` (`TestRunMerge_RefusesIssueBranchSource`), `cmd/issue/close_e2e_test.go` (new `TestClose_PlainNamedBranch`)
- Modify: `CLAUDE.md`

**Interfaces:**
- Consumes: `branch.Find`, `branchtest.SeedAs`, the relaxed fold.
- Produces: nothing later tasks use. `issue close` needs no code change: its candidates and its review gate come from the chains (`branch.Row`, `issueflow.ReviewedBranch`), never from the name. The close test pins that.

- [ ] **Step 1: Write the failing merge tests**, two subtests in `TestRunMerge_RefusesIssueBranchSource`, same shape as `"local issue branch is refused"`:

```go
t.Run("a plain-named branch tracked in progress is refused", func(t *testing.T) {
	// rig.addLocalBranch(t, "feat/login")
	// branchtest.SeedAs(t, rig.client, "L1", branch.Op{Branch: "feat/login", BranchType: "feat"}, branch.StatusInProgress)
	// runMerge with Source "feat/login"
	// want stdout contains "git zf issue close" and "L1", PickStrategyCalls == 0, master still "chore: init"
})
t.Run("a plain branch reusing the name of a merged record is merged", func(t *testing.T) {
	// same, seeded branch.StatusMerged
	// want PickStrategyCalls == 1 and master advanced
})
```

- [ ] **Step 2: Write the close test** in `cmd/issue/close_e2e_test.go`:

```go
func TestClose_PlainNamedBranch(t *testing.T) {
	// per subtest: rig := newCloseRig(t); create "feat/login" off main with one commit;
	// branchtest.SeedAs(t, rig.client, "L1", branch.Op{Branch: "feat/login", BranchType: "feat", Title: "Login"}, branch.StatusInProgress)
	// row := &branch.Row{IssueSlug: "L1", Title: "Login", BranchName: "feat/login", Type: "feat", Status: branch.StatusInProgress}
	t.Run("it is merged and recorded merged", func(t *testing.T) {
		// runClose with scriptedPrompter{Branch: row, …as the happy-path test}
		// want err == nil, main holds the commit, branch.Load(ctx, rig.client, "L1") → st.Entry("feat/login").Status == branch.StatusMerged
	})
	t.Run("in review, the close is refused", func(t *testing.T) {
		// reviewpkg.Append(ctx, rig.client, "L1", &reviewpkg.Op{Type: reviewpkg.OpRequest, FeatureSHA: <tip>, Branch: "feat/login"}, false)
		// want errors.Is(err, ErrBranchLockedForReview), main unchanged
	})
}
```

Read the status with `branch.Load`, not `rig.statusOf`: that one goes through `branch.Find`, which no longer answers for a plain name once it is merged (`Bound`).

- [ ] **Step 3: Run** — `mise exec -- go test ./cmd/branch/... -run "^TestRunMerge_RefusesIssueBranchSource" -v` → the first new subtest FAILS (the branch is merged). `mise exec -- go test ./cmd/issue/... -run "^TestClose_PlainNamedBranch" -v` → expected PASS already; if a subtest fails, the close flow reads the name somewhere: fix it there with `row.IssueSlug`, do not rename the branch in the test.

- [ ] **Step 4: Implement the gate.** In `mergeFetched`, after the `branchpkg.Parse` refusal: `branchpkg.Find(ctx, d.client, source.Name)`; an entry in `StatusInProgress` prints the same redirect with `st.Slug` (`%q is tracked for issue %s. Use "git zf issue close" …`) and returns nil. A `Find` error is a warning on Err and the merge goes on. Extend the SAFETY comment: the gate is `branch.Parse`, then the chains for a plain name.

- [ ] **Step 5: Update `CLAUDE.md`**, three places, one or two sentences each:
  - "Testing the branch chains": `branch.Find` reads a git-zf name on its own chain and looks a plain name up in every chain (`List`), the record in progress first; `branchtest.SeedAs` seeds a plain-named branch.
  - "Testing the branch table", the `trackPlain` sentence: `issueflow.TrackPlain` (`cmd/issueflow/track.go`) renames a free-named branch after the form, except one that is on the remote, which it records under its own name; `review track` calls it for the current branch when stdin is a terminal. Add the test line `mise exec -- go test ./cmd/branch/... ./cmd/review/... -run "^TestTrackPlain|^TestReviewTrack_PlainBranch" -v`.
  - "Testing the review chains": a request may name a plain branch (`reviewedBranch` keeps any ref-safe name that is not a git-zf name of another issue); an older binary reads it as no branch and falls back to the issue's tracked one. `branch merge` refuses a plain-named branch tracked in progress (`TestRunMerge_RefusesIssueBranchSource`, `TestClose_PlainNamedBranch`).

- [ ] **Step 6: Run everything** — `mise exec -- go test ./...` → PASS. The close E2E suite is the regression net of the merge engine: it must be green.

- [ ] **Step 7: Checkpoint.** `node .gitnexus/run.cjs detect-changes --scope compare --base-ref master --repo .`; suggested message: `feat(merge): send a tracked plain-named branch to issue close`.

---

### Task 6: `git zf commit` hints the issue of a plain-named tracked branch

**Files:**
- Modify: `cmd/commit/commit.go:172-200` (`issueHintFromClient`)
- Test: `cmd/commit/commit_title_test.go` (next to the `"plain"` case, line 60)
- Modify: `CLAUDE.md`

**Interfaces:**
- Consumes: `branch.Find` (Task 1), `branchtest.SeedAs`.
- Produces: `issueHintFromClient(ctx, c) commitpkg.IssueHint` — unchanged signature; on a plain-named branch tracked in progress it returns `IssueID` (the chain's slug, or the tracker number once mirrored), `BranchType` (the entry's type) and `IssueSubject` (the chain's title).

- [ ] **Step 1: Write the failing tests**, with the file's `newClient(t, branchName)` helper:

```go
t.Run("a plain-named branch tracked in progress hints its issue", func(t *testing.T) {
	c := newClient(t, "feat/login")
	branchtest.SeedAs(t, c, "L1", branch.Op{Branch: "feat/login", BranchType: "feat", Title: "Login"}, branch.StatusInProgress)
	hint := issueHintFromClient(t.Context(), c)
	// want hint.IssueID == "L1", hint.BranchType == "feat", hint.IssueSubject == "Login"
})
t.Run("a plain branch reusing the name of a merged record hints nothing", func(t *testing.T) {
	// same, seeded branch.StatusMerged
	// want the zero IssueHint
})
```

The existing `"plain"` case (no chain at all → zero hint) stays as it is.

- [ ] **Step 2: Run** — `mise exec -- go test ./cmd/commit/... -run "issueHint|Title" -v` (use the real name of the test function holding line 60) → the first new subtest FAILS.

- [ ] **Step 3: Implement.** In `issueHintFromClient`, when `hintFromBranchName` gives an empty `IssueID`: read `c.CurrentBranch()` and return the zero hint on an error, `""` or `"HEAD"` (an empty repo, a detached HEAD: `TestIssueHintFromClient`, `cmd/commit/commit_test.go:90-109`, must not reach `branch.List`); else `branch.Find(ctx, c, name)`; an entry in `StatusInProgress` fills the hint from `st.Slug`, `e.Type`, `st.Title`, then the same `issue.TrackerNumber(ctx, c, st.IssueID)` swap as the parsed path — from the `*State` `Find` returned, no second `Load`. Any error or any other status → the zero hint and a `slog.Debug`: a chain that cannot be read must never block a commit. No fetch (`commit` never fetches). `hintFromBranchName` and `resolveCommitMergeParent` are not touched.

  Cost, accepted: a commit on any branch whose name does not parse (`master` included) now reads every chain once (`branch.List`, three git processes).

- [ ] **Step 4: Run** — `mise exec -- go test ./cmd/commit/... -v` → PASS.

- [ ] **Step 5: Update `CLAUDE.md`**, "Testing the branch chains": the sentence "`commit` never does, and finds its branch with `branch.Find`" gains "— by name for a git-zf branch, through `branch.Find` for a plain-named one tracked in progress (`issueHintFromClient`)".

- [ ] **Step 6: Checkpoint.** `mise exec -- go test ./...` → PASS; `detect-changes`; suggested message: `feat(commit): hint the issue of a plain-named tracked branch`.

---

### Task 7: the pull request draft and the home screen do not show a stale issue

**Files:**
- Modify: `cmd/branch/pr.go:86-89` (`PullRequestDraftFor`), `cmd/home_data.go:107-121` (`branchIssue`)
- Test: `cmd/branch/pr_test.go` (`TestPullRequestDraftFor`), `cmd/home_data_test.go` (or the file holding `TestGatherHome`)

**Interfaces:**
- Consumes: `branch.Bound`, `branch.Find` (Task 1), `branchtest.SeedAs`.
- Produces: nothing other tasks use.

After Task 1 a *merged* record no longer answers for a plain name, in `Find` and so in the draft. Two holes are left: a **closed** record of a plain name still answers `Find` (track must reopen it), and `branchIssue` has its own first-match scan.

- [ ] **Step 1: Write the failing tests.**

```go
// cmd/branch, in TestPullRequestDraftFor
t.Run("a plain branch reusing the name of a closed record gets a bare draft", func(t *testing.T) {
	// SeedAs(t, c, "OLD", branch.Op{Branch: "spike", BranchType: "feat", Title: "Old work"}, branch.StatusClosed)
	// d := PullRequestDraftFor(ctx, c, cfg, "spike")
	// want d.Title == "spike", d.Body == ""
})
t.Run("a plain-named branch tracked in progress is prefilled from its issue", func(t *testing.T) {
	// SeedAs(… "L1", Op{Branch: "feat/login", BranchType: "feat", Title: "Login"}, StatusInProgress)
	// want d.Title == "Login"
})

// cmd, pure
func TestBranchIssue(t *testing.T) {
	// states as in branch.TestBound: A1 holds "spike" merged, "shut" closed, "done" merged; B2 holds "spike" in progress
	t.Run("the chain in progress, not the first that records the name", func(t *testing.T) {
		// branchIssue("spike", states) → "B2", &states[1]
	})
	t.Run("a merged plain name is no issue's", func(t *testing.T) {
		// branchIssue("done", states) → "", nil
	})
	t.Run("no branch", func(t *testing.T) {
		// branchIssue("", states) → "", nil
	})
}
```

- [ ] **Step 2: Run** — `mise exec -- go test ./cmd/branch/... -run "^TestPullRequestDraftFor" -v` and `mise exec -- go test ./cmd/ -run "^TestBranchIssue" -v` → the first subtest of each FAILS.

- [ ] **Step 3: Implement.**
  - `PullRequestDraftFor`: return the bare draft when `e == nil`, as today, **or** when `e.Status != branch.StatusInProgress` and `branch.Parse(branchName)` fails. A git-zf name keeps today's behavior whatever its status.
  - `branchIssue`: its loop becomes `branchpkg.Bound(states, head)`; the `head == ""` guard stays. `gatherHome` still does no `Load` and no `branch.Find`: `Bound` is pure, on the `List` it already made.

- [ ] **Step 4: Run** — `mise exec -- go test ./cmd/ ./cmd/branch/... -v` → PASS.

- [ ] **Step 5: Checkpoint.** `mise exec -- go test ./...` → PASS; `detect-changes --scope compare --base-ref master`; suggested message: `fix(branch): a reused plain name does not show its old issue`.

---

## Left out on purpose

- `git zf commit`'s merge-vs-parent preview (`resolveCommitMergeParent`) still reads the branch name only: on a plain-named tracked branch it shows the push preview alone.
- `prune-tracker` keeps guessing the issue from the name (`ExtractIssueID`), not from the chain.
- A remote-only plain row of the branch table still offers no track entry: check the branch out first.

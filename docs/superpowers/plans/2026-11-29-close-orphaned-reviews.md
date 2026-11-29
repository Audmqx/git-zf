# Close Orphaned Reviews on Branch Prune/Close — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When `branch prune`, `branch prune-tracker` or `branch close` (and `a` / `D` in the branch table) records a branch as merged or closed, the open review of that branch is closed too, and stays requestable again.

**Architecture:** One new function in `cmd/issueflow`, `CloseReviewOfBranch`, guards Step 1's `CloseReview` with "the review is open and reviews this very branch". One small helper in `cmd/branch`, `closeReviews`, syncs the reviews once and calls it for every branch a command just ended. The three call sites hand it their list. Nothing changes in `review/` (no new op, no fold change).

**Tech Stack:** Go (run through `mise exec -- go …`), the chain plumbing of `review/` and `branch/`, real on-disk repos in tests.

**Spec:** `asymmetric-review.md`, "Gap 1" and "Step 2" of the roadmap. Step 1 is commit `664c6bf` (`issueflow.CloseReview`, `review cancel`).

## Global Constraints

- Reasons, verbatim: `"Branch merged outside git-zf"` (prune, marked merged) and `"Branch closed outside git-zf"` (prune closed, prune-tracker, `closeRecord`).
- A round still `in_review` is closed with `OpReject{Round, Comment: reason}` then `OpClose`, never `OpClose` alone: only through `issueflow.CloseReview`.
- A review is closed only when `!st.Closed` and `issueflow.ReviewedBranch(ctx, c, st) == branchName`: closing a variant never closes the reviewed variant's review.
- Closing the review is best effort: the branch status is already recorded, so a failure is a `warning:` line on `client.IO().Err` and the command still succeeds.
- No new review op type, no change to `review/record.go`.
- Tests: every assertion in a named `t.Run`; shared setup and the call under test run once above them. Seed with `branchtest.Seed` / `reviewtest.Seed`, never by writing refs by hand (`review.Append` is fine where a request must record its `Branch`).
- Subtests that share a rig are sequential (no `t.Parallel()` inside; the outer case may be parallel), as in `cmd/review/cancel_e2e_test.go:22-66`. The state after the close is asserted first; the follow-up `OpRequest` is appended just before the last `t.Run`, which alone asserts round 2.
- Lint (`.golangci.yml`: `wrapcheck`, `nlreturn`): wrap errors of other packages, return same-package errors as they are.
- Project rules: run GitNexus `impact` (upstream) on every function before editing it and report the risk; run `detect_changes` before handing over. The user commits: no task commits.

## Review Focus

1. **A variant is closed, the review names the main branch** → the review stays open and in review. (Task 1 unit, Task 2 E2E.)
2. **The remote does not answer during the review sync** → the branch is still recorded closed, the review is closed locally, one warning, exit 0. (Task 2.)
3. **Two branches of one issue end in the same prune** → the review is closed once, the second is a silent no-op, no warning. (Task 3.)
4. **The branch was already recorded merged/closed** (early return of `closeRecord`) → no op is written on the review chain. (Task 2.)
5. **The review ref is in the old blob format** (`review.ErrLegacyReview`) → a warning, not an error; the branch is recorded closed. (Task 1 returns the error, Task 2 asserts the warning.)

---

### Task 1: `issueflow.CloseReviewOfBranch`

**Files:**
- Modify: `cmd/issueflow/reviewed.go` (append after `CloseReview`)
- Test: `cmd/issueflow/reviewed_test.go`

**Interfaces:**
- Consumes: `CloseReview(ctx, c, st, reason) error`, `ReviewedBranch(ctx, c, st) (string, error)`, `review.Load`.
- Produces:

```go
// CloseReviewOfBranch closes the review of slug when it is open and reviews
// branchName, and reports whether it did. Same contract as CloseReview: the
// caller syncs the reviews first.
func CloseReviewOfBranch(ctx context.Context, c *git.Client, slug, branchName, reason string) (closed bool, err error)
```

  `(false, nil)` when: no review (`Load` returns nil), `st.Status == ""`, `st.Closed`, or the reviewed branch is another one. A `Load` error (including `review.ErrLegacyReview`) is returned as `fmt.Errorf("read review ref: %w", err)`, as `cmd/review/cancel.go:64` does; the errors of `ReviewedBranch` and `CloseReview` (same package) are returned as they are.

- [ ] **Step 1: Write the failing test** `TestCloseReviewOfBranch` in `reviewed_test.go`.

Each case gets its own repo (`newChainRepo(t, "")`), slug `"7"`, branch `"7@feat@x"` seeded with `branchtest.Seed(... branch.StatusInProgress)`, `sha := tipOf(t, c, "HEAD")`, reason `"Branch merged outside git-zf"`. Run the call once, then one `t.Run` per assertion:

| Case | Seed | Call with | Assertions |
|---|---|---|---|
| in review | `reviewtest.Seed(t, c, "7", review.StatusInReview, 1, sha)` | `"7@feat@x"` | `closed == true`, `err == nil`; loaded state: `Closed`, `Status == review.StatusChangesRequested`, `Comment == reason`; then `review.Append` of `Op{Type: review.OpRequest, FeatureSHA: sha}` gives `Round == 2`, `StatusInReview`, `!Closed` |
| approved | `Seed(... StatusApproved ...)` | `"7@feat@x"` | `closed`; state `Closed`, `Status == StatusApproved`, `Comment == ""` |
| changes requested | `Seed(... StatusChangesRequested ...)` | `"7@feat@x"` | `closed`; `Closed`, status unchanged |
| variant | `review.Append` of `Op{Type: OpRequest, Branch: "7@feat@x", FeatureSHA: sha}`; also seed branch `"7@feat@x@spike"` | `"7@feat@x@spike"` | `closed == false`, `err == nil`; state `!Closed`, `StatusInReview` |
| request without `Branch` | `reviewtest.Seed` in review (records no branch) | `"7@feat@x"` | `closed == true` (falls back to the tracked branch) |
| no review | none | `"7@feat@x"` | `false, nil` |
| already closed | `Seed` approved, then `review.Append` of `Op{Type: review.OpClose}` | `"7@feat@x"` | `false, nil`; `c.ChainTip(ctx, git.ReviewRefs, "7")` unchanged |
| legacy blob | seed the ref as the `ErrLegacyReview` test at `cmd/issue/close_e2e_test.go:2290` does | `"7@feat@x"` | `closed == false`, `errors.Is(err, review.ErrLegacyReview)` |

- [ ] **Step 2: Run it, expect a compile failure**

Run: `mise exec -- go test ./cmd/issueflow/... -run TestCloseReviewOfBranch -v`
Expected: FAIL, `undefined: CloseReviewOfBranch`

- [ ] **Step 3: Implement `CloseReviewOfBranch`** with the signature and doc comment above: `review.Load`, the four `(false, nil)` exits, `ReviewedBranch` compare, then `CloseReview`.

- [ ] **Step 4: Run it, expect PASS**

Run: `mise exec -- go test ./cmd/issueflow/... -v -run "TestCloseReviewOfBranch|TestReviewedBranch"`

---

### Task 2: `closeReviews` helper, wired into `closeRecord`

**Files:**
- Create: `cmd/branch/review_close.go`
- Modify: `cmd/branch/close.go` (`closeRecord`, and the `Long` of `closeCmd`)
- Test: `cmd/branch/close_e2e_test.go`

**Interfaces:**
- Consumes: `issueflow.CloseReviewOfBranch` (Task 1), `review.Sync`.
- Produces, in `cmd/branch/review_close.go`:

```go
const (
	reasonMergedOutside = "Branch merged outside git-zf"
	reasonClosedOutside = "Branch closed outside git-zf"
)

// endedBranch is a branch a command just recorded as merged or closed.
type endedBranch struct{ slug, name, reason string }

// closeReviews closes the open review of every ended branch. Best effort.
func closeReviews(ctx context.Context, client *git.Client, ended []endedBranch)
```

  Behavior of `closeReviews`:
  - `len(ended) == 0` → return, no sync.
  - One `review.Sync`; on error print `warning: sync review refs: %v` to `client.IO().Err` and go on (as `review cancel` does).
  - Per entry, `CloseReviewOfBranch`: on error print `warning: close review of issue %q: %v\n` to Err; on `closed` print `Review of issue %q closed: %s.\n` (slug, reason) to `client.IO().Out`.

- [ ] **Step 1: Impact analysis** — GitNexus `impact` upstream on `closeRecord`; expected callers: `runCloseBranch`, `cmd/branch/table.go:464` (`a`, `D`). Report the risk level.

- [ ] **Step 2: Write the failing tests** — `TestRunCloseBranch_Review` in `close_e2e_test.go`, on `newPruneRig` unless said. Read the review with `review.Load(t.Context(), rig.client, slug)`.

| Subtest (own rig each) | Setup | Assertions after `runCloseBranch` |
|---|---|---|
| a branch in review | `R-1` / `R-1@feat@rev`, `createGitBranch`, `reviewtest.Seed` in review round 1 | err nil; review `Closed`, `StatusChangesRequested`, `Comment == "Branch closed outside git-zf"`; stdout contains `Review of issue "R-1" closed`; a later `OpRequest` append gives round 2 in review |
| an approved branch | same, `Seed` approved | `Closed`, `StatusApproved`, `Comment == ""` |
| a variant, review on the main branch | `V-1@feat@thing` + `V-1@feat@thing@spike`, request appended with `Branch: "V-1@feat@thing"`; close the spike | review `!Closed`, `StatusInReview`; stdout has no `Review of issue` |
| a branch already closed | `SetStatus` closed first, review in review | `ChainTip(git.ReviewRefs, slug)` unchanged |
| no review | plain tracked branch | err nil; stdout has no `Review of issue`; stderr empty |
| the close of the review is pushed | `newPruneRigWithOrigin(t, newPruneOrigin(t))`, in review | `ChainRefPushed(ctx, git.ReviewRefs, slug)` is true |
| the remote does not answer | origin = a path that does not exist (as `TestRunPrune_ClosesNothingWhenTheRemoteIsUnreachable` builds it), in review | err nil; branch status closed; review `Closed`; stderr contains `warning:` |
| a review in the old blob format | legacy seed as in Task 1 | err nil; branch status closed; stderr contains `warning: close review of issue` |

- [ ] **Step 3: Run, expect FAIL** (review not closed)

Run: `mise exec -- go test ./cmd/branch/... -run "^TestRunCloseBranch" -v`

- [ ] **Step 4: Implement** `review_close.go` as specified, and in `closeRecord` call
`closeReviews(ctx, client, []endedBranch{{st.Slug, branchName, reasonClosedOutside}})` after the `branch.Push` block and before the final `Branch %q recorded as closed` line. Not on the "already %s" early return.

- [ ] **Step 5: Add to `closeCmd`'s `Long`**, after the first paragraph:

```
A review still open on the branch is closed with it: a round in review is
recorded as "changes_requested" with the comment "Branch closed outside
git-zf", so that a later git zf review request starts a new round.
```

- [ ] **Step 6: Run, expect PASS** (including the table suite, which reaches `closeRecord`)

Run: `mise exec -- go test ./cmd/branch/... -run "^TestRunCloseBranch|^TestCloseCmd|^TestRunBranchAction|^TestRunKey" -v`

---

### Task 3: `branch prune` and `branch prune-tracker`, docs

**Files:**
- Modify: `cmd/branch/branch.go` (`executePrune`, the `Long` of the prune command at ~319)
- Modify: `cmd/branch/prune_tracker.go` (`runPruneTracker`, the `Long` at ~229)
- Test: `cmd/branch/prune_e2e_test.go`, `cmd/branch/prune_tracker_e2e_test.go`
- Docs: `CLAUDE.md` ("Testing the review chains"), `website/docs/under-the-hood/review-refs.md` (rows `reject` and `close`), `website/docs/workflows/review.md`, then `make docs-gen`

**Interfaces:**
- Consumes: `closeReviews`, `endedBranch`, `reasonMergedOutside`, `reasonClosedOutside` (Task 2).
- Produces: nothing new.

- [ ] **Step 1: Impact analysis** — GitNexus `impact` upstream on `executePrune` and `runPruneTracker`; report the risk level.

- [ ] **Step 2: Write the failing prune test** `TestRunPrune_ClosesReviews`, driven as `TestRunPrune_HappyPath_DeleteAndMerge` (`autoConfirmPrunePrompter`). One rig, one run:

  - `M-1@feat@merged`: git branch merged into master (`mergeBranchIntoMaster`), review in review.
  - `G-1@feat@gone`: tracked, no git branch, review approved.
  - `K-1@feat@kept`: `createGitBranch` (unmerged), review in review.
  - `T-1@feat@two` and `T-1@feat@two@spike`: both tracked, no git branch; request appended with `Branch: "T-1@feat@two"`.

  Subtests: prune returns nil · `M-1` review `Closed`, `StatusChangesRequested`, `Comment == "Branch merged outside git-zf"` · `G-1` review `Closed`, `StatusApproved`, `Comment == ""` · `K-1` review `!Closed`, `StatusInReview` · `T-1` review `Closed` with `Comment == "Branch closed outside git-zf"`, stderr holds no `warning:` and `strings.Count(stdout, "Review of issue \"T-1\" closed") == 1` (which of the two rows comes first depends on the seeding second: assert the outcome, not the order) · last, a new `OpRequest` on `M-1` gives round 2 in review.

  Second test `TestRunPrune_DryRun_KeepsReviews`: same `M-1` setup with `--dry-run` → review `!Closed`.

- [ ] **Step 3: Write the failing prune-tracker subtests** in `Test_PruneTracker_E2E` (`rig.fake.Closed[id] = true`, review seeded in review on the branch):

  - `--safe-delete` on `seedMergedBranch` → review `Closed`, `Comment == "Branch closed outside git-zf"`.
  - `skip` (`newFixedActionPrompter("skip")`) → the branch is recorded closed, so the review is `Closed` too.
  - `--safe-delete` on `seedDivergentBranch` (git refuses, kept) → review `!Closed`.
  - `--dry-run` → review `!Closed`.

- [ ] **Step 4: Run, expect FAIL**

Run: `mise exec -- go test ./cmd/branch/... -run "^TestRunPrune_|^Test_PruneTracker_E2E" -v`

- [ ] **Step 5: Implement**

  - `executePrune`: the `set` closure becomes `set(rows []branch.Row, status, reason string)` and appends `endedBranch{rows[i].IssueSlug, rows[i].BranchName, reason}` in its loop (`reasonClosedOutside` for `toClose`, `reasonMergedOutside` for `toMerge`); one `closeReviews` call after the push loop, before the `Pruned:` line.
  - `runPruneTracker`: the `updateStatus` closure also appends `endedBranch{slug, name, reasonClosedOutside}`; one `closeReviews` call after the push loop and before `if err != nil` (what was recorded before an error is closed too, as it is pushed).

- [ ] **Step 6: Help texts.** Prune `Long`, new paragraph before "Use --dry-run":

```
A review still open on a branch marked merged or closed is closed with it. A
round in review is recorded as "changes_requested" with the comment "Branch
merged outside git-zf" or "Branch closed outside git-zf": a later git zf
review request then starts a new round.
```

  Prune-tracker `Long`, append: `A review still open on a branch recorded as closed is closed with it.`

- [ ] **Step 7: Docs.**
  - `review-refs.md`: the `reject` and `close` rows name `git zf branch prune`, `prune-tracker` and `branch close` as writers, with the two comments.
  - `workflows/review.md`: one sentence near the `review cancel` item — a branch merged or closed outside git-zf has its review closed by `git zf branch prune` / `branch close`.
  - `CLAUDE.md`, after the `review cancel` paragraph: `issueflow.CloseReviewOfBranch` is `CloseReview` for a branch that ended outside a merge (`closeReviews`, `cmd/branch/review_close.go`: `executePrune`, `runPruneTracker`, `closeRecord`), only for the branch the review names; add `TestCloseReviewOfBranch` and `^TestRunCloseBranch_Review|^TestRunPrune_ClosesReviews` to the test command lines.
  - Run `make docs-gen`; `make docs-check` must pass.

- [ ] **Step 8: Run everything, expect PASS**

Run: `mise exec -- go test ./cmd/branch/... ./cmd/issueflow/... ./cmd/review/... ./cmd/issue/... ./review/...`

- [ ] **Step 9: Graph check before handing over** — GitNexus `detect_changes({scope: "all"})`; not clean if `partial` or `truncated`. Then leave the tree for the user to commit (suggested subject: `feat(review): close the review of a branch pruned or closed`).

---

## Not in this plan

- A branch already recorded merged/closed by an older binary keeps its orphaned review: `git zf review cancel` closes it. A sweep over every closed branch on each prune is not worth the extra reads.
- `issue abandon` and Steps 3–6 of the roadmap.

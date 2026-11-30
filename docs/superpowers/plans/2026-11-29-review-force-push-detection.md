# Force-Push Detection in `review start` and `review approve` — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When the developer force-pushes the reviewed branch during a round, `git zf review start` and `git zf review approve` say so, name the way out of the `in_review` round, and never advise a `git merge` that would bring the dropped commits back.

**Architecture:** Two cases, told apart by whether `<remote>/<branch>` still holds the submitted commit (`st.FeatureSHA`). It does not: both commands refuse with one shared message (`errNotOnRemote`). It does, but the reviewer's copy diverged from it or is ahead of it: the reflog check `issue close` already uses (`rewrittenRemote`, moved to `issueflow`) picks between `git merge` (ordinary divergence) and `git checkout -B` / `git rebase --onto` (rewrite). No op, no fold, no config change.

**Tech Stack:** Go (run through `mise exec -- go …`), real on-disk repos in the E2E tests (`startRig`: a developer clone and a reviewer clone of one bare origin).

**Spec:** `asymmetric-review.md`, "Gap 5" and "Step 4" of the roadmap. Steps 1–3 are commits `664c6bf`, `b5b1a1c`, `52e1eb0`.

## Global Constraints

- The check on the submitted commit is `c.IsAncestor(ctx, st.FeatureSHA, "refs/remotes/"+remoteRef)`, the one `startNeed` already runs (`holds`).
- `startNeed` and `checkApprovable` refuse with the **same** message, built by one function. It names both causes (not pushed yet / rewritten), `git zf review reject`, `git zf review cancel`, `git zf review request`, and holds no `git merge` command.
- A rewritten remote branch is never merged and never moved by git-zf here: both commands only print the command. An ordinary divergence keeps today's `git merge <remote>/<branch>` advice, word for word.
- Unchanged on purpose: a clone without a remote (`RemoteNoRemote`), a remote branch that is gone (`RemoteNotPushed`: `start` keeps its "does not exist" refusal, `approve` keeps passing), `needReset` (a local copy that does not hold the submitted commit is still reset by `start`).
- `RewrittenRemote` is asked only for `RemoteDiverged` and `RemoteLocalAhead`. Never for `RemoteSame` or `RemoteBehind`: there the local branch is contained in the remote's current position, which its first loop reads as "an old copy".
- `RewrittenRemote` keeps its behavior: the close E2E suite (`^TestClose_Remote_Rewr`) is the regression net of the move and must stay green untouched.
- Tests: every assertion in a named `t.Run`; shared setup and the call under test run once above them. Every new test name holds `Rewritten`, so `-run "Rewritten"` selects them.
- Lint (`.golangci.yml`: `wrapcheck`, `nlreturn`): wrap errors of other packages, return same-package errors as they are.
- Project rules: run GitNexus `impact` (upstream) on `rewrittenRemote`, `startNeed`, `bringLocal` and `checkApprovable` before editing each and report the risk (each task has the step; without the MCP server: `node .gitnexus/run.cjs impact "<symbol>" --direction upstream --repo .`); `rewrittenRemote` changes package, which GitNexus `rename` does not do: cut and paste the declaration and qualify its one call site by hand; run `detect_changes` before handing over (`node .gitnexus/run.cjs detect-changes --scope all --repo .`). The user commits: no task commits.

## Review Focus

1. **The developer drops the submitted commit (`git reset --hard HEAD~1`, forced push)** → the remote branch is now an *ancestor* of the reviewer's copy (`RemoteLocalAhead`, not diverged). `review approve` must refuse; today it approves the dropped commit and offers to push it back. (Task 2.) Same shape one commit later: the developer drops a commit pushed *after* the submission, which the reviewer already took. The remote still holds the submitted commit, the reviewer is "ahead", and the dropped commit would pass for the reviewer's own. The spec scopes the reflog check to a diverged branch; this plan runs it for `RemoteLocalAhead` too. (Task 3.)
2. **The way out the message names really works** → after the refusal, `review reject` succeeds with a local branch on the old history, the developer's `review request` starts round 2 on the new tip, and `review start` brings the reviewer to it. (Task 2.)
3. **The reviewer holds unpushed commits of their own when the submitted commit is rewritten** → `approve` refuses with the shared message and the local branch does not move: nothing of theirs is lost. (Task 2.)
4. **The reviewer runs the command the message prints** → after `git checkout -B …` or `git rebase --onto …`, `review approve` succeeds and covers the new tip. A printed command that leaves the reviewer stuck is worse than none. (Task 3.)
5. **A rewrite already followed, then an ordinary divergence** → the reflog still holds the old positions; the advice must be `git merge` again, not a second "rewritten". (Task 3.)

---

### Task 1: Move `rewrittenRemote` to `issueflow`

**Files:**
- Modify: `cmd/issue/close_remote.go:98-133` (remove `maxRefLog` and `rewrittenRemote`), `:55` (the call)
- Modify: `cmd/issueflow/reviewed.go` (add both after `RemoteOf`, :101)
- Modify: `CLAUDE.md:299` (`rewrittenRemote` → `issueflow.RewrittenRemote`)

**Interfaces:**
- Produces: `issueflow.RewrittenRemote(ctx context.Context, c *git.Client, name, remoteRef string) (oldRemote string, own bool)` — same body, same doc comment with its first word now `RewrittenRemote` (and the `ponytail:` note kept), `maxRefLog` moves with it and stays unexported.

- [ ] **Step 1: Impact** — GitNexus `impact` upstream on `rewrittenRemote`; expect one caller (`checkRemoteBranch`).

- [ ] **Step 2: Move and export** the function and `maxRefLog`; `checkRemoteBranch` calls `issueflow.RewrittenRemote`. No other edit.

- [ ] **Step 3: Run the regression net**

Run: `mise exec -- go test ./cmd/issue/... -run "^TestClose_Remote" -v && mise exec -- go build ./...`
Expected: PASS, including `TestClose_Remote_RewrittenStaleCopy`, `_RewrittenUnderOwnCommits`, `_RewriteAlreadyFollowedIsOrdinaryDivergence`.

---

### Task 2: One refusal when the remote branch does not hold the submitted commit

**Files:**
- Modify: `cmd/review/start.go:111-115` (`startNeed`), `:25-27` (`Long`)
- Modify: `cmd/review/deps.go:198-220` (`checkApprovable` and its comment)
- Test: `cmd/review/start_e2e_test.go`, `cmd/review/decision_e2e_test.go`

(`approve`'s `Long` is rewritten once, in Task 3.)

**Interfaces:**
- Produces: `errNotOnRemote(remoteRef, featureSHA string) error` in `cmd/review/start.go`; `(*startRig).devAmendPush(t *testing.T, name string) string` in `start_e2e_test.go` (Task 3 uses both the helper and the fact that `assertApproveRefused` returns the error).

- [ ] **Step 0: Impact** — GitNexus `impact` upstream on `startNeed` and `checkApprovable`; report callers and risk before editing.

- [ ] **Step 1: Test helpers**

In `start_e2e_test.go`:

```go
// devAmendPush amends the tip of the developer's feature branch, adding name,
// and force-pushes it: the remote branch is rewritten and the reviewer has not
// fetched it. It returns the new tip.
func (r *startRig) devAmendPush(t *testing.T, name string) string
```

(write the file, `git add`, `git commit -q --amend -m "feat: rewritten"`, `git push -q --force origin startBranch`, all in `r.dev.dir`.)

In `decision_e2e_test.go`, make `assertApproveRefused` return the `err` it got (callers that ignore it are unchanged).

- [ ] **Step 2: Write the failing tests**

`TestReviewStart_RewrittenSubmittedCommitRefuses` (`start_e2e_test.go`) — `newStartRig(t, nil)`, `submitted := rig.stateOf(t).FeatureSHA`, `rig.devAmendPush(t, "amended.txt")`, `err := rig.start(t)`:

| `t.Run` | Assert |
|---|---|
| `start refuses and names the submitted commit` | `err != nil`, holds `submitted[:7]` |
| `the message names both causes` | holds `has not pushed` and `rewritten` |
| `the message names the way out` | holds `git zf review reject`, `git zf review cancel`, `git zf review request` |
| `the message never says to merge` | lacks `git merge` |
| `HEAD is unchanged` | `symbolic-ref --short HEAD` is `main` |
| `no start op` | `rig.reviewerOf(t) == ""` |

In the existing `TestReviewStart_SubmittedCommitNotOnRemoteRefuses`, add `t.Run("the message is the shared one", …)`: `err` holds `git zf review reject`.

`TestReviewApprove_RewrittenSubmittedCommitRefuses` (`decision_e2e_test.go`) — a table, a rig per row, each row parallel:

| Row | Setup after which approve runs |
|---|---|
| `amended` | `startedRig(t)`; `rig.devAmendPush(t, "amended.txt")` |
| `amended, under the reviewer's own commit` | `startedRig(t)`; `commitFile(t, rig.dir, "nit.txt")`; `rig.devAmendPush(…)` |
| `dropped: the remote is now behind the reviewer's copy` | `newStartRig(t, func(dev string) { commitFile(t, dev, "extra.txt"); gitIn(t, dev, "push", "-q", "origin", startBranch) })`; `rig.start(t)`; in `rig.dev.dir`: `reset -q --hard HEAD~1`, `push -q --force origin startBranch` |

Per row: `before := tipOf(t, rig.dir, startBranch)`; `err := assertApproveRefused(t, rig, "git zf review reject")`; then `t.Run("the message never says to merge")` (`err` lacks `git merge`) and `t.Run("the branch did not move")` (`tipOf == before`).

`TestReviewApprove_RewrittenSubmittedCommit_RejectThenNewRound` — `startedRig(t)`, `newTip := rig.devAmendPush(t, "amended.txt")`, then in order `runReviewReject(ctx, rig.reviewer, "77", "rewritten")`, `runReviewRequest(ctx, rig.dev.deps(), "77", startBranch)`, `reviewpkg.Fetch(ctx, rig.reviewer.client, false)` (`runReviewStart` leaves the fetch of the review refs to its caller), `rig.start(t)`; `t.Fatalf` on an error of the first three:

| `t.Run` | Assert |
|---|---|
| `round 2 is in review on the new tip` | `rig.stateOf(t)`: `Round == 2`, `Status == StatusInReview`, `FeatureSHA == newTip` |
| `start brings the reviewer to the new history` | start's `err == nil`, `tipOf(t, rig.dir, startBranch) == newTip` |

- [ ] **Step 3: Run them to see them fail**

Run: `mise exec -- go test ./cmd/review/... -run "Rewritten|SubmittedCommitNotOnRemote" -v`
Expected: FAIL — start's message lacks `rewritten`; approve's holds `git merge` (rows 1–2) or approve succeeds (row 3). `_RejectThenNewRound` may already pass: it pins the exit.

- [ ] **Step 4: Implement**

`errNotOnRemote` in `start.go`, exact copy:

```go
// errNotOnRemote is what start and approve refuse with when remoteRef does
// not hold the submitted commit. Refs alone cannot tell the two causes apart.
func errNotOnRemote(remoteRef, featureSHA string) error {
	return fmt.Errorf(
		"branch %s does not hold the submitted commit %s: either the developer has not pushed it yet, "+
			"or the branch was rewritten (a forced push). If it was rewritten, do not merge it: "+
			"run git zf review reject (it needs no local branch) or have the developer run git zf review cancel, "+
			"then the developer runs git zf review request for the new history",
		remoteRef, short(featureSHA))
}
```

- `startNeed` :111-115 returns `errNotOnRemote(remoteRef, featureSHA)` in place of its own `fmt.Errorf`.
- `checkApprovable`: after `RemoteOf`, for every `rel` other than `RemoteNoRemote` and `RemoteNotPushed`, check `c.IsAncestor(ctx, st.FeatureSHA, "refs/remotes/"+remoteRef)` and return `errNotOnRemote(remoteRef, st.FeatureSHA)` when false — **before** the `RemoteBehind || RemoteDiverged` test (row 3 is `RemoteLocalAhead`). An error of `IsAncestor` is returned as it is, `return err //nolint:wrapcheck // names the command`, as the `RemoteOf` error two lines above: swallowed, it would read as "not on the remote" and print the wrong refusal. Update the function comment: a third refusal.
- `Long` of `start`: "Nothing is changed when the command refuses: the remote branch does not hold what the developer submitted (not pushed yet, or rewritten since by a forced push: run git zf review reject so a new review can be requested), or the branch must move and the working tree has uncommitted changes."

- [ ] **Step 5: Run the review suite**

Run: `mise exec -- go test ./cmd/review/... -v -run "^TestReview(Start|Approve|Reject)"`
Expected: PASS.

---

### Task 3: A rewrite of commits made after the submission is followed, not merged

**Files:**
- Modify: `cmd/review/deps.go` (`checkApprovable` :212-217, new `followRewritten`)
- Modify: `cmd/review/start.go` (`localNeed` :64-70, the end of `startNeed` :134-135, `bringLocal` :153 and :166-169)
- Modify: `cmd/review/approve.go:21-23` (`Long`), then `make docs-gen`
- Modify: `website/docs/workflows/review.md:36-58` (steps 2 and 3), `CLAUDE.md` ("Testing the review chains")
- Test: `cmd/review/start_e2e_test.go`, `cmd/review/decision_e2e_test.go`

**Interfaces:**
- Consumes: `issueflow.RewrittenRemote` (Task 1); `devAmendPush`, `assertApproveRefused` returning `err` (Task 2).
- Produces: `followRewritten(ctx context.Context, c *git.Client, branchName, remoteRef string) string` in `cmd/review/deps.go` — the command that brings `branchName` to a rewritten `remoteRef`, `""` when the reflog shows no rewrite.

- [ ] **Step 0: Impact** — GitNexus `impact` upstream on `startNeed`, `bringLocal` and `checkApprovable`; report callers and risk before editing.

- [ ] **Step 1: Test helper** (`decision_e2e_test.go`)

```go
// movedOnRig is a startedRig whose developer pushed one more commit that the
// reviewer took with a second start: the reviewer's branch and the remote one
// are both on it, past the submitted commit. It returns that commit.
func movedOnRig(t *testing.T) (rig *startRig, oldRemote string)
```

(`startedRig`; `commitFile(t, rig.dev.dir, "more.txt")` + push; `rig.start(t)`; `rig.stdout.Reset()`.) The second start's fetch is what puts `oldRemote` in the tracking ref's reflog.

- [ ] **Step 2: Write the failing tests**

With `remote := "origin/" + startBranch`:

`TestReviewApprove_RewrittenAfterSubmission` — four parallel rows on `movedOnRig`. With `checkoutB := "git checkout -B " + startBranch + " " + remote` and `rebaseOnto := "git rebase --onto " + remote + " " + oldRemote[:7] + " " + startBranch`; "amend" is `rig.devAmendPush(t, "amended.txt")`, "drop" is, in `rig.dev.dir`, `reset -q --hard HEAD~1` then `push -q --force origin startBranch` (the remote is back on the submitted commit: `RemoteLocalAhead`):

| Row | Reviewer commits `nit.txt` first | Rewrite | `want` (the printed command) |
|---|---|---|---|
| `amended, an old copy` | no | amend | `checkoutB` |
| `amended, under the reviewer's own commit` | yes | amend | `rebaseOnto` |
| `dropped, an old copy` | no | drop | `checkoutB` |
| `dropped, under the reviewer's own commit` | yes | drop | `rebaseOnto` |

Per row: `err := assertApproveRefused(t, rig, want)`, then:

| `t.Run` | Assert |
|---|---|
| `the message says the branch was rewritten` | `err` holds `rewritten` |
| `the message never says to merge it` | `err` lacks `git merge ` + remote |
| `after the printed command approve succeeds` | `gitIn(t, rig.dir, strings.Fields(want)[1:]...)`, then `runReviewApprove` returns nil and `rig.stateOf(t).Approvals[0].ApprovedSHA == tipOf(t, rig.dir, startBranch)` |
| (`rebaseOnto` rows) `the reviewer's commit is in the approved history` | `nit.txt` exists in `rig.dir` and `Approvals[0].HasCommits` |
| (`dropped, an old copy`) `the dropped commit is not approved` | `Approvals[0].ApprovedSHA == st.FeatureSHA`, `!HasCommits` |

`TestReviewApprove_RewrittenThenFollowed_OrdinaryDivergenceMerges` — `movedOnRig`, `devAmendPush`, `gitIn(t, rig.dir, "fetch", "-q", "origin")`, `gitIn(t, rig.dir, "checkout", "-q", "-B", startBranch, remote)`, `commitFile(t, rig.dir, "nit.txt")`, then the developer commits `again.txt` and pushes without force. `assertApproveRefused(t, rig, "git merge "+remote)`; `t.Run("it is not called a rewrite")`: `err` lacks `rewritten`.

`TestReviewStart_RewrittenAfterSubmission` (`start_e2e_test.go`) — the same four rows; after the rewrite, `rig.stdout.Reset()`, `before := tipOf(…)`, `err := rig.start(t)`:

| `t.Run` | Assert |
|---|---|
| `start succeeds` | `err == nil` |
| `the branch is left alone` | `tipOf == before` |
| `stdout says the branch was rewritten and gives the command` | holds `rewritten` and the row's `want` |
| `stdout never says to merge it` | lacks `git merge ` + remote |

The existing `TestReviewStart_UnpushedReviewerCommitsAndRemoteMoved` (still `git merge`) and `TestReviewApprove_RemoteAheadRefuses` stay as they are: the ordinary cases. So does `TestReviewApprove_RecordsFeatureTip` (a reviewer genuinely ahead still approves). In `TestReviewStart_KeepsUnpushedReviewerCommits` add `t.Run("a reviewer ahead is not told of a rewrite", …)`: stdout lacks `rewritten`.

- [ ] **Step 3: Run them to see them fail**

Run: `mise exec -- go test ./cmd/review/... -run "RewrittenAfterSubmission|RewrittenThenFollowed" -v`
Expected: FAIL on the `git merge` advice; `_RewrittenThenFollowed_…` passes already (it pins Review Focus 5).

- [ ] **Step 4: Implement**

`followRewritten` calls `issueflow.RewrittenRemote(ctx, c, branchName, remoteRef)`: `""` when `oldRemote == ""`; `"git rebase --onto <remoteRef> <short(oldRemote)> <branchName>"` when `own`; `"git checkout -B <branchName> <remoteRef>"` otherwise.

`checkApprovable`, only when `rel` is `issueflow.RemoteDiverged` or `issueflow.RemoteLocalAhead` and `followRewritten` is not `""` (exact copy):

```go
return fmt.Errorf(
	"%s was rewritten (a forced push): merging it would bring back the commits the rewrite dropped. "+
		"Follow it (%s), look at the new history, then approve",
	remoteRef, follow)
```

Otherwise today's behavior, unchanged: the `git merge` error for `RemoteDiverged`, nil for `RemoteLocalAhead`.

`startNeed`: a new `needAhead // commits the remote branch lacks: the reviewer's own, or ones a rewrite dropped`, returned for `issueflow.RemoteLocalAhead` in place of the final `needNothing` (which stays for `RemoteSame`). `bringLocal` checks it out like `needNothing`.

`bringLocal`, cases `needWarnDiverged` and `needAhead`, when `followRewritten` is not `""` (exact copy); else today's `git merge` lines for `needWarnDiverged` and nothing for `needAhead`:

```go
fmt.Fprintf(out,
	"%s was rewritten (a forced push). Do not merge it: that would bring back the commits the rewrite dropped.\n"+
		"Follow it before you approve:\n  %s\n",
	remoteRef, follow)
```

- [ ] **Step 5: Run the review suite**

Run: `mise exec -- go test ./cmd/review/... -v -run "^TestReview(Start|Approve|Reject)"`
Expected: PASS.

- [ ] **Step 6: Documentation**

- `approve.go` `Long`, second paragraph (:21-23), replaced by exactly:

  ```
  The command fetches first and refuses when you have no local copy holding the
  submitted commit (run git zf review start), when the remote branch does not
  hold the submitted commit (not pushed, or rewritten by a forced push: reject
  the review and the developer requests a new one), or when the remote branch
  holds commits yours lacks: the approval would not cover them. A remote branch
  that was rewritten is never to be merged: the refusal gives the command that
  follows it.
  ```

  Run `make docs-gen`; `make docs-check` passes (it also picks up Task 2's `start` `Long`).
- `website/docs/workflows/review.md`, step 2: a copy holding your own commits is left alone, and when the remote branch was rewritten since, `start` prints the command to follow it instead of `git merge`; add that `start` refuses when the remote branch does not hold the commit submitted (not pushed, or rewritten: `review reject` or `review cancel`, then a new `review request`). Step 3, `approve`: refused too when the remote branch no longer holds the submitted commit; for a rewritten branch the message gives `git checkout -B` or `git rebase --onto`, never a merge.
- `CLAUDE.md`, "Testing the review chains": one paragraph — `errNotOnRemote` is the one refusal of `startNeed` and `checkApprovable` when the remote branch does not hold `FeatureSHA`; `followRewritten` (`issueflow.RewrittenRemote`) replaces the `git merge` advice of `bringLocal` and `checkApprovable` for a rewritten branch; the filter `mise exec -- go test ./cmd/review/... -run "Rewritten" -v`.

- [ ] **Step 7: Whole tree**

Run: `mise exec -- go test ./... && make lint && make docs-check`, then GitNexus `detect_changes` (scope all).
Expected: PASS, no lint finding, changes limited to `rewrittenRemote`'s move, `startNeed`, `bringLocal`, `checkApprovable`, the two `Long` texts and their tests/docs.

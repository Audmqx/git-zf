# Rewritten branch seen after a clone

## The bug

`issueflow.RewrittenRemote` (`cmd/issueflow/reviewed.go`) tells a forced push
from an ordinary divergence by reading the positions the remote-tracking ref
had, through `git.Client.RefLog`. `git clone` writes no reflog for a tracking
ref, so the position a clone got by cloning is unknown to it.

During a review: the developer submits F, pushes X on top, the reviewer clones
(tracking ref at X, local branch at X), the developer rewrites X with a forced
push, the reviewer fetches.

- X dropped (remote back at F): the local branch reads as ahead of the remote
  by a commit of the reviewer. `git zf review approve` approves X.
- X amended into X': the branches read as diverged. `review start` and
  `review approve` advise `git merge`, which brings X back.
- `git zf issue close` (`checkRemoteBranch`) offers the same merge for an
  amended X. For a dropped X it asks nothing at all: it returns at once on
  `RemoteLocalAhead`, without calling `RewrittenRemote`, and goes on to merge
  X. That second gap does not come from the clone (a clone that knows the
  rewrite from its reflog has it too); it is closed here because the goal
  below cannot hold without it.

## Why the position is not lost

The fetch that follows the forced push writes the first reflog entry of the
tracking ref: `X → X'`. `RefLog` runs `git log -g --format=%H`, which prints the
new side of each entry: `X'` alone. X is the old side of the oldest entry, and
`git rev-parse <ref>@{N}`, N being the number of entries, returns it (checked
on git 2.47.3: one entry `cff4e22 → 42ae867`, `@{1}` gives `cff4e22`).

## Goal

After a clone, a forced push that the clone then fetches is recognized by
`review start`, `review approve` and `issue close`, with the answers they
already give for a rewrite:

- local branch contained in the old position (both cases above): old copy,
  `git checkout -B <branch> <remote>`, no merge offered, no approval;
- reviewer's commits on top of X: `git rebase --onto <remote> <X> <branch>`.

## Non-goals

- The wrong `--onto` base after two forced pushes (its own ROADMAP entry).
- A position the remote had before the clone, or one whose reflog entry
  expired: nothing in the clone records it.
- A clone with `core.logAllRefUpdates = false`: no reflog at all, as today.

## Anti-goal

An ordinary divergence must never read as a rewrite: the close would refuse a
merge that is the right thing to do. This is what rules the local reflog out
(below).

## Approaches

1. **Old side of the tracking ref's oldest reflog entry (picked).** An exact
   position of the remote branch, one more git process, `RewrittenRemote`
   unchanged.
2. **Creation entry of the local branch's reflog.** Holds X too (`branch:
   Created from refs/remotes/origin/feat`), but the same reflog holds every
   commit the reviewer made: only the creation entry is usable, and it says
   where the branch started, not where the remote was (a branch created from a
   commit, then pulled). A heuristic with filtering rules.
3. **Both.** The cases 2 adds over 1 are the ones where 2 guesses.

Picked: 1, by the user, on the recommendation above.

## Design

### `git.Client.RefLog`

`RefLog(ctx, ref)` returns one more commit after the entries it returns today:
the old side of the oldest entry.

- An empty `ref`, or one starting with `-`, gives nil without running git, as
  `HasCommit` does: the method is exported and its argument reaches two
  command lines.
- The entries are listed with `git rev-list -g <ref> --`, no longer with
  `git log -g --format=%H`: N below is a count of lines, and `git log` obeys
  the user's `log.*` settings (`log.showSignature` is likely where
  `require-signed` is on). Plumbing prints one hash per entry.
- The old side is read with `git rev-parse --verify --quiet
  <ref>@{N}^{commit}`, N being the number of entries.
- Nothing is appended when the reflog is empty (still nil), when the command
  fails, or when the answer is the hash of the last entry already listed.
  A ref created by a fetch has a null old side: on git 2.47.3 the command
  then fails (exit 128, checked), and the comparison with the last entry
  covers a git that would answer with the new side instead. No comparison
  with a zero hash: its length depends on the object format.
- The doc comment of `RefLog` says "the commits ref pointed to, newest first,
  the one before its oldest entry included".

`RewrittenRemote` is not edited. It already cuts the list at `maxRefLog`, and
the appended commit is the last of the list: a reflog longer than 50 entries
loses it, which is fine (that clone has fetched fifty times: the clone-time
position is far behind).

`RefLog` has one caller (`RewrittenRemote`), so no other reader sees the extra
commit.

### `checkRemoteBranch`

The rewrite check runs for `RemoteLocalAhead` too, as `review start`
(`needAhead`) and `checkApprovable` already do, before the early return:

- `RemoteLocalAhead` and `RewrittenRemote` names an old position → the close
  stops with `ErrRemoteMoved` and `printRewritten`, as for a diverged branch;
- `RemoteLocalAhead` and no old position (the ordinary case: commits not
  pushed yet) → the close goes on as today, nothing printed.

The check for `RemoteLocalAhead` comes before `CommitsAhead` is run: a close
of a branch with commits not pushed yet, the ordinary case, spawns nothing
more than `RewrittenRemote`. `printRewritten` needs no change: it reads
`RemoteRef`, `Branch`, `LocalTip` and `RemoteTip` of the offer, never
`Commits` or `Merge`, and its two messages hold when the remote has no commit
the local branch lacks.

### Calls made by the writer of this spec, to be checked

- **Older git.** The project's floor is git 2.38 (`merge-tree --write-tree`,
  `git/merge.go`). From memory, `@{N}` for N equal to the number of entries
  resolves to the old side of the oldest entry since git 2.31 ("refs: allow
  @{n} to work with n-th oldest entry"). Only 2.47.3 was run. Before any other
  code, the builder runs these three probes on a git 2.38 or 2.39 (Debian 12)
  and on 2.43 (Ubuntu 24.04), each with `git rev-list -g <ref> --` then `git
  rev-parse --verify --quiet <ref>@{N}^{commit}`, N being the number of lines
  of the first:
  1. a tracking ref after a clone and one forced fetch: `@{1}` gives the
     commit the clone had;
  2. a tracking ref created by a fetch, then updated twice: `@{3}` fails, or
     gives the third line again;
  3. probe 1 on `refs/remotes/origin/77@feat@x`.

  If probe 1 or 3 fails on one of those versions, the design does not hold
  there and comes back to the user: a silent fallback to today's behaviour is
  not an answer.
- **The close on a branch ahead of a rewritten remote.** Added after review
  of this spec; it widens the change beyond `RefLog`. The alternative is to
  leave `checkRemoteBranch` alone and say that the close catches an amended
  commit only.
- **No file read.** `.git/logs/...` is not read directly: a reftable
  repository has no such file.

## Tests

Every scenario in a `t.Run`, on real on-disk repos, the reviewer's repo made
by a real `git clone` (the existing rewrite tests fetch into an existing
clone, which is why they pass today).

- `git/git_test.go`, `TestRefLog`:
  - a ref without a reflog still gives nil; `""` and `"-x"` give nil;
  - a tracking ref after a clone then a forced fetch gives `[new, old]`;
  - several entries after a clone: clone at A, fetch B, forced fetch of C →
    `[C, B, A]` (an off-by-one on N passes a one-entry test);
  - a ref created by a fetch, then updated twice → its three entries, no
    fourth one (checked on git 2.47.3: `@{3}` fails with "only has 3
    entries");
  - the clone cases above on a tracking ref named as git-zf names its
    branches, `refs/remotes/origin/77@feat@x`: the `@` of the name must not
    confuse `@{N}` (checked on git 2.47.3: `@{2}` resolves on that name);
  - with `log.showSignature = true` in the repository's config and a signed
    commit in the reflog (`gittest.SSHSigner`), the result is the same.
- `cmd/issueflow`: `RewrittenRemote` after a clone, X dropped → `(X, false)`;
  X amended → `(X, false)`; reviewer's commit on X, X amended → `(X, true)`;
  reviewer's commit on X, X dropped → `(X, true)`; reviewer's commit on X,
  remote gained a commit on X → `("", false)`.
- `cmd/review/decision_e2e_test.go` and `start_e2e_test.go`: the four
  `rewriteCases` (amended or dropped, old copy or reviewer's commits on top)
  run a second time on a reviewer made by a clone, through one rig helper
  shared by both files. `review approve` refuses each with the "was
  rewritten" message; `review start` prints the rewrite warning for each, the
  dropped X included (today it prints nothing there); the command advised is
  `git checkout -B` for an old copy and `git rebase --onto <remote> <X>
  <branch>` for the reviewer's commits, never `git merge`.
- `cmd/issue/close_remote_e2e_test.go`: after a clone, the close stops with
  `ErrRemoteMoved`, without asking `ConfirmTakeRemote` and without a merge,
  on the same four cases. `TestClose_Remote_LocalAhead` stays green
  unchanged.
- Three existing tests guard the anti-goal and stay green unchanged:
  - `TestReviewApprove_RewrittenNotReported_ReviewerPushedThenAhead`: the old
    side of a push by the reviewer is still in the remote branch;
  - `TestReviewApprove_RewrittenThenFollowed_OrdinaryDivergenceMerges` and
    `TestClose_Remote_RewriteAlreadyFollowedIsOrdinaryDivergence`: the
    position the rewrite dropped is neither under the local branch nor above
    it once the rewrite was followed.

## Left to the builder

- Whether the test rigs can clone with their existing helpers or need a small
  one.
- `CLAUDE.md`: one sentence in the paragraph on `issueflow.RewrittenRemote`
  (the position before the oldest reflog entry is read too, so a clone sees a
  rewrite it fetched).
- `ROADMAP.md`: the entry is already removed in the working tree.
- The doc comment of `checkRemoteBranch` (`cmd/issue/close_remote.go`): "nil
  means the remote branch holds nothing the local one lacks" is no longer the
  whole rule, a branch ahead of a rewritten remote stops the close too.
- `CLAUDE.md`, the `checkRemoteBranch` item of "Testing the review chains":
  "A diverged remote branch that was rewritten" becomes a branch diverged
  from, or ahead of, a rewritten remote branch.

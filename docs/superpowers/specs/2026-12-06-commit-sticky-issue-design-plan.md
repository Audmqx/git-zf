# Commit with a sticky issue on a plain branch — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `git zf commit --issue <id>` stores an issue for the current plain
branch in the clone's git config; the following commits on that branch are
prefilled as on an issue branch until `--issue ""` forgets it.

**Architecture:** Four small methods on `git.Client` (the branch `HEAD`
points to, and read / write / unset of `branch.<name>.zf-issue`, always
`--local`). `cmd/commit` reads the branch name once, keeps today's two stages
(branch name, record in progress) and adds the config key as a third. The
flag is handled in two steps: `checkIssueFlag` at the top of `runE` refuses
or accepts and writes nothing; `store` writes or unsets the key once the
form is submitted, before the commit. No new package, no new dependency, no
change to the chains.

**Tech Stack:** Go, cobra, the system `git` binary through
`git.Client.output`. Go is run with `mise exec -- go …`.

**Spec:** `docs/superpowers/specs/2026-12-06-commit-sticky-issue-design.md`

## Global Constraints

- Never run `git commit`, `git push`, `git reset` or `git clean`: the changes
  stay in the working tree, the human commits. No task has a commit step.
- Every `git config` call for the key passes `--local`. The key is
  `branch.<name>.zf-issue`, the value is the ID as typed without its one
  leading `#`.
- The key is written or unset after the form is submitted and before
  `client.Commit`, never before the form: an aborted form changes nothing.
- The current branch is read with `git symbolic-ref --quiet HEAD` and
  `strings.CutPrefix(out, "refs/heads/")`. Never `CurrentBranch`, never
  `--short`, in `issueHintFromClient` and in the flag's refusal. The other
  callers of `CurrentBranch` (`proposeCommitPush` among them) are not touched.
- `commit` never fetches: resolving the stored ID is local work only.
- A commit without the flag is never blocked by the key: every read or
  resolve failure gives the ID as typed, or a blank hint. With `--issue`,
  an unexpected failure of `symbolic-ref`, of `branch.Find` or of the write
  is returned.
- "A git-zf branch name" is `branch.Parse` succeeding with a non-empty
  `IssueID()`, for the hint and for the refusal. `branch.Find` and
  `branch.Parse` are not changed.
- "The flag is given" is `cmd.Flags().Changed("issue")`, never a test on the
  value. The value is read with `cmdutil.StringFlag`.
- `--issue` is not in the list of flags that set `Skip`.
- No `--` before the key in the `git config` calls (Decision Log, round 1):
  an ID starting with `-` is refused instead.
- Nothing is written to the chains, the tracker or the issue's state. No
  `Closes #`, no picker, no key in the issue table, no extra printed line.
- Tests: on real on-disk repos; every scenario in a named `t.Run` (also a
  single-assertion test). A test that calls `t.Setenv` is not parallel.
- Project rules (`CLAUDE.md`): run the GitNexus `impact` (upstream) on every
  function before editing it and report the risk; rename a symbol with the
  GitNexus `rename` tool, never find-and-replace; run `detect_changes` when
  the work is done.
- Do not touch `ROADMAP.md` (the user's uncommitted edit).

## Review Focus

Inputs the spec implies and its test list does not name. Each has its test in
the task that owns the code.

1. A hand-edited config holding the key with an empty value
   (`zf-issue =`) or no value (`zf-issue`): the hint is blank, not a footer
   `Refs #` with nothing after it, and `issue.Resolve` is not called
   (Task 1, Task 3).
2. A branch name with a slash, a dot and capitals (`Feat/Login.v2`): the key
   is written, read back and unset under that exact name (Task 1).
3. `--issue 12` typed in a linked worktree: the key lands in the clone's
   shared config and the commit made in that worktree reads it (Task 4).
4. A stored ID `issue.Resolve` rejects for another reason than "unknown" (a
   non-numeric ID under 4 characters, `X1`): kept as typed, no title, no
   error (Task 3).
5. `--issue ""` when the key exists in the global config only: succeeds,
   removes nothing from the global file, and the hint stays blank (Task 4).

## File Structure

| File | Change |
|---|---|
| `git/branch_issue.go` | new: `HeadBranch`, `BranchIssue`, `SetBranchIssue`, `UnsetBranchIssue` |
| `git/branch_issue_test.go` | new: tests of the four methods |
| `cmd/issueflow/track.go` | `validID` exported as `ValidID` |
| `cmd/commit/commit.go` | the reading (three stages on one name), the flag, `commitOptions`, `checkIssueFlag`, `issueFlag.store`, `issueFlag.hint`, the `fillForm` seam, `Long` |
| `cmd/commit/commit_test.go` | `TestIssueHintFromClient_StickyIssue`, `TestIssueFlag`, their global-config siblings, `TestCommitCmd_Issue`; one existing subtest renamed |
| `CLAUDE.md`, `website/docs/workflows/commit.md`, `website/docs/reference/commands/git_zf_commit.md` | docs |

---

### Task 1: the git wrappers

**Files:**
- Create: `git/branch_issue.go`
- Test: `git/branch_issue_test.go`

**Interfaces:**
- Produces:
  - `func (c *Client) HeadBranch(ctx context.Context) (string, error)`
    — the branch `HEAD` points to. `"", nil` is "not on a branch": when
    `symbolic-ref` exits with 1 (detached), when its target is outside
    `refs/heads/`, or when nothing follows the prefix. `"", err` for any
    other failure (exit 128, a canceled context). Works on an unborn branch.
  - `func (c *Client) BranchIssue(ctx context.Context, branchName string) (string, error)`
    — the stored ID; `"", nil` when not set (exit code 1) and when the value
    is empty.
  - `func (c *Client) SetBranchIssue(ctx context.Context, branchName, id string) error`
  - `func (c *Client) UnsetBranchIssue(ctx context.Context, branchName string) error`
    — exit code 5 is a no-op.

- [ ] **Step 1: Write the failing tests** in `git/branch_issue_test.go`,
  with the package's `newTestClient(t)` (a repo with one commit on `master`;
  it returns the client and the directory) and plain `git` commands for the
  setup.

  `TestHeadBranch`, one `t.Run` each:
  - on `master` → `"master", nil`;
  - an unborn branch (`git init -b master`, no commit; `NewClientAt`) →
    `"master", nil`;
  - a detached HEAD (`git checkout --detach`) → `"", nil`;
  - a canceled context (`context.WithCancel`, canceled before the call) →
    `""` and a non-nil error;
  - a tag named `master` (`git tag master`) → `"master", nil`, not
    `heads/master`;
  - `HEAD` pointing outside `refs/heads/` (`git symbolic-ref HEAD
    refs/other/foo`; open the client before it if `NewClientAt` refuses such
    a repo) → `"", nil`: not `foo`, the last-segment fallback of
    `DefaultBaseBranch` is not copied, and not `refs/other/foo`
    (`strings.TrimPrefix`).

  The empty-name guard: try one more `t.Run` that writes
  `ref: refs/heads/\n` to `.git/HEAD` by hand and expects `""`. If
  git or `NewClientAt` rejects that repo before `HeadBranch` runs, or
  `symbolic-ref` exits with 128 on it (then `HeadBranch` returns an error,
  rightly, and there is no empty name to see), drop the case and keep the
  guard (not checked while writing this plan).

  `TestBranchIssue`, one `t.Run` each:
  - not set → `BranchIssue` returns `"", nil`;
  - `SetBranchIssue(ctx, "master", "12")` then `BranchIssue` → `"12"`, and
    `git config --local --get branch.master.zf-issue` prints `12`;
  - `SetBranchIssue` with `"13"` on top → `"13"`, one value
    (`git config --local --get-all` prints one line);
  - the config holds two values (`git config --local --add` twice):
    `BranchIssue` returns the last one, `SetBranchIssue("13")` succeeds and
    leaves one value;
  - `UnsetBranchIssue` on a config that holds two values at that moment (its
    own `t.Run` and repo, `--add` twice, no `SetBranchIssue` in between) →
    `nil`, and `git config --local --get-all` prints nothing. A plain
    `--unset` exits with 5 there, the code read as a no-op: this case is the
    only one that tells it from `--unset-all`;
  - `UnsetBranchIssue` with no key set → `nil`;
  - an empty value (`git config --local branch.master.zf-issue ""`) →
    `BranchIssue` returns `"", nil` (Review Focus 1); the same for a
    valueless key (append `[branch "master"]\n\tzf-issue\n` to
    `.git/config` by hand);
  - a linked worktree (`git worktree add -b side <tmp>/wt`, a client opened
    there): `SetBranchIssue(ctx, "side", "12")` → a client on the main tree
    reads `"12"`, and the other way round;
  - branch `Feat/Login.v2` (`git checkout -b`): set, read back `"12"`, the
    key `branch.Feat/Login.v2.zf-issue` exists, unset removes it
    (Review Focus 2).

- [ ] **Step 2: Run them, expect a compile failure**

  Run: `mise exec -- go test ./git/... -run "TestHeadBranch|TestBranchIssue" -v`
  Expected: FAIL, `client.HeadBranch undefined`.

- [ ] **Step 3: Implement the four methods in `git/branch_issue.go`**

  All through `c.output`. The exact commands:
  - `symbolic-ref --quiet HEAD`
  - `config --local --get branch.<name>.zf-issue`
  - `config --local --replace-all branch.<name>.zf-issue <id>`
  - `config --local --unset-all branch.<name>.zf-issue`

  The exit code is read with `errors.As(err, &ee)` on `*exec.ExitError`
  (`gitStderr` wraps with `%w`, as `chain_ref_sync.go:45` relies on), the
  way `succeeds` (`git/git.go`) tells 1 from the rest. Any other failure is
  returned wrapped (`read the current branch: %w`, `read the branch's
  issue: %w`, …). The methods validate nothing: the caller refuses a bad ID.

- [ ] **Step 4: Run the tests, expect PASS**

  Run: `mise exec -- go test ./git/... -run "TestHeadBranch|TestBranchIssue" -v`

---

### Task 2: export `validID`

**Files:**
- Modify: `cmd/issueflow/track.go:44-48,78,86`

**Interfaces:**
- Produces: `func ValidID(id string) bool` in package `issueflow` (same body:
  no `/`, no `@`, no `unicode.IsSpace` rune).

- [ ] **Step 1:** Run GitNexus `impact` on `validID` (upstream), report the
  callers (two, both in `track.go`) and the risk.
- [ ] **Step 2:** Rename with the GitNexus `rename` tool to `ValidID`; the
  doc comment starts with `ValidID reports…`. No behavior change.
- [ ] **Step 3: Verify**

  Run: `mise exec -- go build ./... && mise exec -- go test ./cmd/issueflow/... ./cmd/branch/... -run "TrackPlain" -v`
  Expected: PASS (the existing tests of the refused IDs are the net).

---

### Task 3: reading the key in the hint

**Files:**
- Modify: `cmd/commit/commit.go:172-243` (`issueHintFromClient`,
  `plainBranchState`, `hintFromBranchName`)
- Test: `cmd/commit/commit_test.go`

**Interfaces:**
- Consumes: `HeadBranch`, `BranchIssue` (Task 1); `issue.Resolve`,
  `(*issue.Record).DisplayID`, `Record.Title`.
- Produces (package-private, used by Task 4):
  - `func hintFromBranchName(name string) commitpkg.IssueHint`
  - `func plainBranchState(ctx context.Context, c *git.Client, name string, hint *commitpkg.IssueHint) *branch.State`
  - `func stickyHint(ctx context.Context, c *git.Client, name string) commitpkg.IssueHint`
    — reads the key, then `resolvedHint`.
  - `func resolvedHint(ctx context.Context, c *git.Client, id string) commitpkg.IssueHint`
    — the hint of an ID: `issue.Resolve`, as typed on any error.
  - `issueHintFromClient(ctx, c)` keeps its signature.

- [ ] **Step 1: Write the failing tests** in `cmd/commit/commit_test.go`.

  A helper `setKey(t, dir, branchName, id)` runs
  `git -C dir config --local branch.<branchName>.zf-issue <id>` (reuse
  `mustRun` of `commit_merge_parent_test.go`). Each case builds its own repo
  with `initRepoOnDisk` unless said otherwise.

  `TestIssueHintFromClient_StickyIssue`, one `t.Run` each, asserting the
  whole hint (`IssueID`, `BranchType`, `IssueSubject`):
  - on `master`, key `12` → `{IssueID: "12"}`;
  - on another plain branch (`git checkout -b side`), key `12` on
    `branch.side` → `{IssueID: "12"}`; the key of `master` set to `99` is
    not the one read;
  - an unborn branch (`git init --initial-branch=master`, no commit), key
    `12` → `{IssueID: "12"}`;
  - a detached HEAD (`git checkout --detach`) with `branch.HEAD.zf-issue`
    set to `99` → zero hint;
  - a tag named `master`, key on `branch.master` → `{IssueID: "12"}`; with
    the key on `branch.heads/master` alone → zero hint;
  - a git-zf branch name wins: on `ABC-1@feat@x` with its key set to `99` →
    `IssueID == "ABC-1"`, `BranchType == "feat"`;
  - the same on an unborn branch (`git checkout --orphan 12@feat@x` in a
    repo, key `99`) → `IssueID == "12"`, `BranchType == "feat"`;
  - a tracked free name wins: on `feat/login`, `branchtest.SeedAs(t, c,
    "L1", branch.Op{Branch: "feat/login", BranchType: "feat", Title:
    "Login"}, branch.StatusInProgress)`, key `99` → `{L1, feat, Login}`;
  - a free name whose record is closed (`branch.StatusClosed`), key `12` →
    `{IssueID: "12"}`;
  - a repo issue: `rec, _ := issue.Create(ctx, c, issue.NewIssue{Title:
    "Boot snapshot", BranchType: "test"})`, key `rec.ShortID()` →
    `hint.IssueID == rec.ShortID()`, `hint.IssueSubject == "Boot snapshot"`,
    `hint.BranchType == ""`;
  - a mirrored repo issue (the `OpLinkTracker` append of
    `TestIssueHintFromClient_MirroredRepoIssue`, `TrackerID: "11"`), key
    `rec.ShortID()` → `IssueID == "11"`, the title along;
  - an unknown ID (`ZZ-404`) → `{IssueID: "ZZ-404"}`, no title;
  - an ID `issue.Resolve` rejects as too short (`X1`) → `{IssueID: "X1"}`,
    no title (Review Focus 4);
  - an ambiguous prefix: two repo issues, the key their common prefix of at
    least 4 characters. Two random hashes rarely share one: build it only if
    the package has a way to (a seeded pair, a loop of `issue.Create` until
    two IDs share 4 characters is too slow); else the `X1` case stands for
    "any other error" and this one is dropped (not checked while writing
    this plan);
  - a key with an empty value (`setKey(…, "")`) and a valueless one (written
    by hand in `.git/config`) → zero hint (Review Focus 1);
  - a key with two values (`git config --local --add` twice, `12` then
    `13`) → `{IssueID: "13"}`;
  - on `@feat@x` (`git checkout -b @feat@x`): no key → zero hint,
    `BranchType` empty too; key `12` → `{IssueID: "12"}`, `BranchType`
    empty.

  `TestIssueHintFromClient_GlobalKeyIgnored` (its own top-level function,
  not parallel): write a file holding
  `[branch "master"]\n\tzf-issue = 77\n`, `t.Setenv("GIT_CONFIG_GLOBAL",
  path)`, one `t.Run`: the hint on `master` is zero. The global file must
  also hold `user.name` / `user.email` or the repo must set them locally
  (`initRepoOnDisk` does).

  The three existing `TestIssueHintFromClient*` functions keep their
  assertions and must keep passing. One subtest is renamed
  (`commit_test.go:90`): "returns zero hint gracefully when HEAD is
  unreadable (empty repo)" becomes "returns zero hint on an unborn branch
  with no key": HEAD is readable there with `symbolic-ref`.

- [ ] **Step 2: Run, expect FAIL**

  Run: `mise exec -- go test ./cmd/commit/... -run "TestIssueHintFromClient" -v`
  Expected: the new cases fail (`IssueID = ""`, and the unborn git-zf name);
  the old ones pass.

- [ ] **Step 3: Implement.** Run GitNexus `impact` on `issueHintFromClient`,
  `plainBranchState` and `hintFromBranchName` first.

  - `issueHintFromClient`: `name, err := c.HeadBranch(ctx)`; an error
    (logged with `slog.Debug`) or `""` → zero hint. Then today's flow with `name` handed to `hintFromBranchName(name)`
    and `plainBranchState(ctx, c, name, &hint)`. The one new exit: where the
    free-name stage returns nil today (`return hint`), return
    `stickyHint(ctx, c, name)`. The git-zf-name path never reads the key,
    also when `branch.Load` fails.
  - `hintFromBranchName` returns the zero hint when `b.IssueID() == ""`
    (`@feat@x`): today it keeps `BranchType: "feat"`.
  - `plainBranchState` loses its `CurrentBranch` call and its `"HEAD"` test.
    It keeps swallowing the error of `branch.Find`.
  - `stickyHint`: `c.BranchIssue`; an error (logged with `slog.Debug`) or
    `""` → zero hint, `issue.Resolve` not called. Else
    `resolvedHint(ctx, c, id)`.
  - `resolvedHint`: `issue.Resolve(ctx, c, id)`: found →
    `IssueHint{IssueID: rec.DisplayID(), IssueSubject: rec.Title}`; any
    error → `IssueHint{IssueID: id}`. `BranchType` is never set, and
    `branch.Load` is not asked: a sticky issue is independent of the branch
    chains.
  - Update the doc comment of `issueHintFromClient`: the third stage, local
    to the clone, read only when the name and the records say nothing.

- [ ] **Step 4: Run, expect PASS**

  Run: `mise exec -- go test ./cmd/commit/... -v`

---

### Task 4: the `--issue` flag

**Files:**
- Modify: `cmd/commit/commit.go:21-116` (`Commit`, `GetRootCmd`, `runE`)
- Test: `cmd/commit/commit_test.go`

**Interfaces:**
- Consumes: `HeadBranch`, `SetBranchIssue`, `UnsetBranchIssue` (Task 1);
  `issueflow.ValidID` (Task 2); `hintFromBranchName`, `resolvedHint`,
  `issueHintFromClient` (Task 3); `branch.Find`; `cmdutil.StringFlag`.
- Produces (package-private):
  - `func commitOptions(cmd *cobra.Command, opts tui.CommitOption) tui.CommitOption`
    — the `Skip` loop of today's `RunE` closure, moved as is.
  - `type issueFlag struct { given bool; branch, id string }` — what
    `--issue` asks for: `given` false is "no flag", `id == ""` is "forget".
  - `func checkIssueFlag(ctx context.Context, cmd *cobra.Command, c *git.Client) (issueFlag, error)`
    — the refusals; writes nothing.
  - `func (f issueFlag) hint(ctx context.Context, c *git.Client) commitpkg.IssueHint`
    — not given: `issueHintFromClient`; forget: the zero hint; else
    `resolvedHint(ctx, c, f.id)`. The config is not read for a run that
    carries the flag: the key is not written yet.
  - `func (f issueFlag) store(ctx context.Context, c *git.Client) error`
    — not given: nil; forget: `UnsetBranchIssue`; else `SetBranchIssue`.
  - `fillForm`, an unexported field of `Commit`: the form runner of `runE`,
    with the parameters and results of `commitpkg.FillOutForm` (its history
    parameter typed `*commitpkg.History`, what `OpenHistory` returns: the
    interface `FillOutForm` takes is unexported). Nil, which is what `New`
    leaves, means `commitpkg.FillOutForm`. The one seam of the command: the
    tests set it to play the form (aborted, or submitted) and read what it
    was given, as `fillOutFormWith` does one level down.

- [ ] **Step 1: Write the failing tests** in `cmd/commit/commit_test.go`.

  A helper `issueCmd(t, args ...string) *cobra.Command` returns
  `New(&config.AppConfig{}).GetRootCmd()` after `ParseFlags(args)`, a fresh
  command per call so `Changed` never leaks; a helper
  `keyOf(t, dir, branchName) []string` returns the lines of
  `git config --local --get-all branch.<branchName>.zf-issue` (nil when
  exit code 1). "Checked" below means
  `checkIssueFlag(ctx, issueCmd(t, …), client)`; "stored" means `store`
  called on its result.

  `TestIssueFlag`, one `t.Run` each:
  - `--issue 12` on `master`, checked → `{given, "master", "12"}`, nil
    error, and `keyOf == nil`: the check alone writes nothing; its `hint`
    is `{IssueID: "12"}`. Stored → `["12"]`, and `issueHintFromClient` gives
    `IssueID == "12"`;
  - `--issue '#12'` → `id == "12"`; stored → `["12"]`, not `["#12"]`;
  - `--issue <rec.ShortID()>` of a repo issue titled "Boot snapshot" → the
    `hint` holds the title, with no key in the config;
  - `--issue 12` on an unborn branch, stored → `["12"]`;
  - `--issue 13` on top of `12`, stored → `["13"]`;
  - `--issue 13` when the config holds two values, stored → `["13"]`;
  - `--issue ""` with the key set, checked → `{given, "master", ""}`, the
    key still there, `hint` zero; stored → `keyOf == nil`;
  - `--issue ""` when the config holds two values (`--add` twice, nothing in
    between), stored → nil error, `keyOf == nil`;
  - `--issue ""` with no key set, stored → nil error;
  - a tag named `master`, `--issue 12` stored → `keyOf(…, "master") ==
    ["12"]` and `keyOf(…, "heads/master") == nil`;
  - a free name whose record is closed (`branchtest.SeedAs` …
    `branch.StatusClosed`), `--issue 12` → accepted, stored → `["12"]`;
  - on `@feat@x`, `--issue 12` → accepted (a plain branch), stored →
    `["12"]`;
  - no `--issue` (`issueCmd(t)`, and `issueCmd(t, "--amend")`) with a stored
    key `12` → `given` false, nil error; stored → `["12"]` still; `hint`
    gives `12`;
  - a command that does not define the flag (`&cobra.Command{Use: "git-zf"}`,
    the home screen) with a stored key `12` → the same;
  - `commitOptions(issueCmd(t, "--issue", "12"), tui.CommitOption{}).Skip`
    is false; with `"--issue", "12", "--amend"` it is true;
  - refusals, table-driven, each asserting a non-nil error **and** that
    `keyOf` is what it was before (nil, or `["7"]` when a key was seeded to
    prove nothing is overwritten or removed):
    - a detached HEAD, `--issue 12` and `--issue ""`; nothing under
      `branch.HEAD` either;
    - on `master`, the IDs `a/b`, `a@b`, `a b`, `"a\tb"`, `"a\nb"`, `-12`;
    - on `master` with the key `7`, the IDs `#`, `##12`, `#-12`, `# 12`:
      refused, `["7"]` still (`#` is a missing ID, never an unset);
    - on `ABC-1@feat@x`, `--issue 12` → the error contains `ABC-1`;
    - on an unborn `12@feat@x` (`git checkout --orphan`), `--issue 13` → the
      error contains `12`;
    - on `feat/login` tracked in progress for `L1`, `--issue 12` → the error
      contains `L1`;
    - on `ABC-1@feat@x`, `--issue ""` → the error contains `ABC-1`.
  - a `branch.Find` that fails: on `master`, `--issue 12` → a non-nil error,
    no key; without the flag the hint is still given (zero, or the key's).
    To make it fail, try a ref `refs/zf/branches/broken` holding a valid
    40-hex hash of an object that does not exist (`git update-ref` refuses
    it: write the file under `.git/refs/zf/branches/` by hand). Not checked
    while writing this plan: if `branch.List` reads past it without an
    error, find what does fail it, and if nothing on a real repo does, say
    so and keep the error path untested rather than add a seam for it;
  - a canceled context, `--issue 12` → a non-nil error that does not say
    "detached";
  - a linked worktree (Review Focus 3): `git worktree add -b side <tmp>/wt`,
    a client opened at the worktree, `--issue 12` stored →
    `keyOf(mainDir, "side") == ["12"]` and `issueHintFromClient` on the
    worktree's client gives `"12"`.

  `TestIssueFlag_GlobalKey` (its own top-level function, not parallel,
  Review Focus 5): the global file of Task 3 with `zf-issue = 77` for
  `master`; `--issue ""` stored → nil error, the global file still holds
  `77` (`git config --file <path> --get branch.master.zf-issue`), the hint
  is zero.

  `TestCommitCmd_Issue` (its own top-level function, not parallel: every
  case calls `t.Chdir(dir)`, `runE` opens the repository of the working
  directory). The wiring and the ordering, through `RunE`; the tests above
  keep the full tables.

  A helper `runCommit(t, dir, form formPlay, parent *cobra.Command, args
  ...string) (defaults tui.CommitOption, prefill map[string]any, called
  bool, err error)`: `t.Chdir(dir)`; a `Commit` from `New(cfg)` whose
  `fillForm` records its `defaults` and `prefill`, then plays `form`:
  - `formAbort`: returns `huh.ErrUserAborted`, what the real form returns
    on Esc;
  - `formSubmit`: returns the message `"test: x"` and the `defaults` it was
    given with `AllowEmpty` set, so `client.Commit` really runs in the
    temporary repo.

  `cfg` is a `config.AppConfig` whose commit message has the items `scope`
  and `footer` (built as `commit/form_test.go` builds its own); its zero
  `Push.Propose` skips the push proposal, and the args carry `--no-push`
  besides. With a nil `parent` it runs `cmd.SetArgs(args)` then
  `cmd.ExecuteContext(t.Context())` on a fresh `GetRootCmd()`; else it
  calls `cmd.RunE(parent, nil)`. On the command the client is built from
  (`cmd`, or `parent` when there is one) it sets
  `SetIn(strings.NewReader(""))`, `SetOut(io.Discard)` and
  `SetErr(io.Discard)`: `NewClientForCmd` hands all three to the git
  processes, and a hook's stderr must not land in `go test -v`.

  These tests make real commits, so they must not depend on the host's git
  config:
  - `initRepoOnDisk` gains `run("config", "commit.gpgsign", "false")`, as
    the rigs of `commit_merge_parent_test.go`, `commit_title_test.go` and
    `pullrequest_test.go` have: a global `commit.gpgsign = true` would sign,
    or fail to;
  - a helper `rejectingHook(t, dir)` writes an executable
    `.git/hooks/pre-commit` that exits with 1 and runs
    `git -C dir config --local core.hooksPath .git/hooks`: a global
    `core.hooksPath` would make git ignore the repo's hook. (Verify first
    that `client.Commit` runs hooks: it has a `--no-verify` option, so it
    should.)

  One `t.Run` each, on a fresh `initRepoOnDisk` repo:
  - `--issue 12`, `formSubmit` → nil error, `called`, `keyOf == ["12"]`, a
    new commit (`git rev-list --count HEAD` grew by one), `defaults.Skip`
    is false, and `prefill` equals
    `commitpkg.IssueHint{IssueID: "12"}.Prefill(cfg.CommitMessage)` with
    `prefill["scope"] == "12"` and `prefill["footer"] == "Refs #12"`: this
    commit is prefilled, not the next one only;
  - `--issue '#12'`, `formSubmit` → the same prefill, `keyOf == ["12"]`;
  - a stored key `12`, `--issue ""`, `formSubmit` → `keyOf == nil`,
    `prefill` is empty;
  - a stored key `12`, no flag, `formSubmit` → `["12"]` still,
    `prefill["scope"] == "12"`, `Skip` false;
  - aborted forms write nothing, `formAbort` each, the error being the
    form's: `--issue 12` with no key → `keyOf == nil`; `--issue 13` on a
    stored `12` → `["12"]`; `--issue ""` on a stored `12` → `["12"]`; no
    new commit in any;
  - a rejecting hook, `formSubmit`: `--issue 12` → a non-nil error, no new
    commit, `keyOf == ["12"]` (kept for the retry); a stored key `12` and
    `--issue ""` → a non-nil error, `keyOf == nil`;
  - `--issue 12 --amend` and `--issue 12 --yes`, `formAbort` → `called`
    with `defaults.Skip == true`, `defaults.Amend` true for the first;
  - the home screen: a stored key `12`, `parent` a
    `&cobra.Command{Use: "git-zf"}` with a no-op `RunE`, primed with
    `ExecuteContext(t.Context())` as `homeCmd` of `cmd/home_test.go` does
    (cobra v1.1.3 has no `SetContext`), `formAbort` → `called`, `["12"]`
    still, `prefill["scope"] == "12"`, `Skip` false;
  - refusals, one per kind (a detached HEAD with `--issue 12`; on `master`,
    `--issue a/b` and `--issue '#'`; on `ABC-1@feat@x`, `--issue 12`),
    `formSubmit` → a non-nil error, `called` is false, no new commit,
    `keyOf` unchanged.

- [ ] **Step 2: Run, expect a compile failure**

  Run: `mise exec -- go test ./cmd/commit/... -run "TestIssueFlag|TestCommitCmd_Issue" -v`
  Expected: FAIL, `undefined: checkIssueFlag`.

- [ ] **Step 3: Implement.** Run GitNexus `impact` on `GetRootCmd` (the
  `Commit` method) and `runE` first.

  - Flag, in `GetRootCmd`, bound to no field:
    `f.String("issue", "", `refer this commit and the next ones on the
    current branch to an issue; "" forgets it`)`.
  - `RunE` becomes `return c.runE(cmd, commitOptions(cmd, opts))`; the name
    list in `commitOptions` is unchanged.
  - `runE`, three changes and nothing else moves:
    1. `flag, err := checkIssueFlag(cmd.Context(), cmd, client)` right after
       the client is built, its error returned: before the authors, the
       hint and every form.
    2. `hint := flag.hint(cmd.Context(), client)` in place of
       `issueHintFromClient(…)`.
    3. Between the form and `client.Commit`:
       `if err := flag.store(cmd.Context(), client); err != nil { return
       fmt.Errorf("--issue: %w", err) }`. A form that returns an error has
       returned from `runE` already; a commit that fails comes after.
  - `runE` calls `c.fillForm` in place of `commitpkg.FillOutForm` when the
    field is set, with the same six arguments: an `if c.fillForm != nil { … }
    else { … }` around the two calls. `commitpkg.FillOutForm` cannot be
    assigned to a variable of the field's type (its history parameter is the
    unexported interface, the field's is `*commitpkg.History`). No exported
    name, no option of `New`.
  - `checkIssueFlag`, in this order, writing nothing:
    1. `!cmd.Flags().Changed("issue")` → `issueFlag{}, nil`.
    2. `name, err := c.HeadBranch(ctx)`; an error → returned wrapped
       (`--issue: %w`); `name == ""` →
       `errors.New("--issue: not on a branch (detached HEAD)")`.
    3. `raw := cmdutil.StringFlag(cmd, "issue")`. When `raw != ""`:
       `id := strings.TrimPrefix(raw, "#")` (one `#`, `TrimPrefix` not
       `TrimLeft`), refused when `id == ""`, `strings.HasPrefix(id, "#")`,
       `strings.HasPrefix(id, "-")` or `!issueflow.ValidID(id)` →
       `fmt.Errorf("--issue: invalid issue ID %q: no \"/\", \"@\" or space, no leading \"-\", one \"#\" at most", raw)`.
       When `raw == ""`, `id` is `""`: forget. The test is on `raw`, never
       on `id`: `#` must not become a forget.
    4. `hint := hintFromBranchName(name)`; `hint.IssueID != ""` → refused.
       Else `st, e, err := branch.Find(ctx, c, name)`: an error → returned
       wrapped (`--issue: list branches: %w`), not read as "no record";
       `e != nil && e.Status == branch.StatusInProgress` → refused with
       `st.Slug`. The refusal:
       `fmt.Errorf("--issue: branch %q already belongs to issue %s", name, <id>)`.
       Not `plainBranchState`: it swallows the error, which is right for the
       hint only. Same name, same two questions as the reader.
    5. `return issueFlag{given: true, branch: name, id: id}, nil`.
  - Replace in the command's `Long` "if any commit flag is passed the
    options page is skipped and the flags are used directly" by a wording
    that leaves `--issue` out (it is not a commit option: the options page
    still opens), and insert one paragraph right after "On an issue branch …
    Every field stays editable." and before "A push is proposed":
    "On any other branch, `--issue <id>` sets the issue once: this commit
    and the next ones on that branch are pre-filled with the issue ID as
    the scope, the footer from ref-format and, for an issue of the
    repository, its title in the body, until `--issue ""`. The type is not
    pre-filled. The setting is local to the clone and is kept only when the
    form is submitted." Not "the same way": an issue branch gives the type,
    the flag does not. `Long` keeps the words `pre-filled` and
    `git zf commit` (`TestGetRootCmd_help`).

- [ ] **Step 4: Run, expect PASS**

  Run: `mise exec -- go test ./cmd/commit/... -v && mise exec -- go test ./cmd/ -run "TestGetRootCmd_help" -v`

---

### Task 5: documentation and the whole suite

**Files:**
- Modify: `CLAUDE.md` (a section after "Testing the pull requests")
- Modify: `website/docs/workflows/commit.md`
- Regenerate: `website/docs/reference/commands/git_zf_commit.md`

- [ ] **Step 1: `CLAUDE.md`**, a section "Testing the sticky issue of
  `commit`": the key `branch.<name>.zf-issue` in the clone's config, always
  `--local` (`git/branch_issue.go`); `HeadBranch` and why not
  `CurrentBranch`; the order name → record in progress → key in
  `issueHintFromClient`; `checkIssueFlag` and its refusals (it returns
  the errors the hint swallows), the one leading `#` dropped, `store`
  called after the form and before the commit so that an aborted form
  writes nothing; `Changed("issue")`; `commit` still never fetches. With
  the commands:

      mise exec -- go test ./git/... -run "TestHeadBranch|TestBranchIssue" -v
      mise exec -- go test ./cmd/commit/... -run "TestIssueHintFromClient|TestIssueFlag|TestCommitCmd_Issue" -v

  And one sentence on `Commit.fillForm`: the seam that lets
  `TestCommitCmd_Issue` play the form, aborted or submitted.

- [ ] **Step 2: `website/docs/workflows/commit.md`**: the sentence above
  the flags table (lines 14-16, "if any commit flag is passed the options
  page is skipped") is reworded as `cmd.Long` is in Task 4, so that it does
  not cover `--issue`; a row `--issue <id>` in the flags table, saying that
  it leaves the options page open; and a section "An issue on a plain
  branch" after "Pre-fill on an issue branch": what it prefills (scope,
  footer `Refs #12`, the issue's title in the body; no type), that `#12`
  is read as `12`, that it stays until `--issue ""`, that leaving the form
  with Esc keeps nothing (to forget an issue without committing: `git config
  --local --unset-all branch.<name>.zf-issue`), that it is local to the
  clone and follows a branch
  rename or deletion, that it is refused on a detached HEAD and on a branch
  that already belongs to an issue, and that `Closes #` is typed by hand.
  Update the page's "After this page you know" line.

- [ ] **Step 3: Regenerate the command reference and check it**

  Run: `mise exec -- go run ./internal/docgen -out website/docs/reference/commands && mise exec -- go test ./internal/docgen/...`
  Expected: PASS; `git diff --stat website/docs/reference/commands` shows
  `git_zf_commit.md` alone.

- [ ] **Step 4: Whole suite, lint, graph**

  Run: `mise exec -- go build ./... && mise exec -- go test ./... && golangci-lint run ./...`
  Expected: PASS, no new lint finding.
  Then GitNexus `detect_changes({scope: "all"})`: the changed symbols are
  the ones this plan names; a `partial` or `truncated` answer is run again.

- [ ] **Step 5: By hand, on a terminal** (the E2E tests open no form): on
  `master`, `git zf commit --issue 12` shows scope `12` and footer
  `Refs #12` in the form and still opens the options page; a second
  `git zf commit` shows them again; `git zf commit --issue 99` left with
  Esc, then `git zf commit`: still `12`; last, `git zf commit --issue ""`
  shows a blank form, and once it is submitted the next `git zf commit` is
  blank too. Leave everything uncommitted for the human.

---

## Spec coverage

| Spec item | Task |
|---|---|
| Current branch by `symbolic-ref`, unborn, detached, tag of the same name | 1, 3, 4 |
| Storage: `--local`, `--replace-all`, `--get` exit 1, `--unset-all` exit 5 | 1 |
| Flag: `Changed`, `StringFlag`, no `Skip`; one leading `#` dropped, `#` alone is not a forget | 4 |
| Key written after the form, before the commit; aborted form, rejecting hook; hint from the flag's ID | 4 |
| Refusals before the form; `validID` exported; leading `-`; `#`, `##12` | 2, 4 |
| Refusal returns the errors of `symbolic-ref` and `branch.Find` | 1, 4 |
| `@feat@x` is a plain branch, for the hint and the refusal | 3, 4 |
| Empty or valueless key is "not set" | 1, 3 |
| Form seam; `cmd.Long` | 4 |
| Reading order, one name for the three stages, stale key ignored | 3 |
| Resolving: `DisplayID`, title, as typed on any error, no fetch, no `branch.Load` | 3 |
| No branch type, no extra line | 3 |
| Tests listed in the spec | 1 (wrapper), 3 (reading), 4 (flag; "through the command" is `TestCommitCmd_Issue`) |
| Left to the builder: wrapper, wording, `CLAUDE.md`, website | 1, 4, 5 |
| Non-goals (no record, no `Closes #`, no picker, nothing shared) | nothing is built; Global Constraints |

## Decision Log

- **Plan review round 1:** the four items are taken. Two limits:
  - Item 1: the seam is one unexported field of `Commit`, nil by default;
    the client is not injected (`t.Chdir`, as `cmd/branch/branch_test.go`
    does, is enough). Through `RunE` the refusals are tested one per kind:
    what that level can break is "the error stops the command before the
    form", and the full tables of IDs and branches stay on `applyIssueFlag`,
    parallel and without a chdir.
  - Item 3: the empty-name guard is specified; its test is conditional on
    git accepting a hand-written `HEAD` of `refs/heads/`, which was not
    checked while writing the plan.
- **Spec review rounds 3 and 4, brought into the plan:**
  - `applyIssueFlag` is split into `checkIssueFlag` (before the form, no
    write) and `issueFlag.store` (after the form, before the commit); the
    hint of a run that carries the flag comes from the flag, through
    `resolvedHint`, not from the config.
  - `HeadBranch` returns `(string, error)` instead of `(string, bool)`.
  - The seam now plays a submitted form too, so `TestCommitCmd_Issue` makes
    real commits in its temporary repos; the sentinel `errFormReached` is
    gone.
  - Three things are not checked and are marked so in their task: the way
    to make `branch.Find` fail on a real repo, building an ambiguous
    prefix, and `client.Commit` running a `pre-commit` hook.
- **Plan review round 2:** every item is taken: the three host-isolation
  fixes of `TestCommitCmd_Issue`, the website sentence, the order of the
  by-hand steps, and the two builder notes.

# Commit with a sticky issue on a plain branch

## Intent

Several commits in a row on `master`, or on any branch that is not an issue's
branch, refer to the same tracker issue. Today each one needs `Refs #<id>`
typed in the footer by hand. `git zf commit --issue <id>` sets the issue once
and the next commits on that branch keep it.

## Goals

- `git zf commit --issue 12`: this commit and the following ones on the
  current branch are prefilled as on an issue branch (footer `Refs #12`, scope,
  issue title in the body).
- `git zf commit --issue ""` forgets it.
- Works on any branch whose name and records name no issue, not `master` alone.

## Non-goals

- No branch record, no review, nothing for `issue close` to merge: the issue's
  state is not touched.
- No `Closes #`: the footer is editable, the user types it.
- No picker and no key in the issue table (add when asked).
- Nothing shared: the setting is local to the clone.

## Anti-goal

A commit that names an issue the user did not choose. Hence nothing is
guessed from earlier commits, and the reference is always visible in the form
before the commit is made.

## Approaches

- **A. Sticky flag kept in git config, per branch (picked).** Small, local,
  explicit; reuses the existing hint. Cost: the user must clear it.
- **B. Reuse the reference of the previous commit.** No flag, but on a shared
  branch the previous commit is often someone else's or a merge: wrong issue,
  silently. Rejected by the anti-goal.
- **C. Record the branch as tracked for the issue.** Reuses the chains, but
  `issue close` and the branch table would then treat `master` as the issue's
  branch, and the record is shared. That is the ceremony to avoid.

## Design

- **Current branch:** the flag and the key both name the branch `HEAD` points
  to, read with `git symbolic-ref --quiet HEAD` and
  `strings.CutPrefix(out, "refs/heads/")`, as `DefaultBaseBranch` does for
  the remote's HEAD. Not with `CurrentBranch` (`rev-parse --abbrev-ref`):
  that one fails on an unborn branch, where `git zf commit` makes the first
  commit, and answers `HEAD` with no error when detached. Not with `--short`
  either: when a tag has the branch's name, both answer `heads/<name>`, which
  is neither the config section git cleans up nor a name `branch.Parse` and
  `branch.Find` know. The helper returns `("", nil)` when `symbolic-ref`
  exits with 1 (detached) or the target is outside `refs/heads/`, and
  `("", err)` for any other failure (exit 128: a corrupt HEAD, a canceled
  context), as `succeeds` (`git/git.go`) tells 1 from the rest. "Not on a
  branch" is the empty name: the flag is refused and no key is read
  (`branch.HEAD.zf-issue` is never looked at).
- **Storage:** one key per branch in the clone's own config, the value as
  typed without its leading `#` (`--issue '#12'` stores `12`). git removes the section when the branch is deleted or renames it with
  the branch. Shared by the worktrees of the clone, which is right: a branch is
  checked out in one of them only. Every call passes `--local`:
  - write: `git config --local --replace-all branch.<name>.zf-issue <id>`
    (replaces the value already there, or the several a hand-edited config
    holds: without `--replace-all` git exits with 5 on those);
  - read: `git config --local --get branch.<name>.zf-issue` (the last value
    when there are several); exit code 1 is "not set", not an error. Without
    `--local` a key in `~/.gitconfig` would leak into every clone. An empty
    value (`zf-issue =` or a valueless `zf-issue`, both exit 0 with nothing
    on stdout) is "not set": a zero hint, `issue.Resolve` is not called;
  - unset: `git config --local --unset-all branch.<name>.zf-issue`; exit
    code 5 (no such key) is a no-op, not an error.
- **Flag:** `--issue <id>` on `git zf commit`. One leading `#` is dropped
  first (`--issue=#12` is 12: kept, it would prefill `Refs ##12`), before
  the refusals below. "Forget" is the raw value `""` alone, tested before
  the `#` is dropped: `--issue '#'` is a missing ID and is refused, it never
  unsets. The flag
  does not skip the options form (it is not in the list that sets `Skip`).
- **When the key is written:** after the form is submitted and before
  `client.Commit`, never before the form. A form left with Esc or Ctrl+C
  changes nothing, as in `issue start` and `TrackPlain`; a commit a hook
  rejects keeps the key for the retry. So for the run that carries the flag
  the hint does not come from the config: non-empty, it is resolved from the
  flag's ID (the same resolving as below); empty, it is blank. Then, form
  submitted: write the key, or unset it. A failure to write or unset is an
  error and no commit is made. To forget an issue without committing:
  `git config --local --unset-all branch.<name>.zf-issue`.
  "Given" is `cmd.Flags().Changed("issue")`, never a test on the value: a
  commit without the flag leaves the key as it is. `Changed` is false too when
  `RunE` runs with the root command from the home screen, which does not
  define the flag; the value is read with `cmdutil.StringFlag`.
- **Refusals, before the form opens:**
  - a detached HEAD;
  - an ID holding `/`, `@` or any whitespace (`unicode.IsSpace`: a tab or a
    newline from a shell substitution too), which is `validID` of
    `cmd/issueflow/track.go`, exported and reused, not written again; or
    starting with `-` (git would read it as an option of `git config`); or,
    once the one `#` is dropped, empty (`#`) or still starting with `#`
    (`##12` would store `#12` and prefill `Refs ##12`);
  - a branch that already names an issue: a git-zf branch name, or a free name
    whose record is in progress (`e.Status == branch.StatusInProgress`, the
    test `plainBranchState` makes; a closed or merged record refuses
    nothing). The error says which issue it belongs to. This holds for
    `--issue ""` as well.

  The refusal does not swallow errors, unlike the hint: an unexpected failure
  of `symbolic-ref` or of `branch.Find` is returned (as `TrackPlain` returns
  it), not read as "no record". So the refusal calls `branch.Find` itself, or
  a variant of `plainBranchState` that returns the error; `issueHintFromClient`
  keeps treating any error as a blank hint.
  "A git-zf branch name" is `branch.Parse` succeeding with a non-empty
  `IssueID()`: `@feat@x` parses with an empty one and is a plain branch, for
  the refusal and for the hint alike. `hintFromBranchName` returns the zero
  hint for it (today it keeps `BranchType: "feat"`, which the config stage
  would then carry). `branch.Find` itself is not changed: on `@feat@x` it
  parses the name and loads the chain of the empty ID, which is absent with
  no error, so it never matches a record tracked under that name. Tightening
  `branch.Parse` is another change.
- **Reading** (`issueHintFromClient`, `cmd/commit/commit.go`): the branch
  name is read once, with the helper above, and given to the three stages
  (`hintFromBranchName` and `plainBranchState` take it instead of calling
  `CurrentBranch`); not on a branch, the hint is blank. Then the order of
  today: branch name (`branch.Parse`), then record in progress
  (`branch.Find`); only when both say nothing, the config key. So a branch
  that later becomes an issue's branch ignores a stale key, an unborn one
  included, and the flag's refusal and the hint always read the same name.
- **Resolving the stored ID**, at each commit, local work only (commit never
  fetches): `issue.Resolve`. Found: the hint takes the record's title and
  `rec.DisplayID()` as its ID (the tracker's number when mirrored, else the
  7-character short ID; never `rec.ID`, the 40-character hash). Not found, or
  any other error (ambiguous prefix, unreadable chain): the ID as typed and no
  title (an issue living where git-zf does not look); a commit is never
  blocked.
  Only the issue chains are asked: `branch.Load` is not, so a tracker issue
  that is not mirrored has no title even when a branch chain of that ID
  exists. A sticky issue stays independent of the branch chains.
- **Branch type:** none, the record's `BranchType` is not copied; the type
  field of the form stays as it is.
- **Visibility:** the prefilled scope and footer are the reminder. No extra
  line is printed.
- **Form seam:** `Commit` gets an unexported form func, `commitpkg.FillOutForm`
  by default, that the command tests replace: `runE` opens a real form on
  `/dev/tty` today and every accepting case would hang without one.
- **Help:** `cmd.Long` is brought in line: `--issue` does not skip the options
  page, and the prefill also comes from a sticky issue. It keeps the words
  `pre-filled` and `git zf commit` (`TestGetRootCmd_help`).

## Tests

`cmd/commit/commit_test.go`, on a real repo, each case in a `t.Run`.

Reading (`issueHintFromClient`):

- the key is read on `master`, on another plain branch and on an unborn
  branch (a repo with no commit); the existing subtest "returns zero hint
  gracefully when HEAD is unreadable (empty repo)" is renamed: it is the
  unborn branch with no key, HEAD is readable there;
- `@feat@x` is a plain branch: zero hint without a key, the key's issue and
  an empty `BranchType` with one;
- an empty and a valueless key give a zero hint; a key with two values gives
  the last;
- a detached HEAD with `branch.HEAD.zf-issue` set gives a blank hint;
- a key set in the global config alone (`t.Setenv("GIT_CONFIG_GLOBAL", …)`,
  so the case is not parallel) is ignored;
- a branch that shares its name with a tag reads the key of
  `branch.<name>`, not of `branch.heads/<name>`;
- a git-zf branch name and a tracked free name win over the key, the git-zf
  name on an unborn branch too (`git checkout --orphan 12@feat@x`);
- a free name whose record is closed reads the key;
- a repo issue gives its title, `hint.IssueID == rec.ShortID()` and an empty
  `hint.BranchType`; a mirrored one its tracker number; an unknown ID and an
  ambiguous prefix are kept as typed, with no error.

The wrapper (`git/`): read, write and unset on a branch named `release/1.2`
and from a linked worktree; the branch helper on a detached HEAD (`"", nil`)
and with a canceled context (`"", err`).

The flag (through the command, with the form seam; the tests `t.Chdir`
into the repo, so they are not parallel, and build a fresh `GetRootCmd()`
per run, as `record_ops_e2e_test.go` does, so `Changed` never leaks):

- `--issue 12` writes the key, on an unborn branch too; `--issue 13` on top
  replaces it, also when the config holds two values for the key;
  `--issue ""` removes it, and succeeds when no key is set;
- on a branch that shares its name with a tag, `--issue 12` writes
  `branch.<name>.zf-issue`;
- on a free name whose record is closed, `--issue 12` is accepted;
- a commit without `--issue` leaves a stored key untouched, and so does
  `RunE` run with a command that does not define the flag (the home screen);
- `--issue` alone leaves `Skip` false;
- the prefill the form receives holds `Refs #12` after `--issue 12` and
  `--issue '#12'`, and nothing after `--issue ""`; `--issue '#12'` stores
  `12` in the config;
- `--issue '#'`, `'##12'`, `'#-12'` and `'# 12'` are refused and leave a key
  already there untouched;
- a form that is aborted writes nothing: `--issue 12` leaves no key,
  `--issue 13` leaves the 12 already there, `--issue ""` leaves the key; a
  commit that fails after the form (a rejecting hook) keeps the key written,
  and after `--issue ""` keeps it unset;
- a `branch.Find` that fails stops `--issue` with the error (a way to make
  it fail, to verify: a ref under `refs/zf/branches/` holding a valid
  40-hex hash of an object that does not exist);
- the refusals write nothing: a detached HEAD; an ID with `/`, `@`, a space,
  a tab, a newline or a leading `-`; a git-zf branch name (unborn too) and a
  free name tracked in progress, the error naming the issue; `--issue ""` on
  an issue branch.

## Left to the builder

- The git wrapper for reading, writing and unsetting the key (`git/`), named
  after what is there.
- The wording of the refusals, of the flag's help and of `cmd.Long`.
- The shape of the form seam.
- A paragraph in `CLAUDE.md` and in the website's commit page.

## Decision Log

- **Review round 1, item 3 (`--` before the key in every `git config`
  call):** not taken; the other half of the suggestion is. The key always
  starts with `branch.`, so the ID is the only argument that can start with
  `-`, and it is refused before any call: no tracker gives such an ID and
  `-12` as a commit scope is a typo. One rule in one place instead of a
  convention every call must follow.
- **Review round 2:** the five items are taken as written. One limit on
  item 2: the `symbolic-ref` helper replaces `CurrentBranch` in
  `issueHintFromClient` and in the flag's refusal only. The other callers
  of `CurrentBranch` (`proposeCommitPush` among them) are not touched: they
  are outside this feature and a tag named like a branch is theirs to fix in
  its own change.
- **Review round 3:** every item is taken.
  - Important 1 (abort): the key is written after the form, before the
    commit. Clearing a sticky issue without committing is `git config
    --unset`; not worth a write that an Esc cannot take back.
  - Question, leading `#`: dropped, one only. `Refs ##12` is never what was
    meant, and `#12` is how an issue is written everywhere else.
  - Question, mirror-off: `branch.Load` is not asked, on purpose.
- **Review round 4:** every item is taken. Question, `##12`: refused rather
  than stored as `#12`. One `#` is a habit, two is a typo, and the reason to
  drop the `#` at all was `Refs ##12`.

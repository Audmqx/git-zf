# Fill the commit form from a local AI command

Date: 2026-12-08, revised the same day after a review of the first draft,
and again after the first review of the plan (JSON before the fence, the
interrupt context from the diff on, two test guards).
Size: a small feature (one config key, one key in the form, a diff helper in
`git/`, one new file in `commit/`, a new argument to `FillOutForm`).

## Intent

In `git zf commit`, a key asks a local command (`claude`, `agy`, a sandbox
wrapper, a local model) for a commit message and fills the form with it. The
user reads, corrects and submits as today. Source of the idea: the roadmap
line pointing at rshdhere/vibecheck, which generates a commit message from
the staged diff.

Why a local command and not an API: no key to store, no provider list, no
new dependency. The user already has agent CLIs that are logged in.

## Goals

- git-zf knows no AI tool. It knows one command line from the config.
- The form is filled, never submitted: nothing is committed without the user.
- A customised form (`commit-types`, `commit-message.items`, `select` items
  included) gets matching fields without more configuration.
- A failure, a timeout or a ctrl+c during the wait costs one warning line
  and gives the form back as it was. Never an error out of `commit`.

## Non-goals

- API keys, providers, model choice, usage dashboard.
- Running without being asked (no auto-fill on open).
- Text for issues, pull requests or reviews.
- Detecting that a generated message went stale after a toggle changed.

## Anti-goals

- The user's typing lost: answers already in the form (the issue hint's
  `Refs #12` footer, a type already picked) survive a generation that
  returns nothing usable for that field, and survive a failed one entirely.
- A half-typed form committed because a key was read as "submit".
- An escape sequence from the command or the model reaching the terminal or
  the commit message.

## Approaches

- **A. git-zf sends the diff (picked).** git-zf computes the diff and pipes
  prompt, schema and diff on stdin. The agent can run stripped (no tools, no
  hooks): seconds, cheap. A looser command line lets it read files; that is
  the user's config, not git-zf's code. Cost: a diff cap, and a stripped
  agent knows the diff alone.
- **B. The agent collects the changes.** git-zf sends only the request; the
  agent runs `git diff` and reads the repo. Possibly a better "why". Cost:
  shell permission in print mode, much slower, the whole session setup
  loaded on each call, and no knowledge of the form's toggles.

A was picked because it is the one that follows the form's toggles, and it
leaves speed against context to the config line.

## Design

### Config

```toml
[commit-message]
ai-cmd = "claude -p --bare --output-format json --json-schema {schema}"
```

- A shell line split with shlex, as `[log]` commands are. `ai-cmd = ""` is
  added to `config/default.toml` (shown by `config init` / `config show`).
  Empty = the feature is off: no key, no hint line.
- No built-in command: sending a diff to a model is the user's decision.
- Validated lazily, on the key: a line shlex cannot split is the warning of
  a failed generation, never an error at config load (it must not break
  another `git zf` command).
- `{schema}` is replaced with `strings.ReplaceAll` in each shlex token, so
  `--json-schema {schema}` and `--json-schema={schema}` both work. No shell
  is involved. A command without it still gets the schema in the prompt.
- The command runs with its working directory at the working-tree root
  (`client.WorkingTreeRoot()`): the paths of the diff resolve for an agent
  allowed to read files, whatever subdirectory `commit` was run from.

### The key

- `ctrl+g` (my call; `ctrl+r` is the history), on both pages.
- **Gated in `tui.FormRunner`**, not only in the loop: `tui.RunForm` takes
  whether AI is enabled, and `Update` catches `ctrl+g` only then. It is
  enabled for the main commit form when `ai-cmd` is set, and for nothing
  else: the history picker and the "no history" note go through the same
  runner and must not quit on it (a quit there reads as "New blank commit";
  a quit on the main form with the feature off would fall through to
  `assembleMessage` and commit). `FormRunner.WantAI()` mirrors
  `WantHistory()`.
- The hint note gains `ctrl+g  write with AI` when enabled.
- `fillOutFormWith` handles it in its loop as it does the history, then
  reopens the form **on page one** (the message is what was just written)
  with the option toggles the user had set, not the launch defaults: carry
  `extractOpts()` forward, for the history branch too. `MergeOnly` and
  `Skip` stay what the caller passed.
- The answers typed before the key are read with `extractMsg()`, as the
  "no history" path already does; a test presses the key mid-field.

### Wiring

`FillOutForm` has no git client today and two production callers:
`cmd/commit/commit.go` (and its `fillForm` test seam) and
`cmd/mergeflow/huh_prompter.go` (`MergeOnly`). It gains one argument, a
narrow interface in the style of `historyStore`, nil = feature off:

```go
type aiSource interface {
    Diff(ctx context.Context, opts git.DiffOptions) (string, error)
    WorkingTreeRoot() string
    IO() *pkg.IO
}
```

`*git.Client` satisfies it; both callers pass their client. Names are the
builder's.

### What is sent

`git.Client` gets one helper that computes the diff live (never from the
`entries` snapshot, which is stale, and nil for a merge or when the status
failed). It follows the toggles as they stand when the key is pressed:

| `--all` | `--amend` | staged (index ≠ `HEAD`) | sent |
|---|---|---|---|
| on | any | any | `git diff <base>`: staged + unstaged tracked changes |
| off | off | yes | `git diff --cached <base>` |
| off | off | no | as `--all`: it is the only thing to describe |
| off | on | any | `git diff --cached <base>`: an amend without `--all` commits the index, never the unstaged edits |

- `<base>` is `HEAD`; with **`--amend`** (my call) it is `HEAD^`, so the
  message describes the whole amended commit, not the fix-up alone.
- When the base does not exist (**unborn HEAD**, amending the root commit,
  `--amend` toggled on an unborn HEAD) it is the empty tree
  (`git hash-object -t tree /dev/null`, right for SHA-256 too).
- "Staged" always compares the index with `HEAD`, never with `<base>`: the
  index always differs from `HEAD^`.
- **Merge in progress** (`MergeOnly`): the staged diff.
- **Untracked files** only when `--include-untracked` is on, listed with the
  existing `untrackedPaths` (ignore rules respected) and rendered by git
  (`git diff --no-index -- /dev/null <path>`), which reports a binary file
  in one line instead of its bytes. That command exits 1 when the files
  differ: 1 is its normal answer, only more is an error. With `--all` off
  and at least one such file, the tracked part is `git diff --cached
  <base>` even when nothing is staged: the commit stages the untracked
  files and records them alone, the unstaged edits stay behind (row 3 of
  the table holds only when there is no untracked file to send).
- **Cap** (my call: 200 KB, a constant): reading stops at the cap, nothing
  is read whole first; the cut backs off to a line boundary and a last line
  says the diff was cut.
- **Empty diff** (clean tree, `--allow-empty`, untracked files alone with
  the toggle off): the command is not run; the warning says there is
  nothing to describe.

stdin holds, in order: the instruction, the schema, the current answers of
the form, and the diff. The built-in instruction quotes each commit type's
`desc` and each item's `desc` (they are already the writing rules), and
tells the model to keep what the current answers hold, an issue reference
in the footer above all, when it adds to a field.

### Schema

An object with:

- `type`: enum of the `commit-types` names (`["feat"]` when the list is
  empty, as the form falls back to);
- one property per `commit-message.items` entry whose `form` is known:
  a string for `input` and `multiline`, an enum of the option names for
  `select`. An item with an unknown `form` is skipped, as the form does.

`required`: `type` and the items marked `required`. Whether a backend wants
`additionalProperties: false` or every property in `required` is confirmed
by the real calls below; the overlay tolerates both.

### What is read

stdout (captured up to a cap, 1 MB, as stderr is) must hold a JSON object,
optionally inside one Markdown code fence. The text is tried as JSON first
and a fence is looked for only when that fails, its markers alone on their
lines: a valid object whose strings hold triple backticks (a body with a
code block) is never cut at them. git-zf then:

1. fails if the object says so: `is_error` true, or a non-empty `error`;
2. takes its `structured_output` member when that is an object;
3. else its `result` member when that is a string holding a JSON object
   (fence allowed);
4. else the object itself.

Whatever the path, **a payload that supplies no usable value is a
failure**, not a silent reopen: an error envelope that slipped through,
`{}`, or keys that match nothing. Usable is the overlay's test below; a
value equal to what the form already holds counts (a second `ctrl+g` that
returns the same message is a success).

The builder confirms the envelopes of `claude -p --json-schema` and of
`agy` with one real call each before fixing this list.

### Overlay

The payload overlays the current answers, field by field. A value replaces
the current one when it is a string that passes, in this order:

1. cleaned: `text.Line` for `type`, `select` and `input` fields (a model's
   newline in a subject becomes a space), `text.Clean` for `multiline`
   ones; then `strings.TrimSpace` (so `"feat\n"` is `feat`);
2. non-empty;
3. for `type`: `isValidCommitType`; for a `select` item: one of its options.
   The check is in the overlay, before `loadForm`: an unknown type written
   into the prefill would reset a type already picked.

The result goes through the existing `applyPayload`.

### Running the command

- `exec.CommandContext` with a timeout (my call: 120 s, a constant) and
  `WaitDelay`, so a wrapper whose grandchild keeps the pipes open cannot
  hang the wait.
- **ctrl+c during the wait cancels the generation alone**: the form comes
  back with its answers. The wait starts with the diff, not with the
  command: git runs under the spinner too (one process per untracked
  file), so the interrupt context is taken before it. Today SIGINT between two screens reaches
  `tui/session_unix.go`, which restores the terminal and re-raises, so the
  process would die and the typing with it. One helper in `tui` (say
  `tui.InterruptContext(ctx)`) is the single consumer of that SIGINT: while
  its context lives, `onSignal(SIGINT)` calls the registered cancel under
  `s.mu` instead of closing and re-raising; when the watcher was never
  started it falls back to `signal.NotifyContext`. Never a second
  `signal.Notify` beside a flag on the session: each channel gets the
  signal on its own and the watcher could still kill the process after the
  flag is cleared. SIGTERM, SIGQUIT and SIGHUP keep restoring the terminal
  and exiting during the wait. Not adopted from the review: a process
  group of its own for the child. In the foreground group it already gets
  the terminal's SIGINT, and `WaitDelay` covers the timeout.
- The spinner: `stop()` is called before the warning is written and before
  the form reopens, explicitly at each exit of the generation step, never
  with a `defer` in the loop of `fillOutFormWith`.

### Failure

Bad `ai-cmd`, empty diff, non-zero exit, timeout, cancel, error envelope, no
JSON object, no usable field: one warning line on `IO().Err` (read at the
write, after `stop()`), holding the reason and, for a failed command, the
first line of its stderr through `text.Line`. Then the form reopens with
the answers and toggles it had.

### Tests

Every case in a `t.Run`. The command under test is a `sh -c` line that
echoes canned JSON; no test calls a real agent.

`commit/ai_test.go`:

- schema: custom `commit-types` and items; a `select` item's enum; empty
  `commit-types`; an item of unknown form skipped;
- parsing: the three shapes; a fenced object; a body holding a code fence,
  raw and fenced; an error envelope with a plain-text `result`; `{}`;
  garbage;
- overlay: a prefilled footer kept on an empty and on a whitespace-only
  value; an unknown type and an unknown select option keep the prior value;
  control characters stripped; a newline in an input field;
- `{schema}` substitution in both spellings; an unsplittable `ai-cmd`;
- the process: non-zero exit with coloured stderr; a timeout and a cancel
  with a short injected duration; a cancel during the diff;
- `fillOutFormWith` with a stub runner that wants AI once: the form is
  shown again prefilled, toggles kept; the same with a failing command;
  `MergeOnly` survives; the history picker (a non-empty history) and the
  "no history" note are run with the key off.

Also there: a second generation returning the values the form already holds
succeeds, with no warning.

`git/` (real on-disk repo): each row of the table; unborn HEAD; `--amend`
with a staged fix-up (the diff is against `HEAD^`), with nothing staged and
unstaged edits (HEAD's changes in, the edits out), on the root commit and
on an unborn HEAD; untracked with a binary file, an ignored one and a name
starting with `-`; an empty diff; a diff over the cap cut on a line
boundary with its notice.

`tui/`: `ctrl+g` ignored when AI is off (the command returned is not a
quit, which `WantAI()` alone would not show), `WantAI()` when on; the text typed
in a field before the key is in the answers; `session.onSignal(SIGINT)`
under an interrupt context cancels it and does not call `s.raise` (the
seam the session tests already inject), SIGTERM still does.

## Left to the builder

- The names and the exact shape of the `git/` diff helper and of the
  interface `FillOutForm` takes.
- The name and signature of the `tui` interrupt helper.
- The exact wording of the instruction.
- The CLAUDE.md section and the README / website lines documenting
  `ai-cmd`, with a `claude` and an `agy` example checked by the real calls.

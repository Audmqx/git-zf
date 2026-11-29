# Carry `require-signed` on the Review Request — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When the developer's clone has `[review] require-signed = true`, `git zf review approve` on the reviewer's clone signs the approval (or fails at once) even though the reviewer's own config does not ask for it.

**Architecture:** The request op gains one optional field, `require_signed`, copied from the requesting clone's config. The fold keeps it on the round's `State`. `recordReviewDecision` signs an approval when the reviewer's config **or** the round asks for it. No new op type, no change to `issue close`.

**Tech Stack:** Go (run through `mise exec -- go …`), the chain plumbing of `review/`, real on-disk repos in tests, `gittest.SSHSigner` for signing.

**Spec:** `asymmetric-review.md`, "Gap 3" and "Step 3" of the roadmap. Steps 1 and 2 are commits `664c6bf` and `b5b1a1c`.

## Global Constraints

- Field, verbatim: `RequireSigned bool` with tag `json:"require_signed,omitempty"` on `review.Op`; `RequireSigned bool` on `review.State`.
- `OpVersion` stays `1`. A request written with the setting off must produce the same `op.json` bytes as today (no `require_signed` key): an older binary reads these chains.
- Only an approval is ever signed because of this field. A reject, a cancel and a close are not.
- `issue close` is not touched: the closing clone's own `[review] require-signed` still decides alone whether a verified approval is needed.
- Tests: every assertion in a named `t.Run`; shared setup and the call under test run once above them. Seed with `reviewtest.Seed` / `branchtest.Seed`, never by writing refs by hand. Tests that sign call `gittest.SSHSigner` (skips without `ssh-keygen`).
- Lint (`.golangci.yml`: `wrapcheck`, `nlreturn`): wrap errors of other packages, return same-package errors as they are.
- Project rules: run GitNexus `impact` (upstream) on `apply`, `runReviewRequest` and `recordReviewDecision` before editing each and report the risk; run `detect_changes` before handing over. The user commits: no task commits.

## Review Focus

1. **Two clones request the same round concurrently, only one has the setting** → the round requires a signature whichever request sorts first (the stricter one wins). The spec is silent; without this the ignored duplicate brings back the bug this step fixes. (Task 1.)
2. **A round that requires a signature is rejected by a reviewer with no usable key** → the reject succeeds, unsigned. (Task 2.)
3. **Round 2 is requested from a clone without the setting after a round 1 that had it** → round 2 does not require a signature: the flag is per round, set by that round's request. (Task 1.)
4. **The reviewer has no signing key and no local setting** → `review approve` fails, the error names the review request as the reason, and no approve op is written. (Task 2.)
5. **A legacy blob review is replaced by a request from a clone with the setting** → the new chain's request op carries the flag (`ReplaceLegacyWith` path). (Task 2.)

---

### Task 1: The fold carries `RequireSigned` per round

**Files:**
- Modify: `review/record.go` (`Op` :39-55, `State` :93-109, `apply` case `OpRequest` :171-180)
- Test: `review/record_test.go` (`TestFold` :57, `TestDecodeOp` :422)

**Interfaces:**
- Produces: `review.Op.RequireSigned bool` (`json:"require_signed,omitempty"`, comment `// request: the approval must be signed; absent in older ops`), `review.State.RequireSigned bool` (`// the round's request asks for a signed approval`).

- [ ] **Step 1: Write the failing tests**

In `TestFold`, add these cases (helpers `request`, `reject`, `op` exist at the top of the file; set the flag with `r.RequireSigned = true` on the returned `Op`):

| `t.Run` name | Ops | Assert |
|---|---|---|
| `a request with require_signed makes the round require a signature` | one request, flag on | `st.RequireSigned` |
| `a request without require_signed does not` | one request | `!st.RequireSigned` |
| `the next round's request decides again` | request (on) → reject → request (off) | `st.Round == 2 && !st.RequireSigned` |
| `of two concurrent requests the stricter wins, flag on the first` | built as the case `two concurrent requests count as one round` (:156), flag on the request that sorts first | `st.Round == 1 && st.RequireSigned` |
| `of two concurrent requests the stricter wins, flag on the second` | same, flag on the other one | `st.Round == 1 && st.RequireSigned` |

In `TestDecodeOp` (add `"encoding/json"` to the file's imports, so Step 2 fails on `RequireSigned` alone):

```go
t.Run("require_signed decodes on a request", func(t *testing.T) {
	t.Parallel()

	got, ok := DecodeOp("c1", nil, []byte(`{"v":1,"type":"request","at":"2026-10-01T10:00:00Z","require_signed":true}`))
	if !ok || !got.RequireSigned {
		t.Errorf("op = %+v, ok = %v", got, ok)
	}
})

t.Run("a request without the flag writes no require_signed key", func(t *testing.T) {
	t.Parallel()

	b, err := json.Marshal(Op{V: OpVersion, Type: OpRequest, At: t0, FeatureSHA: "f1"})
	if err != nil || strings.Contains(string(b), "require_signed") {
		t.Errorf("payload = %s, err = %v", b, err)
	}
})
```

- [ ] **Step 2: Run them to see them fail**

Run: `mise exec -- go test ./review/... -run "TestFold|TestDecodeOp" -v`
Expected: compile error, `RequireSigned` undefined.

- [ ] **Step 3: Add the two fields and fold them in `apply`**

In `case OpRequest:` — the duplicate branch becomes "OR the flag in, then `return false`" (`st.RequireSigned = st.RequireSigned || op.RequireSigned`), and a new round sets `st.RequireSigned = op.RequireSigned`. Extend the duplicate's comment: the stricter of two concurrent requests wins, whichever sorts first. Nothing else in `apply` reads or resets the field. The duplicate branch now holds two statements: `nlreturn` (`block-size: 2`, `.golangci.yml:197-198`) wants a blank line before its `return false`.

- [ ] **Step 4: Run the package**

Run: `mise exec -- go test ./review/... ./internal/chain/... -v`
Expected: PASS, the existing cases included.

---

### Task 2: `review request` writes the flag, `review approve` honors it

**Files:**
- Modify: `cmd/review/request.go:120` (the `reviewpkg.Op` literal in `runReviewRequest`)
- Modify: `cmd/review/deps.go:276-281` (`recordReviewDecision`)
- Modify: `cmd/review/approve.go:25-27` (the `Long` paragraph), then `make docs-gen`
- Modify: `website/docs/under-the-hood/review-refs.md` (ops table row `request`; "Signed approvals", the "per clone" list), `website/docs/workflows/review.md:131-137`, `website/docs/reference/configuration.md:143-146`, `CLAUDE.md` ("Testing the review chains")
- Test: `cmd/review/chain_e2e_test.go`

**Interfaces:**
- Consumes: `review.Op.RequireSigned`, `review.State.RequireSigned` (Task 1).

- [ ] **Step 1: Write the failing tests** (in `cmd/review/chain_e2e_test.go`; `newReviewE2ERig`, `bringRigToInReview`, `tipOp`, `writeLegacyBlob` exist. One rig plays both clones: `rig.cfg` is read at each `rig.deps()`, so flip the setting between the request and the approve.)

`TestReviewRequest_RecordsRequireSigned` — two parallel sub-cases, a rig each:
- `the setting on: the request op carries require_signed` — `rig.cfg.Review.RequireSigned = true`, `bringRigToInReview`, then `tipOp(t, rig.dir, "77")` has `Type == OpRequest && RequireSigned`.
- `the setting off: it does not` — same without the setting, `!RequireSigned`.

`TestReviewApprove_RequestRequiresSigned` — mirrors `TestReviewApprove_RequireSigned` (:167) with the setting on the developer's side only:

```go
rig.cfg.Review.RequireSigned = true  // the developer's clone
bringRigToInReview(t, rig)
rig.cfg.Review.RequireSigned = false // the reviewer's clone
// gpg.format=ssh, user.signingkey=/nonexistent/key.pub, as at :176-180
failErr := runReviewApprove(ctx, rig.deps(), "77")
```

- `approve fails when the op cannot be signed` — `failErr != nil`.
- `the error names the review request` — nil-guarded, since a `t.Fatal` in the subtest above does not stop this one and `failErr` is nil before Step 3:

```go
t.Run("the error names the review request", func(t *testing.T) {
	if failErr == nil || !strings.Contains(failErr.Error(), "the review request asks for") {
		t.Errorf("err = %v, want one holding %q", failErr, "the review request asks for")
	}
})
```

- `no approve op is written on failure` — `Load`: `Status == StatusInReview`, `len(Approvals) == 0`.
- then `gittest.SSHSigner(t, rig.dir)`, `okErr := runReviewApprove(...)`:
- `approve succeeds with a signing key` — `okErr == nil`.
- `the approve op is signed although the reviewer's setting is off` — `SignatureState(ctx, rig.client, st.Approvals[0].Commit) == SigVerified`.

`TestReviewReject_RequestRequiresSignedDoesNotSign` — as `TestReviewReject_RequireSignedDoesNotSign` (:360), with the setting on before `bringRigToInReview` and off after it; same two assertions (reject succeeds; the tip op is an unsigned `OpReject`, `SigNone`).

`TestReviewRequest_LegacyBlobCarriesRequireSigned` — `writeLegacyBlob(t, rig.dir, "77")`, setting on, `runReviewRequest(ctx, rig.deps(), "77", "77@feat@my-feature")`: `the request succeeds`; `the new chain's request op carries require_signed` (`tipOp`).

- [ ] **Step 2: Run them to see them fail**

Run: `mise exec -- go test ./cmd/review/... -run "RequireSigned|RequiresSigned" -v`
Expected: FAIL — the op has no flag, the approve with a broken key succeeds unsigned.

- [ ] **Step 3: Implement**

- `runReviewRequest`: add `RequireSigned: deps.cfg.Review.RequireSigned` to the op literal (the one op serves `Append` and `ReplaceLegacyWith`).
- `recordReviewDecision`: `sign := approving && (deps.cfg.Review.RequireSigned || st.RequireSigned)`. When `Append` fails and `approving && st.RequireSigned`, return `fmt.Errorf("write the signed approval the review request asks for: %w", err)`; otherwise the existing `write review ref: %w`. Update the comment above `sign`: the reviewer's setting or the round's request. The `if err := reviewpkg.Append(...)` block then holds an inner `if` and a `return`: `nlreturn` wants a blank line before that last `return`.

- [ ] **Step 4: Run the review suites**

Run: `mise exec -- go test ./review/... ./cmd/review/... ./cmd/issueflow/... -v` then `mise exec -- go test ./cmd/issue/... -run "^TestClose_(SignedGate|ReviewPreflight|RuleA)" -v`
Expected: PASS.

- [ ] **Step 5: Documentation**

- `approve.go` `Long`: the approval is signed with `require-signed = true` on this clone **or on the clone that requested the review**. Run `make docs-gen`; `make docs-check` passes.
- `review-refs.md`: `request` row fields become `feature_sha`, `branch`, `require_signed`; after the `branch` paragraph add that `require_signed` is optional, written when the requesting clone has `require-signed = true`, and that an older git-zf ignores it. In "Signed approvals" (:95-103), rewrite the intro line "The file is per clone, so each side sets it:" **and its two bullets together**: the intro says the file is per clone but the developer's setting travels with the request; the reviewer bullet says `review approve` signs and fails if it cannot, when this clone or the requesting clone has the setting (a reviewer on an older git-zf still approves unsigned and the close then refuses); the developer bullet keeps its text and adds that the close reads only its own clone's setting. Under "Reading a review" (:60), extend the bullet to `two requests made at once count as one round (if either asks for a signed approval, the round does);`.
- `workflows/review.md`, `configuration.md`: one sentence each — setting it on the developer's clone is enough for the reviewer's approval to be signed.
- `CLAUDE.md`, "Testing the review chains": one paragraph naming `Op.RequireSigned`, the stricter-wins rule for concurrent requests, and the test filter `-run "RequireSigned|RequiresSigned"`.

- [ ] **Step 6: Whole tree**

Run: `mise exec -- go test ./...` and `golangci-lint run ./review/... ./cmd/review/...`, then GitNexus `detect_changes({scope: "all"})`.
Expected: PASS, no lint finding, changes limited to `apply`, `runReviewRequest`, `recordReviewDecision` and their tests/docs.

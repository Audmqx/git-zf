---
title: "git zf review approve"
sidebar_label: "review approve"
---

## git zf review approve

Approve a review — signals the branch is ready to close

### Synopsis

Pick a review you started and approve it. What you approve is the tip of
your local copy of the reviewed branch, your own commits included. Its status
becomes "approved" and the developer can run git zf issue close, which merges
that commit and no other.

The command fetches first and refuses when you have no local copy holding the
submitted commit (run git zf review start), when the remote branch does not
hold the submitted commit (not pushed, or rewritten by a forced push: reject
the review and the developer requests a new one), or when the remote branch
holds commits yours lacks: the approval would not cover them. A remote branch
that was rewritten is never to be merged: the refusal gives the command that
follows it.

With require-signed = true under [review] in the config, on this clone or on
the one that requested the review, the approval is a signed commit, and git
zf issue close refuses to merge without an approval that git verify-commit
accepts and that covers the commit being merged.

The review record is pushed (--push / --no-push skip the proposal), and when
the issue came from a tracker a status update is proposed.

```
git zf review approve [flags]
```

### Options

```
  -h, --help      help for approve
      --no-push   skip the post-action push proposal
      --push      push the resulting branch to the remote after the action (skips the prompt)
```

### Options inherited from parent commands

```
  -d, --debug   debug mode, print debug info to stdout
```

### SEE ALSO

* [git zf review](git_zf_review.md)	 - Manage the code review lifecycle for an issue branch


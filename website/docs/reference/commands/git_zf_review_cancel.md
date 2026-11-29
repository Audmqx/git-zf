---
title: "git zf review cancel"
sidebar_label: "review cancel"
---

## git zf review cancel

Withdraw a review, whatever its status

### Synopsis

Pick an open review and close it without a decision. It is the way out
when the review will not be decided in git-zf: the reviewer answered
somewhere else, or the branch was rewritten after it was submitted.

git zf issue close no longer waits for the review, and git zf review request
starts the next round. A round that was still in review is recorded as
"changes_requested" with the comment "Canceled": that is what lets a later
request start a new round.

The review record is pushed.

```
git zf review cancel [flags]
```

### Options

```
  -h, --help   help for cancel
```

### Options inherited from parent commands

```
  -d, --debug   debug mode, print debug info to stdout
```

### SEE ALSO

* [git zf review](git_zf_review.md)	 - Manage the code review lifecycle for an issue branch


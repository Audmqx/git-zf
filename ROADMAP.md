# Roadmap

## Question

## Bug

### Rewritten branch not seen after a clone

`issueflow.RewrittenRemote` reads the reflog of the remote-tracking ref, and `git clone` writes none for it. A position of the remote branch the clone got by cloning, not by a later fetch or push, is unknown to it. During a review, when the reviewer cloned after the developer pushed a commit on top of the submitted one and the developer then rewrites that commit with a forced push:

- commit dropped: `git zf review approve` takes it for a commit of the reviewer and approves it;
- commit amended: `review start` and `review approve` advise `git merge`, which brings the old commit back.

`git zf issue close` has the same blind spot (`checkRemoteBranch`). Way to fix: read another source than the tracking ref's reflog, the local branch's own reflog is a candidate (`git checkout` of a new branch records the commit it starts from).

### Wrong `git rebase --onto` base after two forced pushes

When the remote branch was rewritten twice and the local branch is built on the first position, `issueflow.RewrittenRemote` returns the newest reflog entry that is under the local branch and gone from the remote, not the one closest to the local tip. The printed `git rebase --onto <remote> <old> <branch>` can then replay a commit the rewrite dropped. Shared by `review start`, `review approve` and `issue close`. Way to fix: among the matching entries, keep the one that contains the others.

## Enhancement

### TAB in the lists
In all list [TAB] go to next circularly. [Shift Tab] should go to previous.

### New Feature
I would like to commit referencing a tracker issue without creating a new branch, directly from the master.

### AI assistance
AI assistant. See https://github.com/rshdhere/vibecheck

### How close the issue localy ?
Starting an issue in a dedicaced branch, prush the branch and create a PR in the tracker. The PR is accepted from the tracker. How close the issue localy ?

### Architecture cleanup

Architecture cleanup (from the 2026-11-18 review): untangle the `cmd/*` sibling imports (shared actions move to flow packages, handlers take typed arguments instead of a `*cobra.Command`, then upgrade Cobra and drop `cmdutil.StringFlag`); unify the chain glue of `branch`, `issue` and `review`.

## To be discuss


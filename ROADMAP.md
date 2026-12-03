# Roadmap

## Question

## Bug


### Wrong `git rebase --onto` base after two forced pushes

When the remote branch was rewritten twice and the local branch is built on the first position, `issueflow.RewrittenRemote` returns the newest reflog entry that is under the local branch and gone from the remote, not the one closest to the local tip. The printed `git rebase --onto <remote> <old> <branch>` can then replay a commit the rewrite dropped. Shared by `review start`, `review approve` and `issue close`. Way to fix: among the matching entries, keep the one that contains the others.

## Enhancement

### TAB in the lists
In all list [TAB] go to next circularly. [Shift Tab] should go to previous.

### Log

In the main log page add the key binding on `h` to go to the `HEAD` line.

### New Feature
I would like to commit referencing a tracker issue without creating a new branch, directly from the master.

### AI assistance
AI assistant. See https://github.com/rshdhere/vibecheck

### How close the issue localy ?
Starting an issue in a dedicaced branch, prush the branch and create a PR in the tracker. The PR is accepted from the tracker. How close the issue localy ?

### Architecture cleanup

Architecture cleanup (from the 2026-11-18 review): untangle the `cmd/*` sibling imports (shared actions move to flow packages, handlers take typed arguments instead of a `*cobra.Command`, then upgrade Cobra and drop `cmdutil.StringFlag`); unify the chain glue of `branch`, `issue` and `review`.

## To be discuss


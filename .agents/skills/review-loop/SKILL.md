---
name: review-loop
description: Required before every git push. Independent review of the committed branch by at least one reviewer agent; reproduce findings, fix and repeat until a round is CLEAN, then push and open the PR. Also use for branch reviews and merge-readiness questions.
---

# Review loop

Every push follows a CLEAN round from at least one independent reviewer. The author
never reviews their own change, and a reviewer never fixes. A request to open a PR
authorizes the push and the PR, not a merge, auto-merge or force push.

## 1. Frame (once per branch)

- Commit the intended change first: reviewers see commits, not your working tree.
  Never sweep unrelated files into that commit.
- Target: the existing PR's base, else the user's choice, else the default branch named
  in LLM.md. Fetch it, then write the diff to a scratch file outside the repository:
  `git diff $(git merge-base origin/<target> HEAD) HEAD > <scratch>/review.diff`
- Ask the user how many reviewers to use, with the host's question tool (Claude Code:
  AskUserQuestion; Codex: request_user_input). Offer **One reviewer** (recommend it for
  a narrow change), **Two reviewers, split by scope** (recommend it for a substantial or
  risky change), and let them describe something else. Never fewer than one. Ask once
  per branch, and again only if the scope changes. If the tool is unavailable, ask in a
  plain message and wait. Only an unattended run, with nobody to ask, picks one for a
  narrow change and two otherwise, and says so in the PR.

## 2. Run the checks

Run the commands in LLM.md → Checks for the areas the diff touches. Record each command,
its exit code and its skipped-test count: exit 0 with the relevant tests skipped is not a
pass. A missing tool or service is reported as unavailable, never as passing. Keep the
real exit code when piping (`set -o pipefail` in Bash, `$LASTEXITCODE` in PowerShell).

## 3. Review round

- Create the review worktree at the reviewed commit, outside the repository:
  `git worktree add --detach <scratch>/review-wt HEAD`. Reviewers work only there.
- Spawn the `reviewer` agent ([Claude Code](../../../.claude/agents/reviewer.md),
  [Codex](../../../.codex/agents/reviewer.toml)). Give every reviewer
  [the reviewer contract](../../review/reviewer.md), the worktree's absolute path (start it
  there when the host allows), the base and head SHAs, the diff path, its scope and the ledger.
- Stop any reviewer that is not in the review worktree at the reviewed commit.
- A reviewer that cannot write a throwaway copy hands back the experiments it needs: run
  them in one and return the output for it to judge.
- With two or more reviewers, split by scope (for example code, and tests plus docs).
- If the branch changes these review instructions (this skill, the contract or the
  adapters), review those files in a separate pass by a general agent given the base
  branch's contract, or a plain brief when the base has none; the `reviewer` adapter would
  follow the changed contract.
- After the round, `git worktree remove <scratch>/review-wt` (or move it to the next HEAD
  with `git -C <scratch>/review-wt checkout --detach <sha>`).

## 4. Fix and repeat

- Reproduce or refute each finding before editing. The fixer is not the reviewer.
- Changed behavior gets a regression test that fails without the fix; prove it in a
  throwaway copy. Prose-only changes need no invented tests.
- Carry a ledger into every round: confirmed findings, with a confirmed, partial or
  ineffective verdict on each fix; rejected findings, with the evidence; deferred work,
  with where it is tracked.
- Commit the fixes, rewrite `review.diff` and move the review worktree to the new HEAD;
  a round that reviews the old commit proves nothing.
- Re-run the checks and a fresh round until one is CLEAN. Don't ask between routine
  rounds; do ask when the scope changes or the same kind of finding keeps coming back.
  Don't push mid-loop.

Accept **CLEAN** only with coverage (changed files opened, out of how many), at least one
cleared `file:line`, the commands with skip counts, mutation results where behavior
changed, and a verdict on every ledger item. A CLEAN without them is re-run.

## 5. Publish

- `git merge-tree --write-tree origin/<target> HEAD` must exit 0.
- `git push -u origin HEAD`. Never `--force`, `--force-with-lease` or a `+` refspec.
- `gh pr create --base <target>` with the template filled in. Its Review section gives the
  reviewer count, the rounds, the final verdict and any open ledger items.
- If the diff touches the UI, attach 1 to 5 previews with `--attach`
  ([CONTRIBUTING.md](../../../CONTRIBUTING.md)). Never commit them.
- Leave the PR unmerged. If the user had you push before a CLEAN round, the PR says which
  rounds were unfinished.

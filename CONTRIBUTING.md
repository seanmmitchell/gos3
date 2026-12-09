# Contributing to gos3

This file covers how to make a change: branches, tests, review, pull requests and the
screenshot rule. [LLM.md](LLM.md) owns what the code is, the guardrails in its
**What NOT to Do** section, and the exact check commands. [README.md](README.md) is the
user-facing tour, [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) owns the design, and
[docs/releasing.md](docs/releasing.md) owns branches and releases in detail.

Report bugs and feature requests in the [issue tracker](https://github.com/seanmmitchell/gos3/issues).
Report vulnerabilities privately as described in
[docs/security.md](docs/security.md#reporting-vulnerabilities), never in a public issue.

## Do and don't

| Do | Don't |
|---|---|
| Branch from `dev`, one change per branch | Bundle unrelated changes into one PR |
| Run the checks in [LLM.md](LLM.md#checks) and count skipped tests | Call a run with the relevant tests skipped a pass |
| Get a CLEAN independent review before every push | Push mid-review, or force-push |
| Attach screenshots and recordings to the PR | Commit images or videos to the repository |
| Update the doc that owns a fact in the same PR | Leave "fix the docs" for a follow-up |
| Leave merging to the maintainer | Merge or enable auto-merge without explicit approval |

## Branches and commits

- Branch from `dev` and open the PR into `dev`. `main` only receives release merges from `dev`
  ([docs/releasing.md](docs/releasing.md)).
- Name branches `<type>/<slug>`: `feat/`, `fix/`, `docs/`, `ci/`, `chore/`, `deps/`.
- One change per branch. If a change has independent parts, split it and say in each PR what
  it depends on.
- Commits written with an agent carry a `Co-Authored-By:` trailer for that agent.

## Tests

- Exit code 0 is not a pass on its own. Count skipped tests: the restic tests skip without a
  `restic` binary, and suites that need Docker or Python cannot run without them.
- A missing tool or service is reported as an unavailable check, not as passing.
- A bug fix comes with a regression test that fails without the fix.
- UI changes need the web typecheck and Vitest, and the Playwright suites when behavior in the
  browser changes.

## Review before you push

Every push follows a review round that comes back **CLEAN** from at least one independent
reviewer: a person or agent that did not write the change.

- Agents run the [review-loop skill](.agents/skills/review-loop/SKILL.md). It asks whether to
  use one reviewer, two split by scope, or something else; runs the checks; gives the
  committed diff to reviewer agents in a separate review worktree; fixes what they demonstrate; and
  repeats until a round is CLEAN.
- People can run the same skill through their agent, or get an equivalent review from another
  person before pushing.
- One reviewer is the minimum. Two suit a substantial or risky change.
- A finding is fixed only after it is reproduced, and not by the reviewer who raised it.
- CLEAN counts only with the reviewer's coverage, at least one cleared `file:line`, the
  commands run with skip counts, and mutation results where behavior changed.
- Record the result in the PR's **Review** section.

Nothing blocks a push mechanically: this rule holds because contributors keep it.

## Pull requests

- Fill in the [template](.github/pull_request_template.md). A PR with no description is not
  ready for review.
- Required checks are listed in [.github/rulesets](.github/rulesets/). Review threads must be
  resolved before merge.
- Nobody merges their own PR, or enables auto-merge, without the maintainer's explicit approval
  for that merge.

## Screenshots and recordings

Any PR that changes the UI, or anything that affects how UI elements look or behave, must show
it. Pictures and recordings are **attached to the PR for review and never committed** to the
repository or stored in it, in this or any later PR. The only committed pictures are the few
the README and individual docs pages need (see below).

- **Tooling:** gh 2.99 or later (`gh --version`), or another way to attach media to issues and
  PRs. `gh pr create`, `gh pr edit`, `gh pr comment`, `gh issue create`, `gh issue edit` and
  `gh issue comment` take `--attach './file.png#alt text'`; `gh pr review` does not.
- **Where they go:** on the PR or issue they document. Never host pictures in a catch-all
  issue, a gist or an asset branch to link them from elsewhere. An issue that records the
  current experience is opened for that purpose and holds its own pictures.
- **How many:** 1 to 5 of the most critical previews, in the PR description, which is what CI
  counts. More than 5 fails the check.
- **What:** before and after when existing UI changes; desktop width and a narrow (390 px)
  viewport; light and dark when colors change; a short recording for motion or a flow. Crop to
  the change.
- **Redact** access keys, secrets, hostnames and personal data. A screenshot of a secret is a
  published secret.
- **Where to keep them:** outside the repository, or in the git-ignored `.evidence/` folder.

Fill in the PR template in a file (here `pr.md`); `--fill` would skip it.

```sh
gh pr create --title '<type>: <summary>' --body-file pr.md --attach './.evidence/before.png#Before' --attach './.evidence/after.png#After'
gh pr edit 123 --attach './.evidence/narrow.png#At 390 px wide'
```

The **PR evidence** check ([agent-checks.yml](.github/workflows/agent-checks.yml)) fails a PR
that adds or changes raster image or video files (SVG counts as source) outside the allowlist in
[.github/pr-evidence.json](.github/pr-evidence.json), or touches the UI paths listed there
without 1 to 5 attached previews. Only the documentation pictures below are on the allowlist,
by exact path; review evidence never is. If those paths changed but nothing renders differently,
tick **No rendered UI change** in the PR template and say why.

**Pictures in the README and docs.** A few pictures are allowed where the README or an
individual docs page needs them, committed under `docs/screenshots/` and listed one by one in
`allowMedia`. Adding one means adding its exact path there in the same PR (the check accepts
exact paths a PR adds for its own files), and the review decides whether the page needs it.
`pnpm screenshots` in `web/` refreshes the set (`SHOTS_ONLY=dashboard,users` limits it); update
them in the same PR as the UI change they show.
A picture that only shows your PR's change is evidence: attach it instead.

## Keeping docs current

Update the doc that owns a fact in the same PR as the change:

| What changed | Update |
|---|---|
| Design, packages, contracts | [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) |
| Admin API or discovery protocol | [docs/admin-api.md](docs/admin-api.md), [docs/discovery.md](docs/discovery.md) |
| Configuration, operations, deployment | [docs/configuration.md](docs/configuration.md), [docs/operations.md](docs/operations.md), [docs/deployment.md](docs/deployment.md) |
| S3 behavior a client sees | [docs/s3-compatibility.md](docs/s3-compatibility.md) |
| Web UI screens or conventions | [docs/web-ui.md](docs/web-ui.md), [web/README.md](web/README.md) |
| A rule that must never be broken, a check command | [LLM.md](LLM.md) |
| How changes are made, reviewed or merged | this file |
| Branches, versions and releases | [docs/releasing.md](docs/releasing.md) |
| A CI job name | [.github/rulesets/](.github/rulesets/) `dev.json` and `main.json` |

`AGENTS.md` and `CLAUDE.md` only point at `LLM.md` and this file; don't add instructions to
them. Shared agent workflows live in [.agents/skills](.agents/skills), with thin adapters in
`.claude/` and `.codex/`. `node .agents/scripts/check-agent-docs.mjs` checks the routing and
links.

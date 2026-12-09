# PR test suite (manual)

Nothing in this suite runs automatically. A person dispatches one workflow,
`pr-test-suite.yml`, and it tests a pull request merged into its base branch.

## Dispatch

From the UI: Actions tab, "PR test suite", "Run workflow", pick the branch the
suite lives on, fill in the inputs.

From the CLI:

```sh
gh workflow run pr-test-suite.yml -R <owner>/<repo> --ref <suite-ref> \
  -f pr=https://github.com/wso2-open-operations/cs-tools/pull/123 \
  -f components=all
```

| Input | Default | Meaning |
|---|---|---|
| `pr` | required | A full PR URL, or a bare number (`123`, `#123`). A trailing slash, `/files` and `?query` are accepted. A URL for another repository (for example a fork) overrides `repository`. |
| `components` | `all` | `all`, or a comma list of `entity-service`, `go-services`, `webapps`, `openapi`. There is no path filtering: what you select is what runs, so runs are comparable. |
| `repository` | `wso2-open-operations/cs-tools` | Repository the bare PR number belongs to. |

## What is tested

The `resolve` job turns the PR into ONE exact 40-hex commit sha (the "tested
commit") and passes only that sha to every component as `ref`. The PR moving
during the run changes nothing.

- Open and mergeable: GitHub's test merge commit, the PR merged into its base.
  The resolver checks the commit's second parent is the PR head, and reports
  the base sha, head sha and tested sha in the summary.
- Not mergeable (conflicts): no merge commit exists, so the head commit is
  tested alone, WITHOUT the base. A warning at the top of the summary says so.
  A stale merge commit (parent is not the head) is treated the same way.
- Already merged: the commit it was merged as.
- Closed without merging: the head commit alone.

`repository` must be the upstream repository or a fork of it (checked through
the API `parent` and `source` fields); anything else fails immediately.

## Trust model

- Suite code vs code under test. The `uses: ./.github/workflows/...` lines and
  every gate script the suite runs come from the suite's own checkout, which is
  whatever the dispatching ref contains. The PR is never the source of suite
  code. Each reusable workflow checks out two trees: `suite/` (this
  repository at the dispatching sha, trusted) and `pr/` (the tested repository
  at the exact sha, treated as data, asserted with `git rev-parse HEAD`).
  Scripts run from `suite/`; nothing from `pr/` is executed by the gate steps.
- A PR that edits these workflows does not change how it is tested.
- Checkouts use `persist-credentials: false`, permissions are `contents: read`
  (`pull-requests: read` on `resolve` only), there are no secrets, and there is
  no caching of any kind.
- The PR title is untrusted and is only written to the summary as escaped text.

### What the suite cannot protect against

The tests of the pull request run its own code on the runner. The suite
itself writes no cache, but a job started from the default branch also holds
that branch's Actions cache token, so code in the pull request could write a
cache entry directly. The release and end-to-end workflows
(`reusable-frontend-build.yml`, `e2e-tests.yml`) restore npm and pnpm caches
from that scope. Dispatching the suite on a pull request you have not read is
therefore comparable to letting its author write to the default branch cache.

- Read the diff before you dispatch, and dispatch only for authors you trust.
- Treat the result as advisory, not as a merge gate.
- A structural fix is outside this change: stop restoring dependency caches in
  workflows that hold secrets, or run the tests on a runner with no cache
  access.

## Interface for reusable workflows

Each `_pr-*.yml` is `workflow_call` only, with two required string inputs:
`repository` (owner/name) and `ref` (an exact 40-hex commit sha). They must
validate the sha format before checkout.

## Components

| Component | Workflow | Checks |
|---|---|---|
| `entity-service` | `_pr-entity-service.yml` | Go build and tests of the entity service against an ephemeral Postgres with fictional data. |
| `go-services` | `_pr-go-services.yml` | Build and tests of the Go backend services. |
| `webapps` | `_pr-webapps.yml` | Install, type check, lint, tests and build of the web apps. |
| `openapi` | `_pr-openapi.yml` | `.github/scripts/check-openapi-specs.py` over every tracked OpenAPI spec: stray keys from unquoted commas, duplicate keys, files that do not parse. |

The `_pr-*.yml` files are `workflow_call` only and cannot be dispatched alone.

## Reading the result

Open the run, then the summary page. It shows, top to bottom: the PR header
(title, base, head sha, tested ref, components, changed files), one section per
component (what ran, counts, what was skipped and why), and a final table with
one row per component: `passed`, `not selected`, or the failing result. The
`Report` job fails when any selected component did not pass, so the run status
is the verdict. Failure logs and reports are attached as artifacts.

## Limits and known behaviour

- Dispatch limitation, measured on a fork: GitHub only lets you dispatch a
  `workflow_dispatch` workflow by name (UI or `gh workflow run`) when the file
  is on the repository's default branch, or has already been registered by an
  earlier event on another branch (a push, for example). A dispatch-only
  workflow that lives solely on a non-default branch answers
  `HTTP 404: workflow <file> not found on the default branch`. Deliver the suite
  by merging it to the default branch. After that, `--ref <branch>` runs the
  suite code of that branch.
- The suite checkout is whatever the dispatching ref contains. Dispatching from
  `main` uses main's suite; dispatching from another ref uses that ref's.
- Concurrency is per `repository` plus `pr` input string. A URL and a bare
  number for the same PR run in separate groups.
- The token is the built-in read-only `GITHUB_TOKEN`; a PR in a repository it
  cannot read reports "not found".
- `mergeable` is computed by GitHub on demand; the resolver retries for about
  20 seconds and then treats the PR as not mergeable.

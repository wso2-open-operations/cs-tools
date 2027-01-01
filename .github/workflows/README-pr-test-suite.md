# PR test suite

Three entry points share the same reusable workflows (`_pr-*.yml`):

| Entry point | Trigger | What it runs |
|---|---|---|
| `pr-gate.yml` | Automatic, every pull request into `main` or `dev-app-csm-portal` | Tiered by changed paths and risk. See "Automatic gate". |
| `nightly-full-suite.yml` | Schedule (20:30 UTC daily) and manual dispatch | Every component, in full, on the heads of `main` and `dev-app-csm-portal`. |
| `pr-test-suite.yml` | Manual dispatch only | The components you select, in full, for one pull request. See "Manual suite". |

## Automatic gate (`pr-gate.yml`)

Runs on `pull_request` (opened, synchronize, reopened, ready_for_review,
labeled, edited). The `changes` job lists the paths the pull request changes and
`.github/scripts/pr-gate/classify.py` decides which tiers run. The decision
and its reasons are written to the run summary. Tiering is by path and risk,
never by diff size: a one-line change to a migration is the risky kind.

### Tiers

| Change | Fast tier | Full tier |
|---|---|---|
| Documentation only (`README.md`, `CLAUDE.md`, Markdown under `docs/`, at the repository root or under `.github/`, `LICENSE`, issue templates), or paths outside every tested component | nothing | nothing |
| A Go module (any directory with a `go.mod`) | Per touched module: `go build ./...`, `go vet ./...`, `go test` with no database. Tests that need a database skip, and skips do not fail this tier. | The Postgres-backed entity-service suite, or the Go services suite with its strict skip allow-lists, for the touched module only. Replaces the fast tier for that module. |
| A tested webapp (`apps/csm-portal/webapp`, `apps/customer-portal/webapp`) | Per touched webapp: frozen install, typecheck, lint, and only the unit tests related to the changed source files. | Per touched webapp: the whole unit test suite, the skip allow-list and the production build. Decided per webapp. |
| An OpenAPI spec (`*openapi*.yaml`) | The spec check over every spec, plus the Go tier of the module that owns the spec (its route and contract tests read it). | Same. |

Webapp fast tier, "related" tests: the classifier hands the changed files
under `src/` of the webapp to `vitest related`, which follows imports from
those files to the test files that reach them (a changed test file is related
to itself) and runs only those. The run summary lists the test files that
ran. When no changed file is under `src/`, or no test imports the changed
files, no unit test runs and the summary says so. Limits worth knowing: a
widely imported file reaches many tests, so the related run is not always
short; only static imports are followed; and a red test elsewhere in the
suite is not seen. The runner does not follow an import with a query suffix
(`./theme.css?raw`), so `query_importers.py` first adds the files that import
a changed file that way; if that search cannot read a source file, the whole
unit test suite runs instead. A webapp runs its full tier instead when more than 40 of
its source files changed (`WEBAPP_RELATED_MAX_FILES`), when its dependencies,
build or test configuration changed, or when the label or a CI change puts
every component in the full tier.

Markdown is not ignored in general. Some of it is compiled into a service or
a webapp, so any other Markdown file inside a Go module or a tested webapp
touches that component.

Some tests read files of another module (a contract test of a backend reading
the entity-service spec, a parity fixture, a compose config). Those files are
listed in `CROSS_MODULE_READERS` in `classify.py` and also touch the modules
whose tests read them. Add a row when a test starts reading a file outside
its own module; the nightly run is the backstop for a row that is missing.
The rule tables are shared by `main` and `dev-app-csm-portal`: a reader
module that does not exist on the branch under test is skipped and named in
the run summary.
Webapp unit tests that read files outside the webapp are listed the same way
in `CROSS_WEBAPP_READERS`: a change to such a file runs the reading tests in
the webapp fast tier, or the webapp full tier if a listed test is gone.

The full tier runs when at least one of these holds:

1. A risky path changed: full tier for the component that owns the path.
2. The pull request carries the label `full-suite`: full tier for every
   component, touched or not. Adding the label starts a new run.
3. Anything under `.github/workflows/` or `.github/scripts/` changed (other
   than Markdown): full tier for every component, because the pull request
   changes how it is judged.
4. A webapp rule holds (see the related tests paragraph above).

The base branch does not select a tier. Most pull requests target `main`, so
"base is `main` means full tier" would run the whole suite for every one-line
change. A release pull request from `dev-app-csm-portal` into `main` reaches
the full tier through the risky paths it carries, the label is there for
anything else, and the nightly run covers both branches in full. Changing the
base of an open pull request still starts a new run, because the list of
changed paths depends on the base.

Risky paths are listed in one place, `RISKY_PATHS` in
`.github/scripts/pr-gate/classify.py`: database migrations, data access
packages, SQL files, authentication and access middleware, route wiring,
`go.mod` and `go.sum`, and webapp dependency, build and test config files. Edit that
list or the label name there, and run the unit tests:

```sh
python3 -m unittest discover -s .github/scripts/pr-gate -p 'test_*.py' -v
```

### The `gate` job

`gate` is the single verdict and the only check meant to be made required. It
always runs. It fails when a job that `changes` selected failed or was
cancelled, when `changes` itself did not succeed, or when a job ran without
being selected. It passes when jobs were skipped by design, including a
documentation-only pull request where only `changes` and `gate` run.

Events that cannot change the verdict (a title or body edit, a label other
than `full-suite`) start a no-op run. It uses its own concurrency group, so
it never cancels a real run; every job is skipped; and its last job is named
"no-op event (earlier gate verdict stands)", not `gate`, so it creates no
`gate` check. The `gate` check of the last real run for the commit stays the
verdict. A base branch change is not a no-op: it is classified again against
the new base.

### What the gate tests

`github.sha` of the `pull_request` event: GitHub's test merge of the pull
request into its base. `changes` diffs that merge commit against its first
parent (the base tip), which is exactly what merging would change. GitHub does
not start `pull_request` workflows for a pull request with merge conflicts, so
a conflicted pull request gets no gate run until the conflict is resolved.

### Trust model for `pull_request` runs

- The trigger is `pull_request`, never `pull_request_target`. For a pull
  request from a fork GitHub gives the run a read-only token and no secrets,
  whatever the workflow asks for. The workflow asks for `contents: read` only.
- Cache scope: a `pull_request` run can only write Actions cache entries
  scoped to its own merge ref (`refs/pull/<n>/merge`). It cannot write into
  the scope of `main` or any other base branch, so it cannot plant a cache
  entry that release workflows later restore. The gate itself reads and
  writes no cache.
- The pull request's own code runs on the runner (its tests, its build). With
  a read-only token, no secrets and no base branch cache scope, that is the
  intended exposure.
- The gate judges a pull request with the pull request's own copy of
  `.github/`. Workflows and scripts both come from the test merge commit, so a
  pull request can edit an allow-list, a baseline or the gate itself. This
  cannot leak anything, but it can turn the check green. The guard is review:
  a change under `.github/workflows/` or `.github/scripts/` forces the full
  tier for every component and says so in the summary. Review such a pull
  request as a change to the gate. A CODEOWNERS rule on `.github/` is the
  structural fix and is not part of this suite.
- First-time contributors from forks may need a maintainer to approve the
  workflow run, depending on the repository's Actions settings.

### Nightly run (`nightly-full-suite.yml`)

Resolves the heads of `main` and `dev-app-csm-portal` to commit shas and runs
all four components in full against each (once, when both are at the same
commit). Neither branch gets a full run per pull request, so this is what
catches a database-backed test broken by a change outside the risky paths, a
red test the related-tests run did not reach, or a broken production build.

GitHub only fires `schedule` from the workflow file on the repository's
default branch. The nightly run therefore starts only once this file is on
the default branch, and a scheduled run uses the default branch's copy of the
suite scripts and lists for both branches: an allow-list or baseline updated
only on `dev-app-csm-portal` is not seen until it is merged to the default
branch. A run started by hand uses the copy on the ref chosen in "Use workflow
from", whatever its `branches` input says.
Scheduled runs are limited to the upstream repository; a manual dispatch
(with an optional `branches` input) works anywhere the file is on the default
branch.

The nightly run executes the head of the integration branch in the default
branch's Actions context. It only ever resolves a branch of this repository,
never a fork, so the code it runs has passed the same review and merge as any
other code on that branch. A job on the default branch still holds that
branch's cache scope, even though this workflow has no cache steps.

## Manual suite (`pr-test-suite.yml`)

A person dispatches it and it tests a pull request merged into its base
branch, with every selected component in full. Use it for a pull request the
gate only ran the fast tier for, or for a pull request into another branch.

### Dispatch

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

### What is tested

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

### Trust model of the manual suite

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

### What the manual suite cannot protect against

The tests of the pull request run its own code on the runner. The suite
itself writes no cache, but a job started from the default branch also holds
that branch's Actions cache token, so code in the pull request could write a
cache entry directly. The release and end-to-end workflows
(`reusable-frontend-build.yml`, `e2e-tests.yml`) restore npm and pnpm caches
from that scope. Dispatching the suite on a pull request you have not read is
therefore comparable to letting its author write to the default branch cache.

This applies to dispatched runs only. The automatic gate runs on
`pull_request`, whose cache scope is the pull request's own merge ref.

- Read the diff before you dispatch, and dispatch only for authors you trust.
- Treat the result of a dispatched run as advisory. The check meant to gate
  merges is the `gate` job of `pr-gate.yml`.
- A structural fix is outside this change: stop restoring dependency caches in
  workflows that hold secrets, or run the tests on a runner with no cache
  access.

## Interface for reusable workflows

Each `_pr-*.yml` is `workflow_call` only, with two required string inputs:
`repository` (owner/name) and `ref` (an exact 40-hex commit sha). They must
validate the sha format before checkout. Each checks out its scripts and lists
from `github.sha` of the calling run: the dispatching ref for the manual
suite and for a nightly run started by hand, the default branch for the
scheduled nightly run, the test merge commit for the gate.

Every artifact name contains `ref`, because the nightly run calls
each workflow once per commit within one run and artifact names must be unique
in a run. Downloads are limited to the same `ref`.

Optional inputs, used by the gate and defaulting to the full behaviour:

| Workflow | Input | Default | Meaning |
|---|---|---|---|
| `_pr-webapps.yml` | `apps` | `["csm-portal", "customer-portal"]` | JSON array of the webapps to test. |
| `_pr-webapps.yml` | `fast_apps` | `[]` | JSON array of the webapps that run the fast tier (typecheck, lint, related tests only). |
| `_pr-webapps.yml` | `related_files` | `{}` | JSON object, webapp name to the changed source files whose related tests the fast tier runs. |
| `_pr-go-services.yml` | `modules` | `[]` | JSON array of module directories to keep; empty tests every discovered module. |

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

- The gate's fast tier proves nothing about database-backed tests: about a
  fifth of the entity-service tests skip without a database. The full tier
  and the nightly run are what exercise them.
- Webapps other than the two listed, and anything that is not a Go module, a
  tested webapp or an OpenAPI spec, start no tier.
- Removing `full-suite` does not start a run; the next push picks the change
  up.
- The gate and the Go services workflow discover Go modules by the same rules
  (a unit test compares them). If the gate asks for a module the workflow does
  not find, the run fails instead of passing with nothing tested.
- `openapi-spec-check.yml` still runs on its own for spec changes; the gate's
  OpenAPI job performs the same check.

- Dispatch limitation, measured on a fork: GitHub only lets you dispatch a
  `workflow_dispatch` workflow by name (UI or `gh workflow run`) when the file
  is on the repository's default branch, or has already been registered by an
  earlier event on another branch (a push, for example). A dispatch-only
  workflow that lives solely on a non-default branch answers
  `HTTP 404: workflow <file> not found on the default branch`. Deliver the suite
  by merging it to the default branch. After that, `--ref <branch>` runs the
  suite code of that branch.
- The manual suite's checkout is whatever the dispatching ref contains. Dispatching from
  `main` uses main's suite; dispatching from another ref uses that ref's.
- Concurrency is per `repository` plus `pr` input string. A URL and a bare
  number for the same PR run in separate groups.
- The token is the built-in read-only `GITHUB_TOKEN`; a PR in a repository it
  cannot read reports "not found".
- `mergeable` is computed by GitHub on demand; the resolver retries for about
  20 seconds and then treats the PR as not mergeable.

# Knowledge base

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## SearchKBArticles failed on any page containing a row with a NULL body/state/author_id

Reported live: `POST /kb-articles/search` returning 500 (`cannot scan NULL into
*string`), which the staff portal's Knowledge page surfaced as "Failed to search
KB articles". `knowledge_article` (migration 0044) allows NULL in `body`, `state`,
`knowledge_base_id`, `author_id` and `latest`, and on staging 2,386 of the 7,794
`latest = true` rows have a NULL `body`, 2,403 a NULL `author_id` and 1 a NULL
`state` (`knowledge_base_id` had none). `domain.KBArticle` declares all five as
required, non-pointer fields, and `scanKBArticle` scanned the columns straight
into them, so a single such row failed the whole page.

Fixed the same way as `CaseView.InternalID` and `DeploymentView.Type` (see those
sections above): the wire contract is unchanged (`KnowledgeBaseID`/`Body`/`State`/
`AuthorID` stay required strings, `Latest` a plain bool, `""`/`false` when the
column is NULL, so `openapi.yaml` and the portal clients are unaffected), and only
the scan side changes. `scanKBArticle` scans those five columns into pointer
locals and converts them with `stringOrEmpty(...)` (`latest != nil && *latest`
for the bool). It is the only place that scans `knowledge_article` columns, and
`CreateKBArticle`, `GetKBArticleByID`, `SearchKBArticles`, `UpdateKBArticleState`
and `UpdateKBArticleContent` all go through it, so every read path and every
`RETURNING` scan is covered by the one change.

`kb_article_repo_test.go` scans rows with NULL columns through a fake row that,
like pgx, rejects a NULL into a non-pointer destination, so it fails if the scan
reverts to plain destinations. `kb_article_repo_integration_test.go` runs search,
get-by-id and edit against a real `knowledge_article` table (skipped without
`CASE_STATS_TEST_DSN`).

An article whose `state` is NULL reads as `state: ""`. The service's
`isLegalKBArticleTransition` has no transition out of an unrecognised state, so
`PATCH` on such an article returns a 400 ("invalid state transition") rather than
a 500 — it is listed and viewable, but needs its state set before it can move
through review.

### `knowledge_article_history` has its own migration (0203) and creates the table only if it is missing

Two paths use the table — `ListKBArticleHistory`, and the history insert inside
`UpdateKBArticleState`'s transaction (so a state transition rolls back entirely
where the table is absent). `UpdateKBArticleContent` does not touch it, and search
never does. The table used to be defined only by the old-style pair
`000030_knowledge_article_history.up.sql` / `.down.sql`, which this change removes.
It was never part of the numbered series, so a database built from `migrations/`
got no table, and staging had it only because someone created it by hand (before
22:26 IST on 6 October 2026; the seven rows in it are test transitions).

**`0203_knowledge_article_history.sql` is `CREATE TABLE IF NOT EXISTS` plus
`CREATE INDEX IF NOT EXISTS`, and nothing else.** It never drops, truncates,
alters or rewrites, so it is safe on a database that already has the table (hand
made, or from an earlier run), safe to re-run, and safe on a database that is
refilled from ServiceNow: an existing table and its rows are left exactly as they
are. Keep it that way. If the table ever needs another column, add a new numbered
`ALTER TABLE ... ADD COLUMN IF NOT EXISTS` migration; do not edit 0203 into a
drop-and-recreate.

**Why the legacy pair had to go, not just be joined by a new file.** `make migrate`
globs `migrations/*.sql` and runs every file not yet recorded in
`csm_migration_applied_migration`, `.down.sql` files included, in name order. The
`000030` pair was never recorded on staging, and `.down.sql` sorts before `.up.sql`,
so the next `make migrate` against it would have run the `.down.sql` first
(`DROP TABLE knowledge_article_history`, rows gone) and then the `.up.sql`
(`CREATE TABLE IF NOT EXISTS`, an empty table again). That is the repo-wide trap
described in the top-level `CLAUDE.md` ("Only `NNNN_*.sql` belongs in that
folder"), and here it would have silently emptied the history.
`kb_article_repo_integration_test.go` runs 0203 repeatedly over a table that holds
rows and asserts they survive.

The other old-style KB pairs (`000020`–`000027`) are the same trap and are **not**
touched here; `000027_replace_kb_tables_with_real_schema.down.sql` drops
`knowledge_article` and `knowledge_base`. They need their own change.

## Knowledge bases have a public flag the public Knowledge Portal filters on

`knowledge_base.is_public` (`BOOLEAN NOT NULL DEFAULT false`) marks a knowledge base the public
Knowledge Portal (`apps/knowledge-portal`) may serve; every base is private until an operator sets
it. The column is not created by this repo's migrations: it already exists in the shared staging and
production databases, so a database built from this repo's `migrations/` alone needs it added by
hand (`ALTER TABLE knowledge_base ADD COLUMN IF NOT EXISTS is_public boolean NOT NULL DEFAULT false`)
before the knowledge base reads work. It is returned as `isPublic` on every knowledge base read. `GET /knowledge-bases?publicOnly=true`
returns only active public bases (`true`/`false`/absent only, once; anything else is a 400), and
`publicOnly: true` in the `POST /kb-articles/search` body restricts to published articles of those
bases whatever `states` says. The CSM Portal never sends either and sees every base as before.

The portal sends the list filter as a **query parameter, never a body field**: request bodies are
decoded strictly here, so a body field an older build does not know fails the whole call with 400,
which is exactly what happened when a portal build carrying `publicOnly` in the search body ran
against an entity-service without it, and every active base, internal ones included, was listed.
Keep a new portal-facing filter on the list route a query parameter for the same reason.

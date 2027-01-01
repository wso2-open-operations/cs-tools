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

### The knowledge base manager tables have their own migration (0251); the 000020–000027 chain is gone

The other old-style KB pairs, `000020`–`000027`, were removed later, the same way
as `000030`. `000020` referenced `products`, `users` and `cases`, which this schema
has never had, so every fresh `make migrate` and compose stack stopped on it once
the earlier blockers were fixed (`relation "products" does not exist`, and on a
rerun `type "kb_article_state_enum" already exists`, because `make migrate` had
already committed 000020's first statement). Existing databases only passed
because they had the files recorded.

What the chain left behind:

- `000020`–`000026` built an older design (`knowledge_bases`, `kb_articles`,
  `kb_managers`, `kb_article_history`, their triggers and enum). `000027` dropped
  all of it, but `000020`'s `pg_trgm` extension stays installed; nothing uses it.
- `000027`'s `knowledge_base` is `0044_kb_tables.sql`'s (the shared table;
  csm-sync-service has the identical file). Its `knowledge_article` is 0044's
  **without the foreign keys** on `author_id` and `revised_by_id` (to `"user"`) and
  `source_case_id` (to `work_item`). 0044 is `CREATE TABLE IF NOT EXISTS`, so a
  database where 000027 ran before 0044 (the old plain glob ran the 6-digit files
  first; only possible where the plural `products`/`users`/`cases` existed, i.e.
  old local databases) lacked those three until
  `0361_knowledge_article_user_and_case_fks.sql` (numbered after csm-sync-service's
  own 0261, since the table is the sync's). For each column it adds 0044's
  constraint (`knowledge_article_<column>_fkey`, `ON DELETE SET NULL`) unless a
  foreign key from the column to the right table is already there, under any name;
  "Adding a missing foreign key" below says how, and when a key is not added or
  not validated. Where 0044 made the table all three keys are there, and 0262
  changes nothing. `knowledge_article_fk_migration_test.go` checks the column list
  against 0044's own `REFERENCES` lines and, with `CASE_STATS_TEST_DSN`, that a
  table made by 000027 ends up identical to 0044's, the WARNINGs, the lock_timeout
  (with `work_item` held by another transaction) and, only with a superuser
  `CASE_STATS_TEST_DSN`, the orphan count under `work_item`'s row-level policies:
  under any other role that test skips, and plain `go test` still prints `ok`.
- `knowledge_base_manager_user` / `knowledge_base_manager_group` and their three
  indexes existed only in `000027`. `kb_manager_repo.go` reads them, and
  csm-sync-service does not map knowledge base managers, so they are
  entity-service's alone.

`0355_knowledge_base_manager_tables.sql` creates those two tables and indexes,
every statement `IF NOT EXISTS`, and gives `knowledge_base_manager_user.user_id`
the foreign key `000027` left out: `REFERENCES "user"(id) ON DELETE CASCADE`
(constraint `knowledge_base_manager_user_user_id_fkey`). `group_id` has none, as in
000027 (groups are not rows here; `group_name` is kept beside the id).

- **Why the foreign key.** 000027's header said the real shared-database tables
  carry FKs on `author_id`/`revised_by_id`/`user_id` to `"user"`, left out only
  because the local database then had a plural `users` table (`git show
  67f35215a:entity-service/migrations/000027_replace_kb_tables_with_real_schema.up.sql`).
  The `knowledge_article` half of that matches csm-sync-service's 0044. 000020
  cannot run on a database the sync built, so a deployed database cannot have the
  manager tables from 000027 through `make migrate`. The delete action of the real
  constraint is not recorded; CASCADE matches `knowledge_base_id` (`user_id` is NOT
  NULL, so SET NULL is impossible).
- **Where the tables already exist** nothing is dropped, rewritten or deleted;
  where 000027 made them, every `CREATE` changes nothing, though each `CREATE
  INDEX IF NOT EXISTS` still takes SHARE on its table first. Unless a foreign key
  from `user_id` to `"user"` is already there, under any name, 0251 adds
  `knowledge_base_manager_user_user_id_fkey` as described below.
- **Errors.** A 23503 on `POST /kb-manager-users` names the field
  (`userId does not refer to an existing user`, `knowledgeBaseId does not refer to
  an existing knowledge base`) by constraint name, and never returns `pgErr.Detail`.
  It used to say "knowledge base does not exist" plus the Detail for both.

**Adding a missing foreign key (0251, 0262).** Both add a key to a table that may
already hold rows, so neither may hold a strong lock for long, nor leave anything
undone without saying so:

- **Two statements.** A first DO block adds the constraint `NOT VALID`: no row is
  read, and every inserted row, and every row whose key column is changed, is
  checked from then on. The ADD takes SHARE ROW EXCLUSIVE on the table and on the
  one it references (`"user"` or `work_item`), which waits for every open
  transaction that has written to either and holds every later writer behind it,
  so the block commits straight after the add. A second DO block, a transaction
  of its own under `make migrate` (`psql -f`, autocommit), counts the rows that
  point nowhere and validates the constraint under SHARE UPDATE EXCLUSIVE and ROW
  SHARE, which block no reads or writes; it also validates a constraint an earlier
  run added but did not get to validate.
  The compose runner applies a file with `psql -1`, as one transaction, so there
  the first block's locks last to the end of the file (local stacks only).
- **`lock_timeout` is 5s**, `SET` at the top of the file and `RESET` at the end, as
  0207 and 0210 do. A lock not granted in time fails that statement with 55P03
  (`lock_not_available`) and keeps nothing it did; `make migrate` stops without
  recording the file. Run it again once the tables are quiet.
- **Two outcomes are left for an operator**, each a `RAISE WARNING` naming the
  table, column and constraint. Rows that point at a user or work item that does
  not exist are counted and kept as they are, and the constraint stays NOT VALID
  (still enforced for new rows). A constraint that already holds the name the file
  would give the key, and is not that key, means no key is added for that column.
  The file is recorded either way and never runs again, so these WARNINGs are the
  only signal it gives. `SELECT conrelid::regclass, conname FROM pg_constraint
  WHERE contype = 'f' AND NOT convalidated;` lists every foreign key left NOT
  VALID; `SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint WHERE
  conrelid = 'knowledge_article'::regclass AND contype = 'f';` (likewise
  `knowledge_base_manager_user`) lists the keys a table has. Each file's header
  gives the cleanup: delete (0251) or clear (0262) the rows, then `VALIDATE
  CONSTRAINT`; for a taken name, rename the other constraint and add the key by
  hand. Run 0262's `UPDATE` as a superuser or after `SELECT
  set_config('app.is_internal', 'true', false)`: `work_item`'s row-level policies
  otherwise hide every work item from it, and it clears every `source_case_id`.
  0262 counts its orphans as an internal session for the same reason.
- **What dev, staging and production have was not checked against their
  catalogs.** That `knowledge_article` there carries 0044's three keys, and that
  the real `knowledge_base_manager_user.user_id` references `"user"`, rest on
  000027's header and csm-sync-service's 0044. The second query above, or `\d
  knowledge_article` and `\d knowledge_base_manager_user`, run read-only on each
  settles it.

A database where a fresh `make migrate` already died inside `000020` keeps an
unused `kb_article_state_enum` type; it is harmless and can be dropped by hand.
`kb_manager_migration_test.go` pins the shape (including the lock_timeout and the
two DO blocks, with a checker that is itself tested both ways) and checks that the
legacy files stay gone and that no other migration creates the manager tables
(another migration may alter them, index them or put policies on them). With
`CASE_STATS_TEST_DSN` it checks that a fresh database and a 000027 one end with the
same catalog, that rows are kept (with and without a user), that an existing user
foreign key is left alone, the WARNINGs, a taken name, a constraint an earlier run
left NOT VALID, the lock_timeout (with `"user"` held by another transaction), and
the repository's 23503 messages.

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

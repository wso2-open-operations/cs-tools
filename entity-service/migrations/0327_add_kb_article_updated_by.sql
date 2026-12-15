-- Guarded (empty-database build). This file belongs to the legacy local
-- knowledge base chain, 000020-000026, which 000027 replaces: 000027 drops
-- every table, trigger, function and type the chain creates. The chain was
-- written against an early local schema (tables products, users, cases) that
-- no database built from these migrations has; 0044_kb_tables.sql creates the
-- knowledge base tables in use. make migrate applies the 6-digit files last,
-- so on a database built from empty this file used to fail with `relation
-- ... does not exist` and stop the run. It now runs its original statements,
-- unchanged below, only when the tables they need exist, and otherwise does
-- nothing. A database that recorded this file never re-runs it.
DO $legacy_kb$
BEGIN
    IF to_regclass('kb_articles') IS NULL OR to_regclass('users') IS NULL THEN
        RAISE NOTICE '000021: skipped, the legacy tables it needs (kb_articles, users) do not exist';
        RETURN;
    END IF;

ALTER TABLE kb_articles ADD COLUMN updated_by TEXT NULL REFERENCES users(id);

END
$legacy_kb$;

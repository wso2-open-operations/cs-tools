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
    IF to_regclass('kb_articles') IS NULL OR to_regclass('knowledge_bases') IS NULL THEN
        RAISE NOTICE '000023: skipped, the legacy tables it needs (kb_articles, knowledge_bases) do not exist';
        RETURN;
    END IF;

CREATE OR REPLACE FUNCTION check_kb_article_knowledge_base_active()
RETURNS TRIGGER AS $$
DECLARE
  kb_active BOOLEAN;
BEGIN
  SELECT is_active INTO kb_active FROM knowledge_bases WHERE id = NEW.knowledge_base_id;
  IF kb_active IS FALSE THEN
    RAISE EXCEPTION 'Cannot create a KB article under a deactivated knowledge base';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_kb_article_knowledge_base_active
  BEFORE INSERT ON kb_articles
  FOR EACH ROW EXECUTE FUNCTION check_kb_article_knowledge_base_active();

END
$legacy_kb$;

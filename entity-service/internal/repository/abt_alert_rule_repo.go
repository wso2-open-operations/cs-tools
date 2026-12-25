// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ABTAlertRuleRepository stores ABT case alert spaces (migration 0390). It
// checks nothing about who may do what: ABTAlertRuleService does.
type ABTAlertRuleRepository interface {
	// ABTTeams are the CRE ABTs (teams of type cre-abt) that have a key.
	ABTTeams(ctx context.Context) ([]domain.ABTAlertTeam, error)
	// AmericasTeamKeys are the keys of the Americas CRE team, recognised by
	// name or key as paging_chain_repo.go does (americasTeamPattern), because
	// the key differs between environments.
	AmericasTeamKeys(ctx context.Context) ([]string, error)
	ListRules(ctx context.Context) ([]ABTAlertRuleRow, error)
	GetRule(ctx context.Context, id string) (*ABTAlertRuleRow, error)
	// CreateRule saves a space with its webhook in one transaction and
	// returns it as saved, read in that transaction. A team key that is not a
	// CRE ABT when the space is written is ErrABTTeamNotABT.
	CreateRule(ctx context.Context, actor string, w ABTAlertRuleWrite, webhookURL, hint string) (ABTAlertRuleRow, error)
	// UpdateRule locks the space, passes it as it is now and the CRE ABTs,
	// read after the lock in the same transaction, to change, and writes
	// what change returns, with the webhook URL when one is given, in one
	// transaction. It returns the space as saved, nil when there is no such
	// space; an error from change is returned as is and nothing is written.
	// A new team key that is not a CRE ABT when the space is written is
	// ErrABTTeamNotABT; an unchanged key is not checked.
	UpdateRule(ctx context.Context, actor, id string, change ABTAlertRuleChange, webhookURL, hint string) (*ABTAlertRuleRow, error)
	// DeleteRule deletes the space. With a check, it first locks the space
	// (FOR UPDATE), reads it and passes it to check in the same transaction;
	// an error from check is returned as is and nothing is deleted. A nil
	// check deletes without reading. found is false when there is no such
	// space.
	DeleteRule(ctx context.Context, actor, id string, check ABTAlertRuleCheck) (found bool, err error)
	// Webhook is the space's URL and when it was set, with the space itself,
	// all from one snapshot. URL is "" when it has none; Space is nil when
	// there is no such space.
	Webhook(ctx context.Context, id string) (ABTAlertWebhook, error)
	// RuntimeSnapshot reads the spaces, their URLs and the CRE ABTs in one
	// read-only snapshot, so a concurrent change is seen whole or not at all.
	RuntimeSnapshot(ctx context.Context) (ABTAlertRuntimeSnapshot, error)
	// ClaimTest marks a test as sent at `at`, and clears the last result, only
	// while the space still has the URL set at webhookSetAt (Webhook's SetAt)
	// and no test was sent after notBefore, to this space or to any space with
	// the same URL (webhookHash, its SHA-256, kept even after a space is
	// removed); one transaction decides, so two clicks cannot both pass.
	// Anything else claims nothing.
	ClaimTest(
		ctx context.Context, actor, id string, webhookSetAt time.Time, webhookHash []byte, at, notBefore time.Time,
	) (ABTTestClaim, error)
	// RecordTest stores a test card's outcome only while the space still has
	// the URL set at webhookSetAt (Webhook's SetAt), the one the card went to,
	// and its claim (last_test_at = at) is still the latest. recorded is false
	// when the URL was replaced, the space removed, or a later test claimed it.
	RecordTest(ctx context.Context, actor, id string, webhookSetAt time.Time, status string, at time.Time) (recorded bool, err error)
}

// ErrABTTeamNotABT is a space written with a team that is not a CRE ABT as
// the write sees it: a sync reclassified the team after the service checked.
var ErrABTTeamNotABT = errors.New("the team is not a CRE ABT")

// ABTTestClaim is ClaimTest's decision. The zero value is none (an error).
type ABTTestClaim int

const (
	// ABTTestClaimed: the test is the space's latest; send it.
	ABTTestClaimed ABTTestClaim = iota + 1
	// ABTTestTooSoon: a test was sent after notBefore.
	ABTTestTooSoon
	// ABTTestWebhookChanged: a URL other than the one read was saved since.
	ABTTestWebhookChanged
	// ABTTestNoSpace: the space was removed.
	ABTTestNoSpace
)

// ABTAlertWebhook is a space's stored URL and when it was set (the space's
// webhook_set_at), which tells one saved URL from the next, with the space as
// it was when the URL was read (nil when there is no such space).
type ABTAlertWebhook struct {
	URL   string
	SetAt time.Time
	Space *ABTAlertRuleRow
}

// ABTAlertRuleRow is a stored space. Nullable columns are pointers.
type ABTAlertRuleRow struct {
	ID             string
	TeamKey        string // "" for every ABT, or for no ABT when NoABT
	TeamName       string
	NoABT          bool // cases whose account has no ABT (0393)
	Options        []domain.ABTAlertOption
	WebhookHint    *string
	WebhookSetAt   *time.Time
	WebhookSetBy   *string
	LastTestAt     *time.Time
	LastTestStatus *string
	UpdatedBy      string
	UpdatedOn      time.Time
}

// ABTAlertRuleWrite is a space's settable fields, already validated.
type ABTAlertRuleWrite struct {
	TeamKey string // "" for every ABT, or for no ABT when NoABT
	NoABT   bool
	Options []domain.ABTAlertOption
}

// ABTAlertRuleChange turns a space as it is now, under its row lock, into
// the fields to write; abts are the CRE ABTs read after that lock.
type ABTAlertRuleChange func(cur ABTAlertRuleRow, abts []domain.ABTAlertTeam) (ABTAlertRuleWrite, error)

// ABTAlertRuleCheck refuses a space, as it is under its row lock, that the
// caller may not delete.
type ABTAlertRuleCheck func(cur ABTAlertRuleRow) error

// ABTAlertRuntimeSnapshot is what the runtime read needs, from one snapshot.
type ABTAlertRuntimeSnapshot struct {
	Rules    []ABTAlertRuleRow
	Webhooks map[string]string // by space id
	Teams    []domain.ABTAlertTeam
}

// abtAlertQuerier is a pool or a transaction.
type abtAlertQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type abtAlertRuleRepository struct{ db *pgxpool.Pool }

// NewABTAlertRuleRepository constructs an ABTAlertRuleRepository over the pool.
func NewABTAlertRuleRepository(db *pgxpool.Pool) ABTAlertRuleRepository {
	return &abtAlertRuleRepository{db: db}
}

// inTx runs fn in one transaction that names the person for both audit logs,
// app.audit_actor for the field-level log (0295) and app.actor for the Team
// Schedule's.
func (r *abtAlertRuleRepository) inTx(ctx context.Context, actor string, fn func(pgx.Tx) error) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin abt alert rule change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT set_config('app.audit_actor', $1, true), set_config('app.actor', $1, true)`, actor); err != nil {
		return fmt.Errorf("name the actor for the audit log: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit abt alert rule change: %w", err)
	}
	return nil
}

func (r *abtAlertRuleRepository) ABTTeams(ctx context.Context) ([]domain.ABTAlertTeam, error) {
	return listABTTeams(ctx, r.db)
}

func listABTTeams(ctx context.Context, q abtAlertQuerier) ([]domain.ABTAlertTeam, error) {
	rows, err := q.Query(ctx, `
		SELECT key, COALESCE(NULLIF(btrim(name), ''), key)
		  FROM team
		 WHERE key IS NOT NULL AND lower(type) = 'cre-abt'
		 ORDER BY lower(COALESCE(NULLIF(btrim(name), ''), key)), key`)
	if err != nil {
		return nil, fmt.Errorf("list cre abts: %w", err)
	}
	defer rows.Close()
	var out []domain.ABTAlertTeam
	for rows.Next() {
		var t domain.ABTAlertTeam
		if err := rows.Scan(&t.Key, &t.Name); err != nil {
			return nil, fmt.Errorf("scan cre abt: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// lockABTTeam checks that key is a CRE ABT and holds its team row (FOR
// SHARE) until the transaction ends, so a sync cannot reclassify the team
// between this check and the commit; a sync already writing it is waited for
// and its change seen. A key that is not a CRE ABT is ErrABTTeamNotABT.
func lockABTTeam(ctx context.Context, tx pgx.Tx, key string) error {
	tag, err := tx.Exec(ctx, `
		SELECT 1 FROM team
		 WHERE key = $1 AND lower(type) = 'cre-abt'
		   FOR SHARE`, key)
	if err != nil {
		return fmt.Errorf("lock cre abt: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrABTTeamNotABT
	}
	return nil
}

// AmericasTeamKeys implements ABTAlertRuleRepository.
func (r *abtAlertRuleRepository) AmericasTeamKeys(ctx context.Context) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		SELECT key
		  FROM team
		 WHERE key IS NOT NULL AND lower(COALESCE(type, '')) = 'cre'
		   AND (lower(key) ~ $1 OR lower(COALESCE(name, '')) ~ $1)
		 ORDER BY key`, americasTeamPattern)
	if err != nil {
		return nil, fmt.Errorf("list americas teams: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan americas team: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// abtAlertRuleSelect reads a space with its ABT's name and its options as a
// JSON array in domain.ABTAlertKinds order ($1 in every query that uses it).
const abtAlertRuleSelect = `
	SELECT r.id::text, COALESCE(r.team_key, ''),
	       COALESCE(NULLIF(btrim(t.name), ''), r.team_key, ''), r.no_abt,
	       COALESCE((SELECT json_agg(json_build_object('kind', o.kind, 'severities', o.severities,
	                                                   'slaLevels', o.sla_levels)
	                                 ORDER BY array_position($1::text[], o.kind))
	                   FROM abt_alert_rule_option o WHERE o.rule_id = r.id), '[]'),
	       r.webhook_hint, r.webhook_set_at, r.webhook_set_by,
	       r.last_test_at, r.last_test_status, r.updated_by, r.updated_on
	  FROM abt_alert_rule r
	  LEFT JOIN team t ON t.key = r.team_key`

func scanABTAlertRule(row pgx.Row) (ABTAlertRuleRow, error) {
	var v ABTAlertRuleRow
	var options []byte
	if err := row.Scan(&v.ID, &v.TeamKey, &v.TeamName, &v.NoABT, &options, &v.WebhookHint, &v.WebhookSetAt, &v.WebhookSetBy,
		&v.LastTestAt, &v.LastTestStatus, &v.UpdatedBy, &v.UpdatedOn); err != nil {
		return v, err
	}
	if err := json.Unmarshal(options, &v.Options); err != nil {
		return v, fmt.Errorf("decode abt alert rule options: %w", err)
	}
	return v, nil
}

// replaceABTAlertOptions makes the space's options exactly opts. Unchanged
// options are not rewritten, so the audit log records only real changes.
func replaceABTAlertOptions(ctx context.Context, tx pgx.Tx, id string, opts []domain.ABTAlertOption) error {
	kinds := make([]string, 0, len(opts))
	for _, o := range opts {
		kinds = append(kinds, o.Kind)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM abt_alert_rule_option
		 WHERE rule_id = $1::uuid AND NOT (kind = ANY($2::text[]))`, id, kinds); err != nil {
		return fmt.Errorf("remove abt alert rule options: %w", err)
	}
	for _, o := range opts {
		if _, err := tx.Exec(ctx, `
			INSERT INTO abt_alert_rule_option (rule_id, kind, severities, sla_levels)
			VALUES ($1::uuid, $2, $3, $4)
			ON CONFLICT (rule_id, kind) DO UPDATE
			   SET severities = EXCLUDED.severities, sla_levels = EXCLUDED.sla_levels
			 WHERE (abt_alert_rule_option.severities, abt_alert_rule_option.sla_levels)
			       IS DISTINCT FROM (EXCLUDED.severities, EXCLUDED.sla_levels)`,
			id, o.Kind, nonNil(o.Severities), nonNilInts(o.SLALevels)); err != nil {
			return fmt.Errorf("save abt alert rule option: %w", err)
		}
	}
	return nil
}

func nonNilInts(s []int) []int {
	if s == nil {
		return []int{}
	}
	return s
}

func (r *abtAlertRuleRepository) ListRules(ctx context.Context) ([]ABTAlertRuleRow, error) {
	return listABTAlertRules(ctx, r.db)
}

func listABTAlertRules(ctx context.Context, q abtAlertQuerier) ([]ABTAlertRuleRow, error) {
	rows, err := q.Query(ctx, abtAlertRuleSelect+`
		 ORDER BY r.team_key IS NOT NULL, r.no_abt, lower(COALESCE(t.name, r.team_key, '')), r.created_on, r.id`,
		domain.ABTAlertKinds)
	if err != nil {
		return nil, fmt.Errorf("list abt alert rules: %w", err)
	}
	defer rows.Close()
	var out []ABTAlertRuleRow
	for rows.Next() {
		v, err := scanABTAlertRule(rows)
		if err != nil {
			return nil, fmt.Errorf("scan abt alert rule: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *abtAlertRuleRepository) GetRule(ctx context.Context, id string) (*ABTAlertRuleRow, error) {
	return getABTAlertRule(ctx, r.db, id)
}

func getABTAlertRule(ctx context.Context, q abtAlertQuerier, id string) (*ABTAlertRuleRow, error) {
	v, err := scanABTAlertRule(q.QueryRow(ctx, abtAlertRuleSelect+` WHERE r.id = $2::uuid`, domain.ABTAlertKinds, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get abt alert rule: %w", err)
	}
	return &v, nil
}

func (r *abtAlertRuleRepository) CreateRule(
	ctx context.Context, actor string, w ABTAlertRuleWrite, webhookURL, hint string,
) (ABTAlertRuleRow, error) {
	var saved ABTAlertRuleRow
	err := r.inTx(ctx, actor, func(tx pgx.Tx) error {
		if w.TeamKey != "" {
			if err := lockABTTeam(ctx, tx, w.TeamKey); err != nil {
				return fmt.Errorf("create abt alert rule: %w", err)
			}
		}
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO abt_alert_rule (created_by, updated_by, team_key, no_abt, webhook_hint, webhook_set_at, webhook_set_by)
			VALUES ($1, $1, NULLIF($2, ''), $4, $3, now(), $1)
			RETURNING id::text`, actor, w.TeamKey, hint, w.NoABT).Scan(&id); err != nil {
			return fmt.Errorf("create abt alert rule: %w", err)
		}
		if err := replaceABTAlertOptions(ctx, tx, id, w.Options); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO abt_alert_rule_webhook (rule_id, webhook_url, set_at, set_by)
			VALUES ($1::uuid, $2, now(), $3)`, id, webhookURL, actor); err != nil {
			return fmt.Errorf("store abt alert rule webhook: %w", err)
		}
		// Read back before commit: a read after it could fail, and a client
		// told the create failed would make the space again.
		got, err := getABTAlertRule(ctx, tx, id)
		if err != nil {
			return err
		}
		if got == nil {
			return fmt.Errorf("read back abt alert rule %s: not found", id)
		}
		saved = *got
		return nil
	})
	if err != nil {
		return ABTAlertRuleRow{}, err
	}
	return saved, nil
}

func (r *abtAlertRuleRepository) UpdateRule(
	ctx context.Context, actor, id string, change ABTAlertRuleChange, webhookURL, hint string,
) (*ABTAlertRuleRow, error) {
	var saved *ABTAlertRuleRow
	err := r.inTx(ctx, actor, func(tx pgx.Tx) error {
		// Lock first, then read in a new statement: under Read Committed the
		// read then sees whatever a change that held the lock committed.
		tag, err := tx.Exec(ctx, `SELECT 1 FROM abt_alert_rule WHERE id = $1::uuid FOR UPDATE`, id)
		if err != nil {
			return fmt.Errorf("lock abt alert rule: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		cur, err := getABTAlertRule(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("read abt alert rule %s: not found under its lock", id)
		}
		abts, err := listABTTeams(ctx, tx)
		if err != nil {
			return err
		}
		w, err := change(*cur, abts)
		if err != nil {
			return err
		}
		// abts was read without a lock; hold a new team until commit. An
		// unchanged team stays editable after a sync reclassifies it.
		if w.TeamKey != "" && w.TeamKey != cur.TeamKey {
			if err := lockABTTeam(ctx, tx, w.TeamKey); err != nil {
				return fmt.Errorf("update abt alert rule: %w", err)
			}
		}
		// clock_timestamp(), not now(): now() is when this transaction began,
		// which may be before a change that committed while it waited on the
		// lock, and updatedOn (expectedUpdatedOn) must never go backwards.
		if _, err := tx.Exec(ctx, `
			UPDATE abt_alert_rule
			   SET team_key = NULLIF($2, ''), no_abt = $4, updated_by = $3, updated_on = clock_timestamp()
			 WHERE id = $1::uuid`, id, w.TeamKey, actor, w.NoABT); err != nil {
			return fmt.Errorf("update abt alert rule: %w", err)
		}
		if err := replaceABTAlertOptions(ctx, tx, id, w.Options); err != nil {
			return err
		}
		if webhookURL != "" {
			if err := storeABTAlertWebhook(ctx, tx, actor, id, webhookURL, hint); err != nil {
				return err
			}
		}
		if saved, err = getABTAlertRule(ctx, tx, id); err != nil {
			return err
		}
		if saved == nil {
			return fmt.Errorf("read back abt alert rule %s: not found", id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// storeABTAlertWebhook replaces a space's URL and its hint.
func storeABTAlertWebhook(ctx context.Context, tx pgx.Tx, actor, id, webhookURL, hint string) error {
	// A new URL clears the old URL's test result but keeps last_test_at,
	// so changing the URL does not reset the two-minute test cooldown.
	// webhook_set_at tells one saved URL from the next (ClaimTest, RecordTest),
	// so it is clock_timestamp(), not now(): a save that waited on the row lock
	// would otherwise stamp the time its transaction began.
	if _, err := tx.Exec(ctx, `
		UPDATE abt_alert_rule
		   SET webhook_hint = $2, webhook_set_at = clock_timestamp(), webhook_set_by = $3,
		       last_test_status = NULL
		 WHERE id = $1::uuid`, id, hint, actor); err != nil {
		return fmt.Errorf("mark abt alert rule webhook set: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO abt_alert_rule_webhook (rule_id, webhook_url, set_at, set_by)
		VALUES ($1::uuid, $2, now(), $3)
		ON CONFLICT (rule_id) DO UPDATE
		   SET webhook_url = EXCLUDED.webhook_url, set_at = EXCLUDED.set_at, set_by = EXCLUDED.set_by`,
		id, webhookURL, actor); err != nil {
		return fmt.Errorf("store abt alert rule webhook: %w", err)
	}
	return nil
}

func (r *abtAlertRuleRepository) DeleteRule(ctx context.Context, actor, id string, check ABTAlertRuleCheck) (bool, error) {
	found := false
	err := r.inTx(ctx, actor, func(tx pgx.Tx) error {
		if check != nil {
			// Lock first, then read in a new statement, as UpdateRule does: the
			// space checked is the one deleted, even if a move committed while
			// this waited.
			tag, err := tx.Exec(ctx, `SELECT 1 FROM abt_alert_rule WHERE id = $1::uuid FOR UPDATE`, id)
			if err != nil {
				return fmt.Errorf("lock abt alert rule: %w", err)
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
			cur, err := getABTAlertRule(ctx, tx, id)
			if err != nil {
				return err
			}
			if cur == nil {
				return fmt.Errorf("read abt alert rule %s: not found under its lock", id)
			}
			if err := check(*cur); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `DELETE FROM abt_alert_rule WHERE id = $1::uuid`, id)
		if err != nil {
			return fmt.Errorf("delete abt alert rule: %w", err)
		}
		found = tag.RowsAffected() > 0
		return nil
	})
	return found, err
}

func (r *abtAlertRuleRepository) Webhook(ctx context.Context, id string) (ABTAlertWebhook, error) {
	// One read-only snapshot, so the space (whose ABT the test card names)
	// and the URL the card goes to are the same revision. SetAt is the
	// space's webhook_set_at, written with the URL in the same transaction,
	// so RecordTest can compare it on the row it locks.
	var w ABTAlertWebhook
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(tx pgx.Tx) error {
			space, err := getABTAlertRule(ctx, tx, id)
			if err != nil || space == nil {
				return err
			}
			w.Space = space
			err = tx.QueryRow(ctx, `SELECT webhook_url FROM abt_alert_rule_webhook WHERE rule_id = $1::uuid`, id).
				Scan(&w.URL)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("get abt alert rule webhook: %w", err)
			}
			if space.WebhookSetAt != nil {
				w.SetAt = *space.WebhookSetAt
			}
			return nil
		})
	if err != nil {
		return ABTAlertWebhook{}, fmt.Errorf("read abt alert rule webhook: %w", err)
	}
	return w, nil
}

func (r *abtAlertRuleRepository) RuntimeSnapshot(ctx context.Context) (ABTAlertRuntimeSnapshot, error) {
	var snap ABTAlertRuntimeSnapshot
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(tx pgx.Tx) error {
			var err error
			if snap.Rules, err = listABTAlertRules(ctx, tx); err != nil {
				return err
			}
			if snap.Webhooks, err = listABTAlertWebhooks(ctx, tx); err != nil {
				return err
			}
			snap.Teams, err = listABTTeams(ctx, tx)
			return err
		})
	if err != nil {
		return ABTAlertRuntimeSnapshot{}, fmt.Errorf("read abt alert runtime: %w", err)
	}
	return snap, nil
}

func listABTAlertWebhooks(ctx context.Context, q abtAlertQuerier) (map[string]string, error) {
	rows, err := q.Query(ctx, `SELECT rule_id::text, webhook_url FROM abt_alert_rule_webhook`)
	if err != nil {
		return nil, fmt.Errorf("list abt alert rule webhooks: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, url string
		if err := rows.Scan(&id, &url); err != nil {
			return nil, fmt.Errorf("scan abt alert rule webhook: %w", err)
		}
		out[id] = url
	}
	return out, rows.Err()
}

// errABTURLTestTooSoon rolls ClaimTest's transaction back when the URL had a
// test after notBefore, so the space's own claim is undone too.
var errABTURLTestTooSoon = errors.New("abt alert rule test: the url had a test card too recently")

func (r *abtAlertRuleRepository) ClaimTest(
	ctx context.Context, actor, id string, webhookSetAt time.Time, webhookHash []byte, at, notBefore time.Time,
) (ABTTestClaim, error) {
	claim := ABTTestClaimed
	err := r.inTx(ctx, actor, func(tx pgx.Tx) error {
		// The old result no longer describes the latest attempt, so it goes
		// with the claim. A URL saved after Webhook's read claims nothing:
		// the card would go to the URL that was replaced.
		tag, err := tx.Exec(ctx, `
			UPDATE abt_alert_rule SET last_test_at = $3, last_test_status = NULL
			 WHERE id = $1::uuid AND webhook_set_at = $4::timestamptz
			   AND (last_test_at IS NULL OR last_test_at <= $2)`, id, notBefore, at, webhookSetAt)
		if err != nil {
			return fmt.Errorf("claim abt alert rule test card: %w", err)
		}
		if tag.RowsAffected() > 0 {
			// The URL's own wait, whatever space it is saved on now or was.
			// Rows a day old are of no use to the wait and are removed.
			if _, err := tx.Exec(ctx, `DELETE FROM abt_alert_test_cooldown WHERE last_test_at < $1`,
				notBefore.Add(-24*time.Hour)); err != nil {
				return fmt.Errorf("prune abt alert test cooldowns: %w", err)
			}
			tag, err := tx.Exec(ctx, `
				INSERT INTO abt_alert_test_cooldown (webhook_hash, last_test_at) VALUES ($1, $2)
				ON CONFLICT (webhook_hash) DO UPDATE SET last_test_at = EXCLUDED.last_test_at
				 WHERE abt_alert_test_cooldown.last_test_at <= $3`, webhookHash, at, notBefore)
			if err != nil {
				return fmt.Errorf("claim abt alert test card for its url: %w", err)
			}
			if tag.RowsAffected() == 0 {
				return errABTURLTestTooSoon
			}
			return nil
		}
		// Why not: read in the same transaction, after the update above.
		var sameURL bool
		err = tx.QueryRow(ctx, `
			SELECT webhook_set_at IS NOT DISTINCT FROM $2::timestamptz FROM abt_alert_rule WHERE id = $1::uuid`,
			id, webhookSetAt).Scan(&sameURL)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			claim = ABTTestNoSpace
		case err != nil:
			return fmt.Errorf("read abt alert rule test claim: %w", err)
		case sameURL:
			claim = ABTTestTooSoon
		default:
			claim = ABTTestWebhookChanged
		}
		return nil
	})
	if errors.Is(err, errABTURLTestTooSoon) {
		return ABTTestTooSoon, nil
	}
	if err != nil {
		return 0, err
	}
	return claim, nil
}

func (r *abtAlertRuleRepository) RecordTest(
	ctx context.Context, actor, id string, webhookSetAt time.Time, status string, at time.Time,
) (bool, error) {
	recorded := false
	err := r.inTx(ctx, actor, func(tx pgx.Tx) error {
		// A URL saved while the card was sending clears last_test_status;
		// recording this result then would mark the new URL tested. A later
		// test (claimed after this one outlived the cooldown) moves
		// last_test_at; recording then would overwrite its newer result. The
		// checks are on the row being updated, so they are re-checked after a
		// concurrent change that holds the row's lock commits.
		tag, err := tx.Exec(ctx, `
			UPDATE abt_alert_rule SET last_test_status = $2
			 WHERE id = $1::uuid AND webhook_set_at = $4::timestamptz
			   AND last_test_at = $3::timestamptz`, id, status, at, webhookSetAt)
		if err != nil {
			return fmt.Errorf("record abt alert rule test card: %w", err)
		}
		recorded = tag.RowsAffected() > 0
		return nil
	})
	return recorded, err
}

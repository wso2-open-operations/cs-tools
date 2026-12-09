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
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// CallAlertChainRow is one chain snapshot to store (migration 0326).
type CallAlertChainRow struct {
	ChainID    string
	TargetType string
	TargetID   string
	Ladder     string
	Status     string
	EndReason  string
	StartedOn  time.Time
	EndedOn    *time.Time
	ReportedOn time.Time
	Snapshot   domain.CallAlertChainReport
}

// CallAlertChainRepository is the call_alert_chain table.
type CallAlertChainRepository interface {
	// Upsert stores a snapshot. An older snapshot than the stored one, or any
	// snapshot of a chain that has already ended, changes nothing.
	Upsert(ctx context.Context, row CallAlertChainRow) error
	// List returns a record's chains, newest first.
	List(ctx context.Context, targetType, targetID string, limit int) ([]domain.CallAlertChain, error)
}

type callAlertChainRepository struct{ db *pgxpool.Pool }

// NewCallAlertChainRepository constructs a CallAlertChainRepository.
func NewCallAlertChainRepository(db *pgxpool.Pool) CallAlertChainRepository {
	return &callAlertChainRepository{db: db}
}

// callAlertChainLockKey is the advisory lock a record's chains on one ladder
// are written under.
func callAlertChainLockKey(targetType, targetID, ladder string) string {
	return "call-alert-chain:" + targetType + ":" + strings.ToLower(targetID) + ":" + ladder
}

// chainReplacedReason is the end of a chain a newer one took over from.
const chainReplacedReason = "A new call chain started"

func (r *callAlertChainRepository) Upsert(ctx context.Context, row CallAlertChainRow) error {
	snapshot, err := json.Marshal(row.Snapshot)
	if err != nil {
		return fmt.Errorf("encode call alert chain: %w", err)
	}
	var endReason *string
	if row.EndReason != "" {
		endReason = &row.EndReason
	}
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		// One writer per record and ladder at a time: two processes reporting
		// two chains at once (a rolling restart) would otherwise each miss the
		// other's uncommitted row, and both would stay running.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			callAlertChainLockKey(row.TargetType, row.TargetID, row.Ladder)); err != nil {
			return fmt.Errorf("lock call alert chains: %w", err)
		}
		// A sender that named chains by their start in Unix seconds may have
		// reported this very chain (same id prefix and second, same start)
		// before a restart: that running row is this chain, so it takes the
		// millisecond id rather than staying behind as a second running row.
		if legacy, ok := legacyChainID(row.ChainID); ok {
			if _, err := tx.Exec(ctx, `
				UPDATE call_alert_chain SET chain_id = $1, updated_on = now()
				 WHERE chain_id = $2 AND started_on = $3 AND status = 'running'
				   AND NOT EXISTS (SELECT 1 FROM call_alert_chain WHERE chain_id = $1)`,
				row.ChainID, legacy, row.StartedOn); err != nil {
				return fmt.Errorf("take over call alert chain: %w", err)
			}
			// Both stored already (reported before this fix): the seconds row
			// is a copy of this chain and goes.
			if _, err := tx.Exec(ctx, `
				DELETE FROM call_alert_chain WHERE chain_id = $1 AND started_on = $2 AND status = 'running'`,
				legacy, row.StartedOn); err != nil {
				return fmt.Errorf("drop copied call alert chain: %w", err)
			}
		}
		// Only a running chain takes a newer snapshot: the first end it is
		// told of is kept, and a late, older report never rolls it back.
		if _, err := tx.Exec(ctx, `
			INSERT INTO call_alert_chain (chain_id, target_type, target_id, ladder, status, end_reason,
			                              started_on, ended_on, reported_on, snapshot)
			VALUES ($1, $2, $3::uuid, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (chain_id) DO UPDATE
			   SET status = EXCLUDED.status, end_reason = EXCLUDED.end_reason, ended_on = EXCLUDED.ended_on,
			       reported_on = EXCLUDED.reported_on, snapshot = EXCLUDED.snapshot, updated_on = now()
			 WHERE call_alert_chain.status = 'running'
			   AND call_alert_chain.reported_on <= EXCLUDED.reported_on`,
			row.ChainID, row.TargetType, row.TargetID, row.Ladder, row.Status, endReason,
			row.StartedOn, row.EndedOn, row.ReportedOn, snapshot); err != nil {
			return fmt.Errorf("store call alert chain: %w", err)
		}
		// A newer chain for the same record and ladder replaces any older
		// one still running, whichever of the two was reported first.
		if _, err := tx.Exec(ctx, `
			UPDATE call_alert_chain o
			   SET status = 'replaced', end_reason = $4, updated_on = now(),
			       ended_on = (SELECT min(n.started_on) FROM call_alert_chain n
			                    WHERE n.target_type = o.target_type AND n.target_id = o.target_id
			                      AND n.ladder = o.ladder AND n.started_on > o.started_on)
			 WHERE o.target_type = $1 AND o.target_id = $2::uuid AND o.ladder = $3 AND o.status = 'running'
			   AND EXISTS (SELECT 1 FROM call_alert_chain n
			                WHERE n.target_type = o.target_type AND n.target_id = o.target_id
			                  AND n.ladder = o.ladder AND n.started_on > o.started_on)`,
			row.TargetType, row.TargetID, row.Ladder, chainReplacedReason); err != nil {
			return fmt.Errorf("mark replaced call alert chains: %w", err)
		}
		return nil
	})
}

// legacyChainID is the id an older sender gave the chain named chainID: its
// start in Unix seconds where chainID has milliseconds. ok is false for an id
// that is not in milliseconds.
func legacyChainID(chainID string) (string, bool) {
	i := strings.LastIndexByte(chainID, ':')
	if i < 0 {
		return "", false
	}
	ms, err := strconv.ParseInt(chainID[i+1:], 10, 64)
	if err != nil || ms < 1e12 {
		return "", false
	}
	return chainID[:i+1] + strconv.FormatInt(ms/1000, 10), true
}

func (r *callAlertChainRepository) List(ctx context.Context, targetType, targetID string, limit int) ([]domain.CallAlertChain, error) {
	rows, err := r.db.Query(ctx, `
		SELECT chain_id, status, COALESCE(end_reason, ''), ended_on, snapshot
		  FROM call_alert_chain
		 WHERE target_type = $1 AND target_id = $2::uuid
		 ORDER BY started_on DESC
		 LIMIT $3`, targetType, targetID, limit)
	if err != nil {
		return nil, fmt.Errorf("list call alert chains: %w", err)
	}
	defer rows.Close()
	out := []domain.CallAlertChain{}
	for rows.Next() {
		var (
			c        domain.CallAlertChain
			endedOn  *time.Time
			snapshot []byte
		)
		if err := rows.Scan(&c.ChainID, &c.Status, &c.EndReason, &endedOn, &snapshot); err != nil {
			return nil, fmt.Errorf("scan call alert chain: %w", err)
		}
		var rep domain.CallAlertChainReport
		if err := json.Unmarshal(snapshot, &rep); err != nil {
			return nil, fmt.Errorf("decode call alert chain %s: %w", c.ChainID, err)
		}
		// The columns win over the snapshot: 'replaced' is set here, not
		// reported.
		status, reason := c.Status, c.EndReason
		c.CallAlertChainReport = rep
		c.Status, c.EndReason, c.EndedAt = status, reason, endedOn
		if status != "running" {
			c.NextAt = nil
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

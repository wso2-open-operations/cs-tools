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
	"slices"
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
	// snapshot of a chain that has already ended, changes nothing but call
	// outcomes, which only move forward: a call it shows called, posted or
	// failed replaces one stored as scheduled or cancelled.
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
	// Both id forms name one chain: a report under the seconds id is stored
	// under the millisecond id, whichever form arrived first.
	row.ChainID = millisecondChainID(row.ChainID, row.StartedOn)
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		// One writer per record and ladder at a time: two processes reporting
		// two chains at once (a rolling restart) would otherwise each miss the
		// other's uncommitted row, and both would stay running.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			callAlertChainLockKey(row.TargetType, row.TargetID, row.Ladder)); err != nil {
			return fmt.Errorf("lock call alert chains: %w", err)
		}
		// A row stored under the seconds id (same prefix and second, same
		// start) before this is this chain, running or ended: it takes the
		// millisecond id rather than staying behind as a second row.
		if legacy, ok := legacyChainID(row.ChainID); ok {
			if _, err := tx.Exec(ctx, `
				UPDATE call_alert_chain SET chain_id = $1, updated_on = now()
				 WHERE chain_id = $2 AND started_on = $3
				   AND NOT EXISTS (SELECT 1 FROM call_alert_chain WHERE chain_id = $1)`,
				row.ChainID, legacy, row.StartedOn); err != nil {
				return fmt.Errorf("take over call alert chain: %w", err)
			}
			// Both stored already (reported before this fix): the seconds row
			// is a copy of this chain and goes, after its snapshot is folded
			// into the millisecond row. An end in either one is kept.
			if err := foldLegacyChainRow(ctx, tx, row.ChainID, legacy, row.StartedOn); err != nil {
				return err
			}
		}
		if err := writeChainRow(ctx, tx, row, endReason, snapshot); err != nil {
			return err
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

// storedChain is a call_alert_chain row as the upsert reads it.
type storedChain struct {
	status     string
	startedOn  time.Time
	endReason  *string
	endedOn    *time.Time
	reportedOn time.Time
	snapshot   domain.CallAlertChainReport
}

// readStoredChain locks and reads chainID's row; found is false when there is
// none.
func readStoredChain(ctx context.Context, tx pgx.Tx, chainID string) (storedChain, bool, error) {
	var (
		c   storedChain
		raw []byte
	)
	err := tx.QueryRow(ctx, `
		SELECT status, started_on, end_reason, ended_on, reported_on, snapshot
		  FROM call_alert_chain WHERE chain_id = $1 FOR UPDATE`, chainID).
		Scan(&c.status, &c.startedOn, &c.endReason, &c.endedOn, &c.reportedOn, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedChain{}, false, nil
	}
	if err != nil {
		return storedChain{}, false, fmt.Errorf("read call alert chain: %w", err)
	}
	if err := json.Unmarshal(raw, &c.snapshot); err != nil {
		return storedChain{}, false, fmt.Errorf("decode call alert chain: %w", err)
	}
	return c, true, nil
}

// writeChainRow stores row. Only a running chain takes a newer snapshot: the
// first end it is told of is kept, and a late, older report never rolls it
// back. Call outcomes only move forward, whatever the order reports arrive
// in: a call shown called, posted or failed is never shown scheduled or
// cancelled again, and an ended chain still takes the outcome of a call that
// went out while it was being stopped (its end froze it as cancelled).
func writeChainRow(ctx context.Context, tx pgx.Tx, row CallAlertChainRow, endReason *string, snapshot []byte) error {
	stored, found, err := readStoredChain(ctx, tx, row.ChainID)
	if err != nil {
		return err
	}
	switch {
	case !found:
		if _, err := tx.Exec(ctx, `
			INSERT INTO call_alert_chain (chain_id, target_type, target_id, ladder, status, end_reason,
			                              started_on, ended_on, reported_on, snapshot)
			VALUES ($1, $2, $3::uuid, $4, $5, $6, $7, $8, $9, $10)`,
			row.ChainID, row.TargetType, row.TargetID, row.Ladder, row.Status, endReason,
			row.StartedOn, row.EndedOn, row.ReportedOn, snapshot); err != nil {
			return fmt.Errorf("store call alert chain: %w", err)
		}
	case stored.status == "running" && !row.ReportedOn.Before(stored.reportedOn):
		merged, changed := mergeChainOutcomes(row.Snapshot, stored.snapshot)
		if changed {
			if snapshot, err = json.Marshal(merged); err != nil {
				return fmt.Errorf("encode call alert chain: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE call_alert_chain
			   SET status = $2, end_reason = $3, ended_on = $4, reported_on = $5, snapshot = $6, updated_on = now()
			 WHERE chain_id = $1`,
			row.ChainID, row.Status, endReason, row.EndedOn, row.ReportedOn, snapshot); err != nil {
			return fmt.Errorf("store call alert chain: %w", err)
		}
	default:
		// Ended, or newer than this report: only an outcome it lacks is taken.
		merged, changed := mergeChainOutcomes(stored.snapshot, row.Snapshot)
		if !changed {
			return nil
		}
		raw, err := json.Marshal(merged)
		if err != nil {
			return fmt.Errorf("encode call alert chain: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE call_alert_chain SET snapshot = $2, updated_on = now() WHERE chain_id = $1`,
			row.ChainID, raw); err != nil {
			return fmt.Errorf("store call alert chain outcomes: %w", err)
		}
	}
	return nil
}

// foldLegacyChainRow removes a running seconds-id copy of chainID once both
// are stored. A copy reported later than the millisecond row, which is still
// running, gives it its snapshot first, so the newest one is kept; an ended
// millisecond row keeps its end. Either way no call outcome is lost.
func foldLegacyChainRow(ctx context.Context, tx pgx.Tx, chainID, legacy string, startedOn time.Time) error {
	copyRow, found, err := readStoredChain(ctx, tx, legacy)
	if err != nil || !found || !copyRow.startedOn.Equal(startedOn) {
		return err
	}
	ms, found, err := readStoredChain(ctx, tx, chainID)
	if err != nil {
		return err
	}
	if found {
		next := ms
		// The copy wins over a running millisecond row when it ended (an end
		// is final) or was reported later; an ended millisecond row stays.
		if ms.status == "running" && (copyRow.status != "running" || copyRow.reportedOn.After(ms.reportedOn)) {
			next = copyRow
			next.snapshot, _ = mergeChainOutcomes(copyRow.snapshot, ms.snapshot)
		} else {
			next.snapshot, _ = mergeChainOutcomes(ms.snapshot, copyRow.snapshot)
		}
		raw, err := json.Marshal(next.snapshot)
		if err != nil {
			return fmt.Errorf("encode call alert chain: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE call_alert_chain
			   SET status = $2, end_reason = $3, ended_on = $4, reported_on = $5, snapshot = $6, updated_on = now()
			 WHERE chain_id = $1`,
			chainID, next.status, next.endReason, next.endedOn, next.reportedOn, raw); err != nil {
			return fmt.Errorf("keep copied call alert chain: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM call_alert_chain WHERE chain_id = $1`, legacy); err != nil {
		return fmt.Errorf("drop copied call alert chain: %w", err)
	}
	return nil
}

// definiteOutcome is a call that went out, or was tried and failed.
func definiteOutcome(o string) bool {
	return o == "called" || o == "posted" || o == "failed"
}

// mergeChainOutcomes returns into with each call that is scheduled or
// cancelled there and definite in from given from's outcome. Calls are
// matched by level, attempt, time and name, and among calls alike in all
// four (two people with one display name) by their order in the level, which
// the sender keeps from its plan. into is not modified.
func mergeChainOutcomes(into, from domain.CallAlertChainReport) (domain.CallAlertChainReport, bool) {
	type key struct {
		level, name string
		attempt     int
		at          int64
		nth         int
	}
	keyer := func() func(level string, c domain.CallAlertChainCall) key {
		seen := map[key]int{}
		return func(level string, c domain.CallAlertChainCall) key {
			k := key{level, c.Name, c.Attempt, c.At.UnixNano(), 0}
			n := seen[k]
			seen[k] = n + 1
			k.nth = n
			return k
		}
	}
	definite := map[key]string{}
	keyOf := keyer()
	for _, l := range from.Levels {
		for _, c := range l.Calls {
			if k := keyOf(l.Level, c); definiteOutcome(c.Outcome) {
				definite[k] = c.Outcome
			}
		}
	}
	if len(definite) == 0 {
		return into, false
	}
	out := into
	out.Levels = make([]domain.CallAlertChainLevel, len(into.Levels))
	changed := false
	keyOf = keyer()
	for i, l := range into.Levels {
		l.Calls = slices.Clone(l.Calls)
		for j, c := range l.Calls {
			k := keyOf(l.Level, c)
			if definiteOutcome(c.Outcome) {
				continue
			}
			if o, ok := definite[k]; ok {
				l.Calls[j].Outcome = o
				changed = true
			}
		}
		out.Levels[i] = l
	}
	return out, changed
}

// millisecondChainID is chainID with its start in Unix milliseconds when it
// names the chain by its start in Unix seconds (an older sender), else
// chainID unchanged.
func millisecondChainID(chainID string, startedOn time.Time) string {
	i := strings.LastIndexByte(chainID, ':')
	if i < 0 || chainID[i+1:] != strconv.FormatInt(startedOn.Unix(), 10) {
		return chainID
	}
	return chainID[:i+1] + strconv.FormatInt(startedOn.UnixMilli(), 10)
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

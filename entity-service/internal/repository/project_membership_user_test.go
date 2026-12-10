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
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// userQuerier fakes the user lookups upsertMembershipUser runs, in its
// resolution order: by sf_id, by the account_contact link, by email, by
// user_name; then the new-address collision check. It records the UPDATE so a
// test can read the reactivation flag.
type userQuerier struct {
	bySfID     bool   // the sf_id lookup finds the user
	byLink     bool   // the account_contact link finds the user
	byEmail    bool   // the email lookup finds the user
	byUserName bool   // the user_name lookup finds a row
	userSf     string // that user's stored sf_id
	userEmail  string // that user's stored email, "" = the contact's own
	heldBy     string // another user id already holding the new address
	execs      []recordedExec
}

// userRow is one found user: id, user_name, email, sf_id.
type userRow struct{ id, name, email, sf string }

func (r userRow) Scan(dest ...any) error {
	if r.id == "" {
		return pgx.ErrNoRows
	}
	*dest[0].(*string), *dest[1].(*string), *dest[2].(*string), *dest[3].(*string) = r.id, r.name, r.email, r.sf
	if len(dest) > 4 {
		*dest[4].(*int64) = 1
	}
	return nil
}

// idRow answers the collision check's single id column.
type idRow string

func (r idRow) Scan(dest ...any) error {
	if r == "" {
		return pgx.ErrNoRows
	}
	*dest[0].(*string) = string(r)
	return nil
}

// textRow answers a single text column.
type textRow string

func (r textRow) Scan(dest ...any) error { *dest[0].(*string) = string(r); return nil }

func (q *userQuerier) found() userRow {
	email := q.userEmail
	if email == "" {
		email = "jane@acme.com"
	}
	return userRow{id: "user-1", name: "jane@acme.com", email: email, sf: q.userSf}
}

func (q *userQuerier) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	switch {
	case strings.Contains(sql, `WHERE sf_id = $1`):
		if q.bySfID {
			return q.found()
		}
	case strings.Contains(sql, `WHERE LOWER(user_name) = $1`):
		if q.byUserName {
			return q.found()
		}
	case strings.Contains(sql, `user_type::text`):
		return textRow("EXTERNAL")
	case strings.Contains(sql, `id <> $2`):
		return idRow(q.heldBy)
	}
	return userRow{}
}

func (q *userQuerier) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	q.execs = append(q.execs, recordedExec{sql: sql, args: args})
	return pgconn.CommandTag{}, nil
}

func (q *userQuerier) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	if strings.Contains(sql, `FROM account_contact ac`) {
		if q.byLink {
			return &userRows{rows: []userRow{q.found()}}, nil
		}
		return &userRows{}, nil
	}
	if q.byEmail {
		return &userRows{rows: []userRow{q.found()}}, nil
	}
	return &userRows{}, nil
}

// userRows is the smallest pgx.Rows that can hand back the email matches.
type userRows struct {
	rows []userRow
	i    int
}

func (r *userRows) Next() bool                                   { r.i++; return r.i <= len(r.rows) }
func (r *userRows) Scan(dest ...any) error                       { return r.rows[r.i-1].Scan(dest...) }
func (r *userRows) Close()                                       {}
func (r *userRows) Err() error                                   { return nil }
func (r *userRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *userRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *userRows) Values() ([]any, error)                       { return nil, errors.New("unused") }
func (r *userRows) RawValues() [][]byte                          { return nil }
func (r *userRows) Conn() *pgx.Conn                              { return nil }
func (r *userRows) TypeMap() *pgtype.Map                         { return nil }

// TestUpsertMembershipUserReactivatesOnlyAReplacedContact pins the rule: an
// existing user is set active only when matched by email with a different,
// non-empty sf_id (the person's contact was replaced) and the membership is
// live. The same contact, or a DEACTIVATED membership, never reactivates.
func TestUpsertMembershipUserReactivatesOnlyAReplacedContact(t *testing.T) {
	cases := map[string]struct {
		q    *userQuerier
		st   string
		want bool
	}{
		"replaced contact, re-invited":  {&userQuerier{byEmail: true, userSf: "003OLD"}, domain.MembershipStateReInvited, true},
		"replaced contact, no state":    {&userQuerier{byEmail: true, userSf: "003OLD"}, "", true},
		"replaced contact, deactivated": {&userQuerier{byEmail: true, userSf: "003OLD"}, domain.MembershipStateDeactivated, false},
		"same contact by sf_id":         {&userQuerier{bySfID: true, userSf: "003NEW"}, domain.MembershipStateRegistered, false},
		"email match without sf_id":     {&userQuerier{byEmail: true}, domain.MembershipStateInvited, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			in := domain.SalesforceMembershipUpsert{ContactSfID: "003NEW", ContactEmail: "jane@acme.com", State: tc.st}
			if got, err := upsertMembershipUser(context.Background(), tc.q, in, "test"); err != nil || got.Created {
				t.Fatalf("err = %v, created = %v", err, got.Created)
			}
			var got *bool
			for _, e := range tc.q.execs {
				if strings.Contains(e.sql, `UPDATE "user"`) {
					b := e.args[8].(bool)
					got = &b
				}
			}
			if got == nil || *got != tc.want {
				t.Fatalf("reactivate = %v, want %v", got, tc.want)
			}
		})
	}
}

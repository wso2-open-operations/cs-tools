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
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// InternalMembershipRepository adds people to projects that have no
// Salesforce record (sf_id starts with domain.InternalSfIDPrefix).
type InternalMembershipRepository interface {
	// IsInternalProject reports whether the project has no Salesforce record.
	// A NotFoundError when the project does not exist.
	IsInternalProject(ctx context.Context, projectID string) (bool, error)
	// AddInternalMember makes an existing, active internal user a REGISTERED
	// contact of the project, with the given project groups. Only a user whose
	// user_type is INTERNAL qualifies; anyone else is a ValidationError. It
	// writes no Salesforce data and changes nothing on the user itself.
	AddInternalMember(ctx context.Context, projectID, email string, groups []string, createdBy string) (domain.InternalMember, error)
}

type internalMembershipRepo struct {
	db *Scoped
}

// NewInternalMembershipRepository constructs an InternalMembershipRepository.
func NewInternalMembershipRepository(db *Scoped) InternalMembershipRepository {
	return &internalMembershipRepo{db: db}
}

func (r *internalMembershipRepo) IsInternalProject(ctx context.Context, projectID string) (bool, error) {
	var internal bool
	err := r.db.QueryRow(WithSystemIdentity(ctx),
		`SELECT starts_with(COALESCE(sf_id, ''), $2) FROM project WHERE id = $1::uuid`,
		projectID, domain.InternalSfIDPrefix).Scan(&internal)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, &apierror.NotFoundError{Msg: "project not found"}
	}
	if err != nil {
		return false, fmt.Errorf("internal membership: read project: %w", err)
	}
	return internal, nil
}

func (r *internalMembershipRepo) AddInternalMember(ctx context.Context, projectID, email string, groups []string, createdBy string) (domain.InternalMember, error) {
	var out domain.InternalMember
	err := r.db.InTx(WithSystemIdentity(ctx), func(tx pgx.Tx) error {
		if err := lockMembershipWriteKey(ctx, tx, projectID, email); err != nil {
			return err
		}
		target, err := resolveWriteTarget(ctx, tx, projectID)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(target.ProjectSfID, domain.InternalSfIDPrefix) {
			return &apierror.ValidationError{Msg: "this project is linked to Salesforce"}
		}

		// user_type is derived from roles by the database (migration 0011).
		var userID, userName string
		err = tx.QueryRow(ctx, `
			SELECT id, user_name FROM "user"
			WHERE LOWER(email) = $1 AND user_type = 'INTERNAL' AND is_active IS NOT FALSE
			ORDER BY created_on LIMIT 1`, strings.ToLower(email)).Scan(&userID, &userName)
		if errors.Is(err, pgx.ErrNoRows) {
			return &apierror.ValidationError{Msg: "only internal users can be added to an internal project"}
		}
		if err != nil {
			return fmt.Errorf("internal membership: resolve user: %w", err)
		}

		existing, err := membershipByEmail(ctx, tx, projectID, email)
		if err != nil {
			return err
		}
		if existing != nil && !strings.EqualFold(existing.State, domain.MembershipStateDeactivated) {
			return &apierror.ConflictError{Msg: "this address is already a contact on the project; change their roles instead"}
		}

		// project_contact needs an account_contact row, so one is made without a Salesforce id.
		accountContactID, _, err := upsertAccountContact(ctx, tx, "", target.AccountID, userID, userName, nil, createdBy, "")
		if err != nil {
			return err
		}
		in := domain.SalesforceMembershipUpsert{Email: email, State: domain.MembershipStateRegistered}
		projectContactID, _, _, err := upsertProjectContact(ctx, tx, in, projectID, accountContactID, createdBy)
		if err != nil {
			return err
		}
		if err := syncProjectGroups(ctx, tx, projectContactID, groups, createdBy); err != nil {
			return err
		}
		out = domain.InternalMember{ProjectID: projectID, ProjectContactID: projectContactID, UserID: userID}
		return nil
	})
	return out, err
}

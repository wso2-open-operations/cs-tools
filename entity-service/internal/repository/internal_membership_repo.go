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
// Salesforce record (its account is_internal).
type InternalMembershipRepository interface {
	// IsInternalProject reports whether the project and its account have no Salesforce record.
	// A NotFoundError when the project does not exist.
	IsInternalProject(ctx context.Context, projectID string) (bool, error)
	// IsProjectAdmin reports whether the person (matched on email, ignoring case) has a live
	// membership of the project in a group that carries the ADMIN project role.
	IsProjectAdmin(ctx context.Context, projectID, email string) (bool, error)
	// AllowedInvitationDomains returns the email domains that may be invited
	// to such a project, lower case, from metadata.
	AllowedInvitationDomains(ctx context.Context) ([]string, error)
	// InviteInternalMember stores the person as an INVITED contact of the
	// project (RE-INVITED after a deactivation) with the given project groups,
	// and marks their user internal. It writes no Salesforce data.
	InviteInternalMember(ctx context.Context, in domain.InternalInvite) (domain.InternalMember, error)
	// SetInternalMemberGroups replaces the project groups of an existing
	// contact. A NotFoundError when the address is not a contact of the project.
	SetInternalMemberGroups(ctx context.Context, projectID, email string, groups []string, actor string) (domain.InternalMember, error)
	// DeactivateInternalMember marks an existing contact DEACTIVATED, keeping
	// their groups. A NotFoundError when the address is not a contact.
	DeactivateInternalMember(ctx context.Context, projectID, email, actor string) (domain.InternalMember, error)
	// SetInternalMemberGroupsByID and DeactivateInternalMemberByID are the
	// two above for a caller that names the contact row (project_contact.id)
	// instead of an address. They lock, read and update exactly that row, so a
	// project holding the same address on more than one row is never ambiguous.
	// A NotFoundError when the id is unknown or belongs to another project.
	SetInternalMemberGroupsByID(ctx context.Context, projectID, projectContactID string, groups []string, actor string) (domain.InternalMember, error)
	DeactivateInternalMemberByID(ctx context.Context, projectID, projectContactID, actor string) (domain.InternalMember, error)
}

type internalMembershipRepo struct {
	db *Scoped
}

// NewInternalMembershipRepository constructs an InternalMembershipRepository.
func NewInternalMembershipRepository(db *Scoped) InternalMembershipRepository {
	return &internalMembershipRepo{db: db}
}

// isLocalOnlyTarget reports whether the project and its account have no
// Salesforce record, the only kind these writes may touch. An internal account
// whose project carries a Salesforce id is refused, so a local-only write can
// never land on a project Salesforce also knows about.
func isLocalOnlyTarget(t domain.MembershipWriteTarget) bool {
	return t.AccountIsInternal && t.ProjectSfID == "" && t.AccountSfID == ""
}

func (r *internalMembershipRepo) IsInternalProject(ctx context.Context, projectID string) (bool, error) {
	var internal bool
	err := r.db.QueryRow(WithSystemIdentity(ctx),
		`SELECT COALESCE(a.is_internal, FALSE)
		   AND NULLIF(BTRIM(p.sf_id), '') IS NULL
		   AND NULLIF(BTRIM(a.sf_id), '') IS NULL
		 FROM project p LEFT JOIN account a ON a.id = p.account_id WHERE p.id = $1::uuid`,
		projectID).Scan(&internal)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, &apierror.NotFoundError{Msg: "project not found"}
	}
	if err != nil {
		return false, fmt.Errorf("internal membership: read project: %w", err)
	}
	return internal, nil
}

func (r *internalMembershipRepo) IsProjectAdmin(ctx context.Context, projectID, email string) (bool, error) {
	var admin bool
	err := r.db.QueryRow(WithSystemIdentity(ctx), `
		SELECT EXISTS (
			SELECT 1
			FROM project_contact pc
			JOIN account_contact ac ON ac.id = pc.account_contact_id
			JOIN "user" u ON u.id = ac.user_id
			JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
			JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
			JOIN project_role pr ON pr.id = pgr.project_role_id
			WHERE pc.project_id = $1::uuid
			  AND LOWER(u.email) = LOWER($2)
			  AND COALESCE(u.is_active, TRUE)
			  AND pr.role = 'ADMIN'::project_role_enum
			  AND pc.state IN ('REGISTERED'::project_contact_state_enum))`,
		projectID, email).Scan(&admin)
	if err != nil {
		return false, fmt.Errorf("internal membership: read project admin: %w", err)
	}
	return admin, nil
}

func (r *internalMembershipRepo) AllowedInvitationDomains(ctx context.Context) ([]string, error) {
	var value string
	err := r.db.QueryRow(WithSystemIdentity(ctx),
		`SELECT value FROM metadata WHERE key = $1`, domain.MetadataInternalInvitationDomains).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("internal membership: read allowed domains: %w", err)
	}
	var out []string
	for _, d := range strings.Split(value, ",") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

func (r *internalMembershipRepo) InviteInternalMember(ctx context.Context, in domain.InternalInvite) (domain.InternalMember, error) {
	var out domain.InternalMember
	err := r.db.InTx(WithSystemIdentity(ctx), func(tx pgx.Tx) error {
		if err := lockMembershipWriteKey(ctx, tx, in.ProjectID, in.Email); err != nil {
			return err
		}
		target, err := resolveWriteTarget(ctx, tx, in.ProjectID)
		if err != nil {
			return err
		}
		if !isLocalOnlyTarget(target) {
			return &apierror.ValidationError{Msg: "this project is linked to Salesforce"}
		}

		// An internal person already has an account, so they are added as
		// REGISTERED at once: there is no invitation to accept.
		state := domain.MembershipStateRegistered
		existing, err := membershipByEmail(ctx, tx, in.ProjectID, in.Email)
		if err != nil {
			return err
		}
		if existing != nil {
			if !strings.EqualFold(existing.State, domain.MembershipStateDeactivated) {
				return &apierror.ConflictError{Msg: "this address is already a contact on the project; change their roles instead"}
			}
		}

		userID, userName, err := internalInviteUser(ctx, tx, in, state)
		if err != nil {
			return err
		}
		// A contact already on the address must be this user's, or a later removal
		// or role change by address would act on the other row.
		if existing != nil && existing.UserID != userID {
			return &apierror.ConflictError{Msg: "this address is already a contact on the project under another user"}
		}
		if err := syncGlobalRoles(ctx, tx, userID, []string{domain.InternalRoleName}, nil, in.Actor); err != nil {
			return err
		}
		// A user switched off on purpose (an offboarded employee, say) is not
		// brought back by adding them to a project: that goes through user management.
		var userInactive bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE(is_active, TRUE) = FALSE FROM "user" WHERE id = $1`, userID).Scan(&userInactive); err != nil {
			return fmt.Errorf("invite internal member: read user status: %w", err)
		}
		if userInactive {
			return &apierror.ValidationError{Msg: "this user's account is deactivated; reactivate it before adding them to a project"}
		}

		// project_contact needs an account_contact row, so one is made without a Salesforce id.
		accountContactID, _, err := upsertAccountContact(ctx, tx, "", target.AccountID, userID, userName, nil, in.Actor, "")
		if err != nil {
			return err
		}
		projectContactID, _, _, err := upsertProjectContact(ctx, tx,
			domain.SalesforceMembershipUpsert{Email: in.Email, State: state}, in.ProjectID, accountContactID, in.Actor)
		if err != nil {
			return err
		}
		if err := syncProjectGroups(ctx, tx, projectContactID, in.Groups, false, in.Actor); err != nil {
			return err
		}
		out = domain.InternalMember{ProjectID: in.ProjectID, ProjectContactID: projectContactID, UserID: userID, State: state}
		// The name the email greets them by is the stored one, not the typed
		// one: an existing user keeps their real name (see internalInviteUser).
		if err := tx.QueryRow(ctx, `SELECT COALESCE(first_name, ''), COALESCE(last_name, '') FROM "user" WHERE id = $1`,
			userID).Scan(&out.FirstName, &out.LastName); err != nil {
			return fmt.Errorf("invite internal member: read user name: %w", err)
		}
		return tx.QueryRow(ctx, `SELECT COALESCE(name, ''), COALESCE(key, '') FROM project WHERE id = $1::uuid`,
			in.ProjectID).Scan(&out.ProjectName, &out.ProjectKey)
	})
	return out, err
}

func (r *internalMembershipRepo) SetInternalMemberGroups(ctx context.Context, projectID, email string, groups []string, actor string) (domain.InternalMember, error) {
	return r.changeMember(ctx, projectID, "", email, setGroupsChange(ctx, groups, actor))
}

func (r *internalMembershipRepo) SetInternalMemberGroupsByID(ctx context.Context, projectID, projectContactID string, groups []string, actor string) (domain.InternalMember, error) {
	return r.changeMember(ctx, projectID, projectContactID, "", setGroupsChange(ctx, groups, actor))
}

func (r *internalMembershipRepo) DeactivateInternalMember(ctx context.Context, projectID, email, actor string) (domain.InternalMember, error) {
	return r.changeMember(ctx, projectID, "", email, deactivateChange(ctx, actor))
}

func (r *internalMembershipRepo) DeactivateInternalMemberByID(ctx context.Context, projectID, projectContactID, actor string) (domain.InternalMember, error) {
	return r.changeMember(ctx, projectID, projectContactID, "", deactivateChange(ctx, actor))
}

func setGroupsChange(ctx context.Context, groups []string, actor string) func(tx pgx.Tx, m *domain.InternalMember) error {
	return func(tx pgx.Tx, m *domain.InternalMember) error {
		return syncProjectGroups(ctx, tx, m.ProjectContactID, groups, false, actor)
	}
}

func deactivateChange(ctx context.Context, actor string) func(tx pgx.Tx, m *domain.InternalMember) error {
	return func(tx pgx.Tx, m *domain.InternalMember) error {
		m.State = domain.MembershipStateDeactivated
		_, err := tx.Exec(ctx, `UPDATE project_contact SET state = $2::project_contact_state_enum, updated_on = NOW(), updated_by = $3 WHERE id = $1`,
			m.ProjectContactID, m.State, actor)
		return err
	}
}

// changeMember runs change on an existing contact of an internal project.
// Admin on an internal project is the project's Admin group alone: no
// account-level customer_admin is granted or revoked, because that role has no
// project column and would make the person an admin of every project.
//
// A non-empty projectContactID names the row itself and email is ignored: the
// row's address is read once only to learn the (project, address) write-lock
// key, and the row is then read again under that lock by id, so the change is
// made to exactly the named row. Otherwise the row is the one held by email.
func (r *internalMembershipRepo) changeMember(ctx context.Context, projectID, projectContactID, email string, change func(tx pgx.Tx, m *domain.InternalMember) error) (domain.InternalMember, error) {
	var out domain.InternalMember
	err := r.db.InTx(WithSystemIdentity(ctx), func(tx pgx.Tx) error {
		if projectContactID != "" {
			var rowEmail string
			err := tx.QueryRow(ctx, `SELECT LOWER(email) FROM project_contact WHERE id = $1::uuid AND project_id = $2::uuid`,
				projectContactID, projectID).Scan(&rowEmail)
			if errors.Is(err, pgx.ErrNoRows) {
				return &apierror.NotFoundError{Msg: msgContactNotOnProject}
			}
			if err != nil {
				return fmt.Errorf("internal membership: resolve membership row: %w", err)
			}
			email = rowEmail
		}
		if err := lockMembershipWriteKey(ctx, tx, projectID, email); err != nil {
			return err
		}
		target, err := resolveWriteTarget(ctx, tx, projectID)
		if err != nil {
			return err
		}
		if !isLocalOnlyTarget(target) {
			return &apierror.ValidationError{Msg: "this project is linked to Salesforce"}
		}
		var row *domain.ProjectMembershipRow
		if projectContactID != "" {
			row, err = membershipByID(ctx, tx, projectID, projectContactID)
		} else {
			row, err = membershipByEmail(ctx, tx, projectID, email)
		}
		if err != nil {
			return err
		}
		if row == nil {
			return &apierror.NotFoundError{Msg: "contact not found on this project"}
		}
		out = domain.InternalMember{ProjectID: projectID, ProjectContactID: row.ProjectContactID, UserID: row.UserID, Email: strings.ToLower(strings.TrimSpace(row.Email)), State: row.State}
		return change(tx, &out)
	})
	return out, err
}

// internalInviteUser returns the user an internal invitation is for. The user
// whose user_name (the unique login, which is the address) is the address wins;
// only when there is none is a user found by email, because several rows can
// share an email. Either way an existing user is left exactly as it is, so an
// admin's typed name never replaces a real one, and an integration user cannot
// be invited. A user is created, with the typed name, only when neither matches.
func internalInviteUser(ctx context.Context, tx pgx.Tx, in domain.InternalInvite, state string) (id, userName string, err error) {
	rows, err := tx.Query(ctx, `SELECT id, user_name, COALESCE(is_system_user, FALSE), LOWER(user_name) = LOWER($1)
		FROM "user" WHERE LOWER(user_name) = LOWER($1) OR LOWER(email) = LOWER($1)`, in.Email)
	if err != nil {
		return "", "", fmt.Errorf("invite internal member: find user: %w", err)
	}
	type found struct {
		id, userName string
		system       bool
	}
	var byLogin, byEmail []found
	for rows.Next() {
		var f found
		var login bool
		if err := rows.Scan(&f.id, &f.userName, &f.system, &login); err != nil {
			rows.Close()
			return "", "", fmt.Errorf("invite internal member: scan user: %w", err)
		}
		if login {
			byLogin = append(byLogin, f)
		} else {
			byEmail = append(byEmail, f)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", "", fmt.Errorf("invite internal member: iterate users: %w", err)
	}
	matches := byLogin
	if len(matches) == 0 {
		matches = byEmail
	}
	switch {
	case len(matches) > 1:
		return "", "", &apierror.ConflictError{Msg: "more than one user matches this address"}
	case len(matches) == 1 && matches[0].system:
		return "", "", &apierror.ValidationError{Msg: "an integration user cannot be invited to a project"}
	case len(matches) == 1:
		return matches[0].id, matches[0].userName, nil
	}
	user, err := upsertMembershipUser(ctx, tx, domain.SalesforceMembershipUpsert{
		ContactEmail: in.Email, ContactFirstName: in.FirstName, ContactLastName: in.LastName, State: state,
	}, in.Actor)
	if err != nil {
		return "", "", err
	}
	return user.ID, user.UserName, nil
}

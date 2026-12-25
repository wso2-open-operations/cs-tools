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

package handler

import (
	"context"
	"log/slog"
	"net/mail"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
)

// maxApproverEmails is how many approver addresses are looked up; with
// maxExtraRecipients added it must stay within entity-service's
// MaxApprovalNotifyRecipients (70), so nothing is dropped silently there.
const maxApproverEmails = 50

// approverRoleReader is the one SCIM call the approver lookup needs.
type approverRoleReader interface {
	GetRole(ctx context.Context, roleID string) ([]scim.RoleMember, error)
}

// ApproverEmailResolver lists who should be emailed when something needs
// approval: every member of the configured approver role(s), read from the
// identity provider the same way GET /users/time-card-approvers reads its
// approvers. It is best effort by design: a request for approval must still be
// created when the lookup fails or nothing is configured, so every failure
// becomes an empty list and a log line, never an error to the caller.
type ApproverEmailResolver struct {
	scim    approverRoleReader
	roleIDs []string
}

// NewApproverEmailResolver creates a resolver reading membership of roleIDs
// (see RoleIDsForKey). With no role IDs it always resolves to nobody.
func NewApproverEmailResolver(scim approverRoleReader, roleIDs []string) *ApproverEmailResolver {
	return &ApproverEmailResolver{scim: scim, roleIDs: roleIDs}
}

// Resolve returns the approvers' email addresses, de-duplicated and without
// requesterEmail (nobody is asked to approve their own request). A nil resolver,
// no configured role ID, or a failed lookup yields nil.
func (r *ApproverEmailResolver) Resolve(ctx context.Context, requesterEmail string) []string {
	if r == nil || r.scim == nil || len(r.roleIDs) == 0 {
		return nil
	}
	requester := strings.ToLower(strings.TrimSpace(requesterEmail))
	seen := make(map[string]struct{})
	// Company-domain addresses fill the cap first; any other well-formed address
	// (the notification service may accept more domains than these two) takes the
	// places left, so it can never push a company approver out.
	var emails, others []string
	// Counts only, never addresses: they say where an empty list came from.
	var roleMembers, noEmail, malformed, requesterSkipped int
	for _, roleID := range r.roleIDs {
		members, err := r.scim.GetRole(ctx, roleID)
		if err != nil {
			// The error is not logged raw: a SCIM failure body can echo an email.
			slog.WarnContext(ctx, "approver email lookup failed; the approval request goes out without notification recipients", "roleID", roleID, "cause", scimFailureCause(err))
			continue
		}
		for _, m := range members {
			roleMembers++
			email := strings.TrimSpace(m.Email)
			if email == "" {
				noEmail++
				continue
			}
			if _, err := mail.ParseAddress(email); err != nil {
				malformed++
				continue
			}
			key := strings.ToLower(email)
			if key == requester {
				requesterSkipped++
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			if hasCompanyDomain(key) {
				emails = append(emails, email)
				if len(emails) == maxApproverEmails {
					return emails
				}
			} else {
				others = append(others, email)
			}
		}
	}
	if room := maxApproverEmails - len(emails); len(others) > room {
		others = others[:room]
	}
	out := append(emails, others...)
	if len(out) == 0 {
		slog.WarnContext(ctx, "no approver email resolved; nobody will be emailed about the approval request",
			"roleCount", len(r.roleIDs), "roleMembers", roleMembers, "withoutEmail", noEmail, "malformed", malformed, "requesterSkipped", requesterSkipped)
	}
	return out
}

// hasCompanyDomain reports whether a lower-cased address is in one of the
// domains approval emails are sent to.
func hasCompanyDomain(lower string) bool {
	for _, d := range companyEmailDomains {
		if strings.HasSuffix(lower, d) {
			return true
		}
	}
	return false
}

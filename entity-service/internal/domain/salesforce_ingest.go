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

package domain

import "time"

const (
	SalesforceEventCreated   = "CREATED"
	SalesforceEventUpdated   = "UPDATED"
	SalesforceEventDeleted   = "DELETED"
	SalesforceEventRestored  = "RESTORED"
	SalesforceEventUndefined = "UNDEFINED"
	SalesforceEntityAccount  = "Account"
	// SalesforceEntityProjectContact is the Project_Contact__c custom object
	// (a contact's membership of a project). SalesforceEntityProjectContactAlt
	// is accepted too in case the publisher drops the __c suffix.
	SalesforceEntityProjectContact    = "Project_Contact__c"
	SalesforceEntityProjectContactAlt = "Project_Contact"
	SalesforceEntityContact           = "Contact"
	SalesforceEntityOpportunity       = "Opportunity"
	SalesforceEntityProject           = "Project__c"
	SalesforceSyncActor               = "salesforce-sync"
	// InternalSfIDPrefix starts the key of an internal membership (see
	// InternalMembershipKey). Accounts and projects made in the CSM portal have
	// no sf_id; account.is_internal is how the code tells them apart.
	InternalSfIDPrefix = "CSM_INTERNAL-"

	// MetadataInternalInvitationDomains is the metadata key holding the
	// comma-separated email domains that may be invited to such a project.
	MetadataInternalInvitationDomains = "internal_invitation_allowed_domains"

	// InternalRoleName is the role that makes a user internal.
	InternalRoleName = "internal"
	// SystemActor is created_by/updated_by for a "user" row created on a
	// caller's own behalf by the system rather than by a deliberate actor --
	// see CreateUserRequest.SystemProvisioned.
	SystemActor = "SYSTEM"
	// PortalMembershipWriteActor is created_by/updated_by for a membership
	// written by a portal rather than by the Salesforce ingest, so the two
	// origins stay distinguishable in the audit columns even though they
	// share the same write path.
	PortalMembershipWriteActor = "portal-membership-write"
	// PortalMembershipWriteEventType is the onboarding_step.event_type a
	// portal write records. It is deliberately not one of the Salesforce
	// event types: the step's duplicate guard only ever special-cases
	// DELETED, and this value makes a portal-originated write visible in the
	// ledger for what it is.
	PortalMembershipWriteEventType = "PORTAL_WRITE"
	// SLAEngineActor is created_by/updated_by for every "sla" row this
	// service's own in-process SLA engine writes (tagged source='CSM',
	// migration 0134's own original intent -- see
	// repository.SLAEngineRepository's own doc comment for why this must
	// never be 'SERVICENOW', the tag a real, independent external sync job
	// uses for its own rows) -- distinguishes its own rows in the audit
	// columns regardless of source value. See
	// internal/service/sla_policy_resolver.go.
	SLAEngineActor = "sla-engine"
	// ProductVulnerabilitySyncActor is created_by/updated_by for every
	// product_vulnerability row the full-replace sync writes.
	ProductVulnerabilitySyncActor = "product-vulnerability-sync"
)

// SalesforceEntityLinkedOpportunity is the Linked_Opportunity__c custom
// object (a project's link to an opportunity). The Alt spelling is accepted
// defensively, as SalesforceEntityProjectContactAlt is.
const (
	SalesforceEntityLinkedOpportunity    = "Linked_Opportunity__c"
	SalesforceEntityLinkedOpportunityAlt = "Linked_Opportunity"
)

// SalesforceEventRequest is the ASB envelope POSTed to /salesforce/events.
type SalesforceEventRequest struct {
	EventType   string `json:"eventType"`
	Entity      string `json:"entity"`
	ReferenceID string `json:"referenceId"`
}

// SalesforceAccountUpsert is the mapped Salesforce Account written to account.
// Every field is a column Salesforce owns; the CSM-only columns (cre/sre
// team, support tier and timezone, suspension state, AI flags, drive
// location, and number once set) have no field here and are never written.
type SalesforceAccountUpsert struct {
	SfID              string
	Name              string
	Number            string
	Industry          *string
	Region            *string
	GlobalPod         *string
	Phone             *string
	KeepExistingPhone bool
	SalesRegion       *string
	SubRegion         *string
	LifeCycle         *string
	NAICSIndustry     *string
	SubIndustry       *string
	Classification    *string
	TechnicalOwnerID  *string
	Street            *string
	City              *string
	StateProvince     *string
	PostalCode        *string
	Country           *string
	AccountManagerID  *string
	ActivationDate    *time.Time
	LostDate          *time.Time
	LostReason        *string
	// PrimaryPartnerSfID is the Salesforce Account Id of the primary partner
	// (primaryPartnerAccountId), nil when there is none.
	PrimaryPartnerSfID *string

	// The fields below are plain assignments in the upsert: nil clears the
	// column. For the three person references, nil is written only when
	// Salesforce sent no email; when an email was sent but no user could be
	// resolved, the matching Keep flag is set and the stored value stays.
	CustomerSuccessManagerID  *string
	SecondaryTechnicalOwnerID *string
	RenewalAccountManagerID   *string
	// KeepCustomerSuccessManager, KeepSecondaryTechnicalOwner and
	// KeepRenewalAccountManager keep the stored column instead of writing the
	// (nil) id above.
	KeepCustomerSuccessManager  bool
	KeepSecondaryTechnicalOwner bool
	KeepRenewalAccountManager   bool
	AccountVertical             *string
	LostReasonCategory          *string
	DeactivationDate            *time.Time
	// ArrToday is the account's current ARR in USD (Account.ARR_TODAY__c as
	// converted by Salesforce, Sales Entity `arrTodayInUsd`); nil clears it.
	ArrToday *float64
}

// SalesforceIngestStatus is salesforce_ingest_state.status: the outcome of the
// last ingest of one Salesforce record. There is no SKIPPED — a duplicate
// event is not written to the ledger at all.
type SalesforceIngestStatus string

const (
	SalesforceIngestSucceeded SalesforceIngestStatus = "SUCCEEDED"
	SalesforceIngestFailed    SalesforceIngestStatus = "FAILED"
)

// SalesforceIngestEntityAccount is the salesforce_ingest_state.entity value
// of the Account family. Each family that records into the ledger adds its
// own constant here, named after the CSM table it writes.
const SalesforceIngestEntityAccount = "account"

// SalesforceIngestEntityOpportunity is the salesforce_ingest_state.entity
// value of the Opportunity family (table sf_opportunity).
const SalesforceIngestEntityOpportunity = "opportunity"

// SalesforceIngestEntityContact is the salesforce_ingest_state.entity value
// of the Contact writer, which owns the "user" and account_contact rows of a
// Salesforce Contact (two tables, so the ledger names the Salesforce concept).
const SalesforceIngestEntityContact = "contact"

// SalesforceIngestEntityProject is the salesforce_ingest_state.entity value
// of the Project family (table project).
const SalesforceIngestEntityProject = "project"

// SalesforceIngestEntityLinkedOpportunity is the salesforce_ingest_state.entity
// value of the Linked_Opportunity__c family (table sf_opportunity_link).
const SalesforceIngestEntityLinkedOpportunity = "linked_opportunity"

// SalesforceIngestState is one row of salesforce_ingest_state — see migration
// 0170 for the column semantics. It is the ledger the duplicate guard reads
// for every ingested object other than a membership (those use
// OnboardingStep), and the failure record the delayed-retry job re-runs.
type SalesforceIngestState struct {
	Entity          string                 `json:"entity"`
	SfID            string                 `json:"sfId"`
	EventModifiedOn time.Time              `json:"eventModifiedOn"`
	EventType       string                 `json:"eventType"`
	Status          SalesforceIngestStatus `json:"status"`
	LastError       *string                `json:"lastError"`
	AttemptCount    int                    `json:"attemptCount"`
	CreatedOn       time.Time              `json:"createdOn"`
	UpdatedOn       time.Time              `json:"updatedOn"`
	RetryCount      int                    `json:"-"` // the delayed-retry job's re-runs only (its cap)
}

// UpsertSalesforceIngestStateRequest is what an ingest writes to the ledger
// after (or alongside, in the same transaction) its row write. Repeating it
// for the same (entity, sfId) updates the row; attemptCount counts consecutive
// failures (it restarts at 1 on a success or the first failure after one).
type UpsertSalesforceIngestStateRequest struct {
	Entity          string
	SfID            string
	EventModifiedOn time.Time
	EventType       string
	Status          SalesforceIngestStatus
	// LastError is the failure text for a FAILED write; nil for SUCCEEDED.
	LastError *string
}

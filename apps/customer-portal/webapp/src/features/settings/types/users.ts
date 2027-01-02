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


// Response type for user details.
export type UserDetails = {
  id: string;
  email: string;
  lastName: string;
  firstName: string;
  timeZone: string;
  avatar?: string | null;
  roles?: string[];
  lastPasswordUpdateTime?: string;
  // True for an account owner outside the staff groups: they read the projects of
  // the accounts they own and change nothing there (their contact projects stay
  // writable as a customer).
  isReadOnly?: boolean;
  // Only with isReadOnly: the ids of the projects of the accounts the user owns,
  // per owner role (customerSuccessManager, technicalOwner,
  // secondaryTechnicalOwner, accountManager, renewalAccountManager).
  ownedProjects?: Partial<Record<string, string[]>>;
  // Only present for an internal user: the ids of the projects they are a
  // registered contact of. On these projects they have the customer's features.
  contactProjectIds?: string[];
  // True for an internal user in the staff groups, who may switch between
  // "My projects" and "All projects", and for an account owner, who switches
  // between "My projects" and "Owned projects".
  canViewAllProjects?: boolean;
};

// Response type for contact validation.
export type ValidateContactResponse = {
  isContactValid: boolean;
  message: string;
  contactDetails?: ContactDetails;
};

// Item type for contact details.
export type ContactDetails = {
  id: string;
  email: string;
  firstName: string;
  lastName: string;
  isCsAdmin: boolean;
  isCsIntegrationUser: boolean;
  account?: AccountInfo;
};

// Item type for a project contact.
export type ProjectContact = {
  id: string;
  /** Row id used for writes (PATCH/DELETE/resend); absent on legacy rows. */
  membershipId?: string;
  email: string;
  firstName?: string | null;
  lastName: string;
  isCsAdmin: boolean;
  /** Read-only: contact holds an account-level admin role. Never send in request payloads. */
  isAccountAdmin?: boolean;
  isLead?: boolean;
  isCsIntegrationUser: boolean;
  isPortalUser?: boolean;
  isSecurityContact: boolean;
  membershipStatus: string;
  account?: AccountInfo;
  // Set by the backend only when a resend can succeed (invitation still
  // outstanding, contacts served from the CSM database).
  canResendInvitation?: boolean;
};

// Item type for account information.
export type AccountInfo = {
  id: string;
  domainList?: string[] | null;
  classification: string;
  isPartner: boolean;
};

// Item type for an integration user.
export type IntegrationUser = {
  id: string;
  email: string;
};

// Request type for patching the current user's profile.
export type PatchUserMeRequest = {
  timeZone?: string;
  firstName?: string;
  lastName?: string;
};

// Request type for creating a project contact.
export type CreateProjectContactRequest = {
  contactEmail: string;
  contactFirstName: string;
  contactLastName: string;
  isCsAdmin?: boolean;
  isCsIntegrationUser: boolean;
  isLead?: boolean;
  isPortalUser?: boolean;
  isSecurityContact: boolean;
};

// Request type for validating a contact.
export type ValidateContactRequest = {
  contactEmail: string;
};

// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License
// at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on
// an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

/** Identifies the contact row a write targets. */
export interface ProjectContactRef {
  /** Row id from GET /projects/:projectId/contacts; absent on legacy rows. */
  membershipId?: string;
  /** Only used by the legacy fallback; never logged. */
  email: string;
}

/**
 * Builds the URL for a write on a contact row (`suffix` is "" or "/resend-invitation").
 *
 * Uses the row-id route so no contact email appears in the URL (and so in
 * access logs). The email path route is a fallback for rows the backend served
 * without a membershipId; the backend keeps it only as a deprecated route, so
 * delete the fallback branch (and the email field above) once it is removed.
 */
export function projectContactWriteUrl(
  baseUrl: string,
  projectId: string,
  contact: ProjectContactRef,
  suffix: "" | "/resend-invitation" = "",
): string {
  if (contact.membershipId) {
    return `${baseUrl}/projects/${projectId}/memberships/${encodeURIComponent(contact.membershipId)}${suffix}`;
  }
  return `${baseUrl}/projects/${projectId}/contacts/${encodeURIComponent(contact.email)}${suffix}`;
}

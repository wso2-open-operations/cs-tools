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

/** `POST /accounts`: an account with no Salesforce record. */
export interface BeCreateInternalAccountPayload {
  name: string;
}

export interface BeInternalAccount {
  id: string;
  name: string;
}

/** `POST /accounts/{id}/projects`: an Internal App Support project. */
export interface BeCreateInternalProjectPayload {
  name: string;
  key: string;
}

export interface BeCreatedInternalProject {
  id: string;
  accountId: string;
  name: string;
  key: string;
}

/** `POST /projects/{id}/contacts` for an Internal App Support project. */
export interface BeInviteInternalContactPayload {
  email: string;
  roles: string[];
}

/** `POST /projects/{id}/contacts/roles`: replaces the person's roles (at least one). */
export interface BeUpdateInternalContactRolesPayload {
  email: string;
  roles: string[];
}

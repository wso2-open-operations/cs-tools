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

/**
 * In-memory sample users for the WSO2 Cloud section.
 *
 * WSO2 Cloud's Directory API only gives a user's email from their id: no
 * search, no status and no user actions, so the user hooks go through the
 * functions below until WSO2 Cloud offers more. Organisations and requests are
 * real: they come from the portal backend (`cloudRequestsApi.ts`), and approving
 * a request does not change anything here.
 *
 * Everything here is made up.
 */
import type { CloudUser } from "@features/csm-wso2-cloud/types/wso2Cloud";

const SAMPLE_DELAY_MS = 300;

function delay<T>(value: T): Promise<T> {
  return new Promise((resolve) => setTimeout(() => resolve(value), SAMPLE_DELAY_MS));
}

// The organisations the sample users belong to. The backend's dry-run Directory
// knows the same ids and handles, so they open on a local stack.
const ORG_IDS = {
  acme: "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01",
  acmeDev: "4b2d9e7c-0a3f-4e11-8c6d-7f5a2b9c1e02",
  globex: "9e8a7b6c-1d2e-4f30-a1b2-c3d4e5f60703",
  initech: "2c3d4e5f-6a7b-4c8d-9e0f-1a2b3c4d5e04",
};

const USERS: CloudUser[] = [
  {
    id: "u-1001",
    username: "jane.doe@example.com",
    email: "jane.doe@example.com",
    createdOn: "2025-02-10T10:40:00Z",
    lastModifiedOn: "2026-05-12T20:10:33Z",
    lastLoginOn: "2026-07-15T20:56:17Z",
    locked: false,
    disabled: false,
    failedLoginAttempts: 0,
    organizations: [
      { id: ORG_IDS.acme, handle: "acme" },
      { id: ORG_IDS.acmeDev, handle: "acme-dev" },
    ],
  },
  {
    id: "u-1002",
    username: "john.smith@example.com",
    email: "john.smith@example.com",
    createdOn: "2024-11-20T14:00:00Z",
    lastModifiedOn: "2026-01-04T11:00:00Z",
    lastLoginOn: "2026-10-01T07:12:45Z",
    locked: true,
    lockedReason: "Too many failed sign-in attempts",
    disabled: false,
    failedLoginAttempts: 5,
    organizations: [{ id: ORG_IDS.globex, handle: "globex" }],
  },
  {
    id: "u-1003",
    username: "alex.lee@example.org",
    email: "alex.lee@example.org",
    createdOn: "2026-03-14T09:25:00Z",
    lastModifiedOn: "2026-03-14T09:25:00Z",
    locked: false,
    disabled: false,
    failedLoginAttempts: 0,
    organizations: [{ id: ORG_IDS.initech, handle: "initech" }],
  },
];

export function searchUsers(query: string): Promise<CloudUser[]> {
  const q = query.trim().toLowerCase();
  if (!q) return delay([...USERS]);
  return delay(
    USERS.filter(
      (u) => u.email.toLowerCase().includes(q) || u.username.toLowerCase().includes(q) || u.id === q,
    ),
  );
}

export function getUser(id: string): Promise<CloudUser | null> {
  return delay(USERS.find((u) => u.id === id) ?? null);
}

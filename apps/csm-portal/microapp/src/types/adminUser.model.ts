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

import type { AdminUserType, UserDto } from "./adminUser.dto";
import { joinStaffName, stripStaffNameMarker } from "@utils/staffNameMarker";

/**
 * Row the UI renders, normalized from {@link UserDto} (mirrors the webapp's NormalizedUser,
 * csmUsers.ts).
 */
export interface AdminUser {
  id: string;
  userName: string;
  name: string;
  email: string;
  timezone: string | null;
  userType?: AdminUserType;
  /** Present only when the response carries an activeness flag. */
  active?: boolean;
  roles?: string[];
}

export function toAdminUser(u: UserDto): AdminUser {
  return {
    id: u.id,
    userName: u.userName,
    // Prefer first + last; fall back to a single display `name` when a response carries only that.
    name: u.firstName || u.lastName ? joinStaffName(u.firstName, u.lastName) : stripStaffNameMarker(u.name),
    email: u.email,
    timezone: u.timezone ?? null,
    userType: u.userType,
    active: u.active,
    roles: u.roles,
  };
}

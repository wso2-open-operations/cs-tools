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

import { isForbiddenError, isUnauthorizedError } from "@utils/ApiError";

/**
 * True when the signed-in user's profile failed to load for a reason other
 * than a confirmed 401/403: an outage or network failure, where access is
 * unknown, not denied. Role-gated routes show a retryable load error for this
 * instead of a "no access" page.
 *
 * @param isError - Whether the `/users/me` fetch failed.
 * @param error - The fetch's error.
 * @returns True for a transient failure.
 */
export function isProfileLoadFailure(isError: boolean, error: unknown): boolean {
  return isError && !isUnauthorizedError(error) && !isForbiddenError(error);
}

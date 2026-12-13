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

/** The Teams directory route; its member page is `${TEAMS_ROUTE}/:id`. */
export const TEAMS_ROUTE = "/admin/teams";

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * A team's URL segment: its registry key in kebab case (`americas_cre_team`
 * becomes `americas-cre-team`). A UUID (a case or account team chip links
 * with the backing group's id) is left alone, and a key with no underscore is
 * already its own segment. Not reversible by string replacement, since a key
 * may itself contain hyphens: resolve the real key against the registry
 * (`useTeamKeyFromSegment`).
 */
export function teamKeyToSegment(key: string): string {
  return UUID_RE.test(key) ? key : key.replace(/_/g, "-");
}

/** True for a snake-case segment from an old link or bookmark, which is redirected to kebab case. */
export function isSnakeCaseTeamSegment(segment: string): boolean {
  return !UUID_RE.test(segment) && segment.includes("_");
}

/**
 * The path segment for a directory entity's member page. Only teams change:
 * roles and groups keep their id as is.
 */
export function directoryPathSegment(routeBase: string, id: string): string {
  return encodeURIComponent(routeBase === TEAMS_ROUTE ? teamKeyToSegment(id) : id);
}

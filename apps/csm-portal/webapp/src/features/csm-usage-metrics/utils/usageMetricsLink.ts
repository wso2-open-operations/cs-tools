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

/** Path of the Usage Metrics page. */
export const USAGE_METRICS_PATH = "/usage-metrics";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** How the page labels a selected project: the key, then the name. */
export function usageMetricsProjectLabel(project: { key?: string | null; name?: string | null }): string {
  return [project.key, project.name].filter(Boolean).join(" – ");
}

/**
 * The Usage Metrics page for one project: `projectId` selects it and
 * `projectName` is the label shown before the project list has loaded. Used by
 * a dashboard's project list that is filtered by published usage, so a row can
 * open that project's metrics.
 */
export function buildUsageMetricsHref(project: { id: string; key?: string | null; name?: string | null }): string {
  const params = new URLSearchParams({ projectId: project.id });
  const label = usageMetricsProjectLabel(project);
  if (label) params.set("projectName", label);
  return `${USAGE_METRICS_PATH}?${params.toString()}`;
}

/**
 * The project a Usage Metrics URL names, or `null`. The id goes into a search
 * request, so anything that is not a UUID is ignored rather than sent on; a
 * missing label falls back to the id.
 */
export function readUsageMetricsProject(params: URLSearchParams): { id: string; label: string } | null {
  const id = params.get("projectId")?.trim() ?? "";
  if (!UUID.test(id)) return null;
  return { id, label: params.get("projectName")?.trim() || id };
}

/**
 * Where a Back button on the Usage Metrics page goes: the page that linked here
 * (`state.from`, as the list and detail pages carry it) and the state to restore
 * there (`state.parentState`). `null` when the page was opened directly. Only an
 * in-app path counts, so a crafted state cannot send the user elsewhere.
 */
export function readBackTarget(state: unknown): { from: string; parentState: unknown } | null {
  if (typeof state !== "object" || state === null) return null;
  const { from, parentState } = state as { from?: unknown; parentState?: unknown };
  if (typeof from !== "string" || !from.startsWith("/") || from.startsWith("//")) return null;
  return { from, parentState: parentState ?? undefined };
}

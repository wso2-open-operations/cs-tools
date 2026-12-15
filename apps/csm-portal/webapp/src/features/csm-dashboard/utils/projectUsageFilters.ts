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

/** A flag as the widget's own query holds it (`true`) or as the preview page's
 * URL round trip hands it back (`"true"`, or a one-element list of it). */
function flag(v: unknown): boolean | undefined {
  const value = Array.isArray(v) ? (v as unknown[])[0] : v;
  if (value === true || value === "true") return true;
  if (value === false || value === "false") return false;
  return undefined;
}

function isSet(v: unknown): boolean {
  if (Array.isArray(v)) return v.length > 0;
  return typeof v === "string" ? v.length > 0 : v !== undefined && v !== null;
}

/**
 * Whether a `project` widget's filters list projects that have published
 * usage: `usagePublished` true, or a usage window or source on its own (which
 * the search reads as "has usage there"). `usagePublished` false lists the
 * projects with none, so there are no metrics to open.
 */
export function projectFiltersAskForUsage(filters: Record<string, unknown> | undefined): boolean {
  if (!filters) return false;
  const published = flag(filters.usagePublished);
  if (published === false) return false;
  return (
    published === true ||
    isSet(filters.usagePublishedFrom) ||
    isSet(filters.usagePublishedTo) ||
    isSet(filters.usageSource)
  );
}

/**
 * Whether a `project` widget's filters list projects that downloaded their
 * license: `licenseDownloaded` true, or a download window on its own (which the
 * search reads as "downloaded in it"). `licenseDownloaded` false lists the ones
 * that never did, so there is no date to show.
 */
export function projectFiltersAskForLicense(filters: Record<string, unknown> | undefined): boolean {
  if (!filters) return false;
  const downloaded = flag(filters.licenseDownloaded);
  if (downloaded === false) return false;
  return downloaded === true || isSet(filters.licenseDownloadedFrom) || isSet(filters.licenseDownloadedTo);
}

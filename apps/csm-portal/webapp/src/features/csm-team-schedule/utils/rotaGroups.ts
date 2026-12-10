/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { RotaFamily } from "../types";

/** SME rota codes of the Product SMEs (the Git-issue teams) start with this. */
const PRODUCT_SME_PREFIX = "SMEG_";

/**
 * The group a rota is listed under in the rota picker: only SME has groups,
 * Cloud SMEs (SRE's escalation teams) and Product SMEs (`SMEG_` rotas).
 */
export function rotaGroupOf(family: RotaFamily, code: string): string | undefined {
  if (family !== "SME") return undefined;
  return isProductSmeRota(code) ? "Product SMEs" : "Cloud SMEs";
}

/**
 * Whether a team's rota is a Product SME team's (a Git-issue team, called for
 * CRE cases). Such a team is never escalated to from an incident, so the SRE
 * tab leaves it out; its Chat room is set on the Alert Settings SME tab.
 */
export function isProductSmeRota(code: string | undefined): boolean {
  return !!code && code.startsWith(PRODUCT_SME_PREFIX);
}

/**
 * Whether the rota picker does anything on this view. For SME the rota only
 * filters Today's zone lanes (SME is not narrowed to one rota), so the Roster
 * and This week views have no use for it.
 */
export function rotaPickerMatters(family: RotaFamily, view: string): boolean {
  return !(family === "SME" && (view === "roster" || view === "week"));
}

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
 * A project's onboarding package price for display, or "—" when it is not
 * known (no priced onboarding line, or a caller the backend withholds it
 * from). The amount has no currency: the stored Salesforce line carries none,
 * so no symbol or code is added here. Whole amounts show no decimals ("5,000"),
 * others two ("12,500.50"), with thousands separators in a fixed locale so the
 * overview and the Onboarding tab read the same for every viewer.
 */
export function formatOnboardingPackagePrice(value?: number | null): string {
  if (value == null || !Number.isFinite(value)) return "—";
  const decimals = Number.isInteger(value) ? 0 : 2;
  return new Intl.NumberFormat("en-US", {
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  }).format(value);
}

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
 * A USD amount for display, such as "USD 12,500.50", or "—" when it is not
 * known or zero (Salesforce stores 0 for "no amount"). Whole amounts show no decimals ("USD 5,000"), others two. A fixed
 * locale keeps the thousands separators the same for every viewer.
 */
export function formatUsdAmount(value?: number | null): string {
  if (value == null || !Number.isFinite(value) || value === 0) return "—";
  const decimals = Number.isInteger(value) ? 0 : 2;
  const amount = new Intl.NumberFormat("en-US", {
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  }).format(value);
  return `USD ${amount}`;
}

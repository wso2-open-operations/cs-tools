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

import { MenuItem, TextField } from "@wso2/oxygen-ui";

import { SUBSCRIPTION_TIERS, type SubscriptionTier } from "@features/plg/api/types";
import { selectLabelProps } from "@features/plg/components/selectLabelProps";
import { humanizeEnum } from "@features/plg/utils/format";

/** The subscription-tier filter of the organisation and registration lists; "" is every tier. */
export function TierSelect({
  value,
  onChange,
}: {
  value: SubscriptionTier | "";
  onChange: (tier: SubscriptionTier | "") => void;
}) {
  return (
    <TextField
      select
      {...selectLabelProps(value)}
      fullWidth
      size="small"
      label="Subscription tier"
      value={value}
      onChange={(e) => onChange(e.target.value as SubscriptionTier | "")}
    >
      <MenuItem value="">All tiers</MenuItem>
      {SUBSCRIPTION_TIERS.map((t) => (
        <MenuItem key={t} value={t}>
          {humanizeEnum(t)}
        </MenuItem>
      ))}
    </TextField>
  );
}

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

import { HEALTH_LABEL, HEALTH_STATES, type HealthState } from "@features/plg/api/types";
import { selectLabelProps } from "@features/plg/components/selectLabelProps";

/** The health filter of the organisation and registration lists; "" is every health state. */
export function HealthSelect({
  value,
  onChange,
}: {
  value: HealthState | "";
  onChange: (health: HealthState | "") => void;
}) {
  return (
    <TextField
      select
      {...selectLabelProps(value)}
      fullWidth
      size="small"
      label="Health"
      value={value}
      onChange={(e) => onChange(e.target.value as HealthState | "")}
    >
      <MenuItem value="">All health states</MenuItem>
      {HEALTH_STATES.map((h) => (
        <MenuItem key={h} value={h}>
          {HEALTH_LABEL[h]}
        </MenuItem>
      ))}
    </TextField>
  );
}

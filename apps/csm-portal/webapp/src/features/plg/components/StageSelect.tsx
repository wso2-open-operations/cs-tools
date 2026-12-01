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

import { LIFECYCLE_STAGES, type LifecycleStage } from "@features/plg/api/types";
import { selectLabelProps } from "@features/plg/components/selectLabelProps";
import { humanizeEnum } from "@features/plg/utils/format";

/** The lifecycle-stage filter of the organisation and registration lists; "" is every stage. */
export function StageSelect({
  value,
  onChange,
}: {
  value: LifecycleStage | "";
  onChange: (stage: LifecycleStage | "") => void;
}) {
  return (
    <TextField
      select
      {...selectLabelProps(value)}
      fullWidth
      size="small"
      label="Lifecycle stage"
      value={value}
      onChange={(e) => onChange(e.target.value as LifecycleStage | "")}
    >
      <MenuItem value="">All stages</MenuItem>
      {LIFECYCLE_STAGES.map((s) => (
        <MenuItem key={s} value={s}>
          {humanizeEnum(s)}
        </MenuItem>
      ))}
    </TextField>
  );
}

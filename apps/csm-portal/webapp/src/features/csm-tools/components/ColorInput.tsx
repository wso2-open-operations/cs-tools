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

import { Box } from "@wso2/oxygen-ui";
import type { ChangeEvent, JSX } from "react";
import { isHexColor } from "@features/csm-tools/utils/chartData";

interface ColorInputProps {
  label: string;
  value: string;
  onChange: (value: string) => void;
}

/** The browser's own colour picker with a visible label. */
export default function ColorInput({ label, value, onChange }: ColorInputProps): JSX.Element {
  return (
    <Box component="label" sx={{ display: "inline-flex", alignItems: "center", gap: 1, fontSize: 14 }}>
      <Box
        component="input"
        type="color"
        value={isHexColor(value) ? value : "#000000"}
        aria-label={label}
        onChange={(e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value)}
        sx={{ width: 36, height: 28, p: 0, border: 1, borderColor: "divider", borderRadius: 0.5, bgcolor: "transparent", cursor: "pointer" }}
      />
      <span aria-hidden>{label}</span>
    </Box>
  );
}

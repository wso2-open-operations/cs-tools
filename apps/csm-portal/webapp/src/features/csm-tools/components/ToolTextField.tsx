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

import { TextField } from "@wso2/oxygen-ui";
import type { ChangeEvent, JSX } from "react";

interface ToolTextFieldProps {
  label: string;
  value: string;
  onChange?: (value: string) => void;
  placeholder?: string;
  readOnly?: boolean;
  error?: boolean;
  minRows?: number;
  maxRows?: number;
}

/** A labelled, monospace, multi-line box. Without `onChange` it is a read-only output. */
export default function ToolTextField({
  label,
  value,
  onChange,
  placeholder,
  readOnly,
  error,
  minRows = 8,
  maxRows = 20,
}: ToolTextFieldProps): JSX.Element {
  return (
    <TextField
      label={label}
      value={value}
      multiline
      fullWidth
      minRows={minRows}
      maxRows={maxRows}
      placeholder={placeholder}
      error={error}
      onChange={onChange ? (e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value) : undefined}
      slotProps={{
        htmlInput: {
          readOnly: readOnly || !onChange,
          spellCheck: false,
          autoCapitalize: "off",
          autoCorrect: "off",
          autoComplete: "off",
        },
        inputLabel: { shrink: true },
      }}
      sx={{ "& textarea": { fontFamily: "monospace", fontSize: 13 } }}
    />
  );
}

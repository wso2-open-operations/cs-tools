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

import { Alert, Box, Button, Checkbox, FormControlLabel, FormGroup, Slider, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import CopyButton from "@features/csm-tools/components/CopyButton";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import {
  generatePassword,
  PASSWORD_MAX_LENGTH,
  PASSWORD_MIN_LENGTH,
  passwordStrength,
  type PasswordOptions,
} from "@features/csm-tools/utils/password";

type SetKey = "upper" | "lower" | "numbers" | "symbols";

const SETS: ReadonlyArray<{ key: SetKey; label: string }> = [
  { key: "upper", label: "Uppercase (A-Z)" },
  { key: "lower", label: "Lowercase (a-z)" },
  { key: "numbers", label: "Numbers (0-9)" },
  { key: "symbols", label: "Symbols (!@#$%^&*)" },
];

export default function PasswordTool(): JSX.Element {
  const [options, setOptions] = useState<PasswordOptions>({
    length: 16,
    upper: true,
    lower: true,
    numbers: true,
    symbols: false,
  });
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [strengthOf, setStrengthOf] = useState<PasswordOptions | null>(null);

  const generate = (): void => {
    const result = generatePassword(options);
    if (result.ok) {
      setPassword(result.value);
      setStrengthOf(options);
      setError("");
    } else {
      setPassword("");
      setStrengthOf(null);
      setError(result.error);
    }
  };

  const strength = strengthOf ? passwordStrength(strengthOf) : null;

  return (
    <ToolPanel
      title="Password Generator"
      description="Random passwords from the browser's secure random source. Nothing is stored or sent."
    >
      <Box sx={{ maxWidth: 480 }}>
        <Typography id="pw-length-label" variant="body2" gutterBottom>
          Length: {options.length}
        </Typography>
        <Slider
          aria-labelledby="pw-length-label"
          value={options.length}
          min={PASSWORD_MIN_LENGTH}
          max={PASSWORD_MAX_LENGTH}
          onChange={(_, value) => setOptions((o) => ({ ...o, length: value as number }))}
        />
      </Box>
      <FormGroup row>
        {SETS.map(({ key, label }) => (
          <FormControlLabel
            key={key}
            label={label}
            control={
              <Checkbox
                checked={options[key]}
                onChange={(e) => setOptions((o) => ({ ...o, [key]: e.target.checked }))}
              />
            }
          />
        ))}
      </FormGroup>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        <Button variant="contained" onClick={generate}>
          Generate
        </Button>
        <CopyButton label="Copy password" text={password} />
      </Box>
      {error && (
        <Alert severity="error" role="alert">
          {error}
        </Alert>
      )}
      <TextField
        label="Password"
        value={password}
        placeholder="Select Generate"
        fullWidth
        slotProps={{
          htmlInput: { readOnly: true, spellCheck: false },
          inputLabel: { shrink: true },
        }}
        sx={{ "& input": { fontFamily: "monospace", fontSize: 16, letterSpacing: "0.05em" } }}
      />
      {strength && (
        <Box>
          <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.5 }}>
            <Typography variant="caption" color="text.secondary">
              Strength (from length and character types)
            </Typography>
            <Typography variant="caption" sx={{ color: `${strength.tone}.main`, fontWeight: 600 }}>
              {strength.label}
            </Typography>
          </Box>
          <Box
            role="progressbar"
            aria-label="Password strength"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={strength.percent}
            aria-valuetext={strength.label}
            sx={{ height: 6, borderRadius: 3, bgcolor: "action.hover", overflow: "hidden" }}
          >
            <Box sx={{ height: "100%", width: `${strength.percent}%`, bgcolor: `${strength.tone}.main` }} />
          </Box>
        </Box>
      )}
    </ToolPanel>
  );
}

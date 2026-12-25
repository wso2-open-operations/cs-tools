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

import { useRef, useState } from "react";
import type { ToolResult } from "@features/csm-tools/utils/result";

export interface AsyncTransform<T> {
  input: string;
  /** Null while the input is blank or a conversion is still running for it. */
  result: ToolResult<T> | null;
  setInput: (value: string) => void;
}

/**
 * Input text plus the result of an async, pure conversion of it. Only the
 * latest input's result is kept: a slow conversion of text that has since
 * changed is dropped. The conversion runs in the event handler, not in an
 * effect, and nothing is stored beyond component state.
 */
export function useAsyncTransform<T>(
  convert: (input: string) => Promise<ToolResult<T>>,
  /** Input for which no conversion is run. Blank (whitespace only) input by default. */
  isBlank: (value: string) => boolean = (value) => !value.trim(),
): AsyncTransform<T> {
  const [input, setInputState] = useState("");
  const [result, setResult] = useState<ToolResult<T> | null>(null);
  const latest = useRef(0);

  const setInput = (value: string): void => {
    const id = ++latest.current;
    setInputState(value);
    setResult(null);
    if (isBlank(value)) return;
    void convert(value).then((r) => {
      if (id === latest.current) setResult(r);
    });
  };

  return { input, result, setInput };
}

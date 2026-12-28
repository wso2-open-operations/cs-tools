// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import { useEffect, useRef, useState } from "react";

/**
 * Text for a controlled input whose value is also kept in the URL.
 *
 * Binding the input straight to the URL value moves the cursor to the end
 * (or the start) whenever a character is changed in the middle: the router
 * applies a URL update a render after the keystroke, so for that render the
 * input is handed the previous text back. This keeps the typed text in local
 * state, so the input never lags, and writes each change to the URL through
 * `commit`.
 *
 * A URL change that did not come from typing here (Back, a cleared filter, a
 * shared link) is adopted. The echo of a value this hook committed is not: a
 * slower URL update must not overwrite text typed since. The echoes come back
 * in order, so seeing one drops it and every commit before it.
 */
export function useUrlSyncedText(
  urlValue: string,
  commit: (value: string) => void,
): [string, (value: string) => void] {
  const [text, setText] = useState(urlValue);
  const pending = useRef<string[]>([]);

  useEffect(() => {
    const echoed = pending.current.indexOf(urlValue);
    if (echoed >= 0) {
      pending.current.splice(0, echoed + 1);
      return;
    }
    pending.current = [];
    setText(urlValue); // eslint-disable-line react-hooks/set-state-in-effect -- adopts a URL change made elsewhere
  }, [urlValue]);

  const change = (value: string): void => {
    pending.current.push(value);
    setText(value);
    commit(value);
  };

  return [text, change];
}

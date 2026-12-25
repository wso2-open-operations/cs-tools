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

import { runRegex, type RegexRequest, type RegexResponse } from "./regex";

// The matching itself lives in regex.ts so it can be tested directly. This file
// only connects it to the worker's message port, which the page can terminate
// if a pattern never finishes.
interface WorkerScope {
  onmessage: ((e: MessageEvent<RegexRequest>) => void) | null;
  postMessage: (message: RegexResponse) => void;
}
const scope = self as unknown as WorkerScope;

scope.onmessage = (e) => {
  const { id, pattern, flags, text } = e.data;
  scope.postMessage({ id, result: runRegex(pattern, flags, text) });
};

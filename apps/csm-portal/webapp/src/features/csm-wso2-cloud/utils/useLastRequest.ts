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

import { useState } from "react";
import type { CloudRequest } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * What a request dialog shows: `request`, or the last one while it closes. A dialog is closed by clearing its request
 * but stays on screen for the closing animation, which would otherwise read "Approve ?".
 */
export function useLastRequest(request: CloudRequest | null): CloudRequest | null {
  const [last, setLast] = useState(request);
  if (request && request !== last) setLast(request);
  return request ?? last;
}

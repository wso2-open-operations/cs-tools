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

/** CSM list that owns a saved filter view. Isolated so views never leak across lists. */
export type BeSavedFilterListKey = "cases" | "incidents" | "change_requests" | "problems";

/** Named bookmark of a list URL query string. `qs` is opaque. */
export interface BeSavedFilterView {
  name: string;
  qs: string;
}

export interface BeSavedFilterViewList {
  views: BeSavedFilterView[];
}

export interface BeSaveSavedFilterViewPayload {
  listKey: BeSavedFilterListKey;
  name: string;
  qs: string;
}

export interface BeReorderSavedFilterViewPayload {
  listKey: BeSavedFilterListKey;
  name: string;
  /** One-slot move. Omit when `position` is set. */
  direction?: "up" | "down";
  /** 0-based target index. Wins over `direction` when both are set. */
  position?: number;
}

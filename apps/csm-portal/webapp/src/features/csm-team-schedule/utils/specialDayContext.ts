/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { createContext, useContext } from "react";

/** Whether a day (YYYY-MM-DD) of the rota on screen is a special rotation
 *  day. With a zone, only for a zone of that rota: on the server a day is
 *  special only for windows whose zone belongs to the rota that has the span
 *  (`team_schedule_shift_works_on`), and the SRE roster also holds IaaS's zones. */
export type SpecialDayFn = (iso: string, zoneCode?: string) => boolean;

export const SpecialDayContext = createContext<SpecialDayFn>(() => false);

export function useSpecialDay(): SpecialDayFn {
  return useContext(SpecialDayContext);
}

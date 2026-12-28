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

import { useEffect, useState } from "react";
import type { WorkItemSla } from "@features/csm-sla/types/workItemSla";

/** Largest delay setTimeout accepts (2^31 - 1 ms); larger values fire immediately. */
const MAX_TIMER_DELAY_MS = 2_147_483_647;

/**
 * A clock that advances exactly when the earliest pending schedule boundary
 * (`scheduleState.nextChangeOn`) is reached, independent of the relative-time
 * tick, which only fires at fetch-age minute/hour/day marks. One timer at a
 * time: re-armed for the next pending boundary after each fire and whenever
 * the rows change, cleared on cleanup. The delay is capped, so a boundary
 * further out than the cap is simply re-checked after the cap.
 */
export function useScheduleBoundaryClock(slas: WorkItemSla[]): number {
  const [clock, setClock] = useState(() => Date.now());

  useEffect(() => {
    const nowMs = Date.now();
    let earliest = Infinity;
    let passedSinceSample = false;
    for (const sla of slas) {
      const boundary = sla.scheduleState
        ? new Date(sla.scheduleState.nextChangeOn).getTime()
        : NaN;
      if (boundary > nowMs && boundary < earliest) earliest = boundary;
      // A boundary that fell between the last clock sample and this effect run
      // would otherwise leave an expired note on screen until the next tick.
      if (boundary > clock && boundary <= nowMs) passedSinceSample = true;
    }
    if (passedSinceSample) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setClock(nowMs);
      return undefined;
    }
    if (earliest === Infinity) return undefined;
    const timer = setTimeout(
      () => setClock(Date.now()),
      Math.min(earliest - nowMs, MAX_TIMER_DELAY_MS),
    );
    return () => clearTimeout(timer);
    // `clock` re-arms the timer for the next pending boundary after a fire.
  }, [slas, clock]);

  return clock;
}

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

import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";
import { BackendApiError, useBackendApi } from "@api/backend/client";
import type { AddPublicHolidaysPayload, PublicHolidaysList } from "../types";

const listKey = (from: string, to: string) => ["team-schedule", "public-holiday-editor", from, to] as const;
const holidayPath = (country: string, date: string) =>
  `/team-schedule/public-holidays/${encodeURIComponent(country)}/${encodeURIComponent(date)}`;

/** The server places (or takes away) the Public holiday tags in the background
 *  after a write and sends no word when it is done, so the roster's tags are read
 *  again after these delays (ms from the write): the first for an ordinary save,
 *  the later one for a large placement (a vacation for every CRE member) or a slow
 *  database. A stopgap: a placement still running after the last one shows on the
 *  next read or reload. The timers are not cancelled on unmount; they only mark
 *  a query of the app-wide client stale, which is harmless after it. */
export const TAG_PLACEMENT_REREADS_MS = [4_000, 15_000] as const;

/** After a change, the editor's list and the roster's shading read the holidays
 *  again, and the roster's tags a little later (TAG_PLACEMENT_REREADS_MS). */
export function refreshHolidays(qc: QueryClient): void {
  void qc.invalidateQueries({ queryKey: ["team-schedule", "public-holiday-editor"] });
  void qc.invalidateQueries({ queryKey: ["team-schedule", "public-holidays"] });
  for (const ms of TAG_PLACEMENT_REREADS_MS) {
    setTimeout(() => void qc.invalidateQueries({ queryKey: ["team-schedule", "absences"] }), ms);
  }
}

/** The stored holidays in a window (every country), with canEdit and the countries
 *  in use. Read by the Rota Settings editor and by the roster's day header. */
export function usePublicHolidayList(
  from: string,
  to: string,
  enabled = true,
): UseQueryResult<PublicHolidaysList, Error> {
  const api = useBackendApi();
  return useQuery<PublicHolidaysList, Error>({
    queryKey: listKey(from, to),
    queryFn: async () =>
      (await api.get<PublicHolidaysList>(
        `/team-schedule/public-holidays?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
      )) ?? { holidays: [], countries: [], canEdit: false },
    enabled,
    staleTime: 60 * 1000,
  });
}

/**
 * Adds one country's holidays by hand. A refusal (400 naming the day, 403 who
 * may) surfaces as the error's message.
 */
export function useAddPublicHolidays(): UseMutationResult<{ stored: number }, Error, AddPublicHolidaysPayload> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<{ stored: number }, Error, AddPublicHolidaysPayload>({
    mutationFn: (body) => api.post<AddPublicHolidaysPayload, { stored: number }>("/team-schedule/public-holidays", body),
    onSettled: () => refreshHolidays(qc),
  });
}

/** Removes one stored day. */
export function useRemovePublicHoliday(): UseMutationResult<void, Error, { country: string; date: string }> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<void, Error, { country: string; date: string }>({
    mutationFn: ({ country, date }) => api.delete(holidayPath(country, date)),
    onSettled: () => refreshHolidays(qc),
  });
}

/** What a whole-vacation clear did: skipped days were no longer vacation days. */
export type ClearedVacation = { cleared: number; skipped: number };

/** The error of a clear that stopped: a skipped day is not one of the days left to clear. */
function stoppedMessage(cleared: number, skipped: number, total: number): string {
  const left = total - cleared - skipped;
  const skippedPart = skipped === 0 ? "" : ` ${skipped} ${skipped === 1 ? "is" : "are"} no longer part of the vacation.`;
  return `Cleared ${cleared} of ${total} days.${skippedPart} ${left} ${left === 1 ? "is" : "are"} not cleared yet. Try again.`;
}

/** Removes a year-end vacation's days of one country, one after another. The
 *  dates come from a list that may be a minute old, so each delete names the
 *  kind: a day that is a public holiday by now (or already gone) is a 404, is
 *  left as it is and is counted as skipped. Any other refusal stops it, and the
 *  error counts the cleared, skipped and remaining days; the holidays are read
 *  again either way. */
export function useRemoveYearEndVacation(): UseMutationResult<ClearedVacation, Error, { country: string; dates: string[] }> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<ClearedVacation, Error, { country: string; dates: string[] }>({
    mutationFn: async ({ country, dates }) => {
      let cleared = 0;
      let skipped = 0;
      for (const date of dates) {
        try {
          await api.delete(`${holidayPath(country, date)}?kind=YEAR_END_VACATION`);
        } catch (e) {
          if (e instanceof BackendApiError && e.status === 404) {
            skipped += 1;
            continue;
          }
          throw new Error(stoppedMessage(cleared, skipped, dates.length));
        }
        cleared += 1;
      }
      return { cleared, skipped };
    },
    onSettled: () => refreshHolidays(qc),
  });
}

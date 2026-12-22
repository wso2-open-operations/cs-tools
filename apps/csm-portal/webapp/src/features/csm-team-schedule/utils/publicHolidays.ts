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

import type { HolidayKind, SchedulePublicHoliday, StoredPublicHoliday } from "../types";

/**
 * The "Public holiday" tag the Team Schedule places on a CRE member (entity
 * migration 0283). An allocation, but it takes its person off the rota that
 * day, as leave does: a turn under it is uncovered.
 */
export const PUBLIC_HOLIDAY_KIND = "PH";

/** The "Year-end vacation" tag (entity migration 0390): the company's break at
 *  the end of December, placed like PH and removed the same way. */
export const YEAR_END_VACATION_KIND = "YE-VAC";

/** The tag codes that take a person off the rota as a holiday does. */
export const HOLIDAY_TAG_KINDS: ReadonlySet<string> = new Set([PUBLIC_HOLIDAY_KIND, YEAR_END_VACATION_KIND]);

/** A day's kind, an older server's missing one read as a public holiday. */
export function holidayKindOf(h: { kind?: HolidayKind }): HolidayKind {
  return h.kind === "YEAR_END_VACATION" ? "YEAR_END_VACATION" : "PUBLIC_HOLIDAY";
}

/** What a kind is called on screen. */
export function holidayKindLabel(kind: HolidayKind): string {
  return kind === "YEAR_END_VACATION" ? "Year-end vacation" : "Public holiday";
}

/** Each kind's colour token, the one its tag kind carries (entity
 *  migration 0390): a public holiday orange (EXC), a year-end vacation teal
 *  (VAC), so the two are told apart on the roster, the header and the dialog. */
export function holidayKindColour(kind: HolidayKind): string {
  return kind === "YEAR_END_VACATION" ? "VAC" : "EXC";
}

function isVacationDay(day: readonly StoredPublicHoliday[]): boolean {
  return day.length > 0 && day.every((h) => holidayKindOf(h) === "YEAR_END_VACATION");
}

/** The day header's badge: YE-VAC when every stored day is a year-end
 *  vacation day, else PH. */
export function dayHolidayBadge(day: readonly StoredPublicHoliday[]): string {
  return isVacationDay(day) ? YEAR_END_VACATION_KIND : PUBLIC_HOLIDAY_KIND;
}

/** The colour of the day header's badge, following the badge. */
export function dayHolidayColour(day: readonly StoredPublicHoliday[]): string {
  return holidayKindColour(isVacationDay(day) ? "YEAR_END_VACATION" : "PUBLIC_HOLIDAY");
}

/** Where a stored day came from, e.g. "Added by Lena Perera". The email is
 *  never shown: a name when the server knows the person, else "Added in the portal". */
export function holidaySourceLabel(h: StoredPublicHoliday): string {
  if (h.source !== "MANUAL") return "From the holiday calendar";
  const name = h.updatedByName?.trim();
  return name ? `Added by ${name}` : "Added in the portal";
}

/** A person's public holiday on a day, keyed `${userId}|${YYYY-MM-DD}`. */
export function holidaysByPersonAndDay(holidays: readonly SchedulePublicHoliday[]): Map<string, SchedulePublicHoliday> {
  const out = new Map<string, SchedulePublicHoliday>();
  for (const h of holidays) out.set(`${h.userId}|${h.date}`, h);
  return out;
}

/** The hover line for a holiday, e.g. "Public holiday: Vesak (Sri Lanka)". */
export function holidayNote(h: SchedulePublicHoliday): string {
  const label = holidayKindLabel(holidayKindOf(h));
  return repeatsLabel(h.title, label) ? `${label} (${h.country})` : `${label}: ${h.title} (${h.country})`;
}

/** Whether a holiday's name only repeats its kind ("Year-end vacation"), so it
 *  is left out rather than said twice. */
function repeatsLabel(title: string, label: string): boolean {
  return title.trim().toLowerCase() === label.toLowerCase();
}

/** A cell's title with the person's holiday that day added, if any. */
export function withHolidayNote(title: string | undefined, h: SchedulePublicHoliday | undefined): string | undefined {
  if (!h) return title;
  return title ? `${title} · ${holidayNote(h)}` : holidayNote(h);
}

/** The stored holidays of each day, every country, keyed YYYY-MM-DD, each
 *  day's in country order. What the roster's day header marks. */
export function holidaysByDay(holidays: readonly StoredPublicHoliday[]): Map<string, StoredPublicHoliday[]> {
  const out = new Map<string, StoredPublicHoliday[]>();
  for (const h of holidays) {
    const day = out.get(h.date);
    if (day) day.push(h);
    else out.set(h.date, [h]);
  }
  for (const day of out.values()) day.sort((a, b) => a.country.localeCompare(b.country));
  return out;
}

/** A day header's hover line, e.g. "Public holiday: Vesak (Sri Lanka) · Onam (India)",
 *  each kind named once, in the order it first appears. */
export function dayHolidayNote(day: readonly StoredPublicHoliday[]): string {
  const byKind = new Map<HolidayKind, { named: string[]; plain: string[] }>();
  for (const h of day) {
    const k = holidayKindOf(h);
    const entry = byKind.get(k) ?? { named: [], plain: [] };
    if (repeatsLabel(h.title, holidayKindLabel(k))) entry.plain.push(h.country);
    else entry.named.push(`${h.title} (${h.country})`);
    byKind.set(k, entry);
  }
  return [...byKind]
    .flatMap(([k, { named, plain }]) => {
      const label = holidayKindLabel(k);
      return [
        ...(plain.length ? [`${label} (${plain.join(", ")})`] : []),
        ...(named.length ? [`${label}: ${named.join(" · ")}`] : []),
      ];
    })
    .join(" · ");
}

/** The titles already stored for a country, most used first, to suggest when
 *  marking a day. */
export function storedTitlesFor(holidays: readonly StoredPublicHoliday[], country: string): string[] {
  const counts = new Map<string, number>();
  for (const h of holidays) {
    if (h.country !== country) continue;
    const t = h.title.trim();
    if (t) counts.set(t, (counts.get(t) ?? 0) + 1);
  }
  return [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([t]) => t);
}

/** The longest year-end vacation marked in one go, in days. */
export const MAX_VACATION_DAYS = 31;

/** Every day from `from` to `to`, both YYYY-MM-DD and inclusive, or why not:
 *  the last day is before the first, or the range is longer than MAX_VACATION_DAYS. */
export function vacationDays(from: string, to: string): { days: string[] } | { error: string } {
  const parse = (iso: string): number | undefined => {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(iso);
    return m ? Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) : undefined;
  };
  const start = parse(from);
  const end = parse(to);
  if (start === undefined || end === undefined) return { error: "Pick the last day of the vacation." };
  if (end < start) return { error: "The last day is before the first." };
  const count = Math.round((end - start) / 86_400_000) + 1;
  if (count > MAX_VACATION_DAYS) return { error: `Mark at most ${MAX_VACATION_DAYS} days at a time.` };
  const days: string[] = [];
  for (let i = 0; i < count; i++) days.push(new Date(start + i * 86_400_000).toISOString().slice(0, 10));
  return { days };
}

/** The days of the year-end vacation that `date` is part of, for `country`, in
 *  order: the unbroken run of stored vacation days with that day's name, so a
 *  vacation can be cleared in one go. Empty when the day is not a vacation day. */
export function vacationRun(holidays: readonly StoredPublicHoliday[], country: string, date: string): string[] {
  const days = new Map<string, string>();
  for (const h of holidays) {
    if (h.country === country && h.kind === "YEAR_END_VACATION") days.set(h.date, h.title.trim());
  }
  const title = days.get(date);
  if (title === undefined) return [];
  const run = [date];
  for (let d = shiftIsoDate(date, -1); days.get(d) === title; d = shiftIsoDate(d, -1)) run.unshift(d);
  for (let d = shiftIsoDate(date, 1); days.get(d) === title; d = shiftIsoDate(d, 1)) run.push(d);
  return run;
}

/** A YYYY-MM-DD `n` days from `iso`. */
export function shiftIsoDate(iso: string, n: number): string {
  const [y, m, d] = iso.split("-").map(Number);
  return new Date(Date.UTC(y, m - 1, d + n)).toISOString().slice(0, 10);
}

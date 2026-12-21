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

import type { RotaFamily, ScheduleAbsenceKind, ScheduleAssignment, ScheduleRota, ScheduleShift, ScheduleTier } from "../types";
import { stripStaffNameMarker } from "@utils/staffNameMarker";


/**
 * The short label for an IANA zone, as that zone calls itself right now.
 *
 * Derived rather than hardcoded so it follows daylight saving: Chicago reads
 * CDT in September and CST in January, instead of the page asserting one of
 * them all year.
 */
/**
 * What the teams call these zones, where Intl has no short name for them.
 *
 * Asia/Colombo comes back from Intl as "GMT+5:30" -- correct, and not what
 * anyone on this rota says. The rota is written in IST and everyone refers to
 * it that way, so the page should too. Brazil is the same story: no
 * abbreviation in the CLDR data, and BRT is what the Americas team says.
 *
 * Everything else falls through to Intl, which follows daylight saving --
 * Chicago reads CDT in September and CST in January rather than the page
 * asserting one of them all year.
 */
const LOCAL_ZONE_NAMES: Record<string, string> = {
  "Asia/Colombo": "IST",
  "Asia/Kolkata": "IST",
  "America/Sao_Paulo": "BRT",
  // Americas regular hours: 08:00-18:00 on a fixed UTC-7 clock, the PDT offset
  // kept all year (Intl would print "GMT-7").
  "Etc/GMT+7": "PDT",
};

export function zoneAbbreviation(tz: string, at: Date = new Date()): string {
  const known = LOCAL_ZONE_NAMES[tz];
  if (known) return known;
  try {
    const name = new Intl.DateTimeFormat("en-US", { timeZone: tz, timeZoneName: "short" })
      .formatToParts(at)
      .find((p) => p.type === "timeZoneName")?.value;
    return name ?? tz;
  } catch {
    return tz;
  }
}

/** The zone's UTC offset at `at`, as Intl writes it ("GMT-7"), or "" if unknown. */
function utcOffset(tz: string, at: Date): string {
  try {
    return (
      new Intl.DateTimeFormat("en-US", { timeZone: tz, timeZoneName: "shortOffset" })
        .formatToParts(at)
        .find((p) => p.type === "timeZoneName")?.value ?? ""
    );
  } catch {
    return "";
  }
}

/** Whether the zone changes its clocks during the year (Los Angeles does, Colombo does not). */
export function observesDaylightSaving(tz: string, year: number = new Date().getFullYear()): boolean {
  const winter = utcOffset(tz, new Date(Date.UTC(year, 0, 15, 12)));
  const summer = utcOffset(tz, new Date(Date.UTC(year, 6, 15, 12)));
  return winter !== "" && summer !== "" && winter !== summer;
}

/**
 * A name for the zone that holds all year, for a setting rather than a moment:
 * "PT" for Los Angeles (not PDT in summer and PST in winter), "IST" for Colombo.
 */
export function zoneNameAllYear(tz: string): string {
  if (!observesDaylightSaving(tz)) return zoneAbbreviation(tz);
  try {
    const name = new Intl.DateTimeFormat("en-US", { timeZone: tz, timeZoneName: "shortGeneric" })
      .formatToParts(new Date())
      .find((p) => p.type === "timeZoneName")?.value;
    return name ?? tz;
  } catch {
    return tz;
  }
}


/**
 * An instant broken into the calendar date and minutes-past-midnight that a
 * reader in `tz` would see.
 *
 * Everything the ladder does -- placing a block, splitting one at midnight,
 * deciding which day it belongs on -- is arithmetic on these two numbers, so
 * doing the conversion once here is what lets the whole view switch clock
 * without any other code knowing about time zones.
 */
export function partsInZone(iso: string, tz: string): { date: string; minutes: number } {
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: tz,
    hour12: false,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  })
    .formatToParts(new Date(iso))
    .filter((p) => p.type !== "literal");
  const p = Object.fromEntries(parts.map((x) => [x.type, x.value])) as Record<string, string>;
  return {
    date: `${p.year}-${p.month}-${p.day}`,
    // Intl renders midnight as 24 in some locales; fold it back to 0.
    minutes: (Number(p.hour) % 24) * 60 + Number(p.minute),
  };
}

/** Minutes a zone's clock is ahead of UTC at an instant (IST +330, PDT -420). */
export function utcOffsetMinutes(tz: string, at: Date): number {
  const local = partsInZone(at.toISOString(), tz);
  const [y, m, d] = local.date.split("-").map(Number);
  const wall = Date.UTC(y, m - 1, d, 0, local.minutes);
  const utc = Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate(), at.getUTCHours(), at.getUTCMinutes());
  return Math.round((wall - utc) / 60_000);
}

/** The clocks Today can always be read on: the Sri Lankan day's and the
 *  Americas day's. Americas regular hours are 08:00-18:00 on this PDT clock,
 *  all year. */
export const TODAY_FIXED_CLOCKS: readonly { value: string; label: string }[] = [
  { value: "Asia/Colombo", label: "IST" },
  { value: "Etc/GMT+7", label: "PDT" },
];

/**
 * Today's clock picker, and the clock it opens on, for a reader whose CSM
 * profile names a time zone.
 *
 * A profile zone on the same clock as IST or PDT right now (Asia/Kolkata;
 * America/Los_Angeles while the US is on summer time) opens on that option,
 * rather than adding a second entry that reads the same. Any other zone, or a
 * Pacific one once the US is on winter time (PST), keeps its real local clock
 * as an option of its own, first and selected.
 */
export function todayClockOptions(
  profileTz: string,
  at: Date,
): { options: readonly { value: string; label: string }[]; initial: string } {
  let offset: number | undefined;
  try {
    offset = utcOffsetMinutes(profileTz, at);
  } catch {
    offset = undefined;
  }
  const same = TODAY_FIXED_CLOCKS.find(
    (o) => o.value === profileTz || (offset !== undefined && utcOffsetMinutes(o.value, at) === offset),
  );
  if (same) return { options: TODAY_FIXED_CLOCKS, initial: same.value };
  return {
    options: [{ value: profileTz, label: `${zoneAbbreviation(profileTz, at)} (your profile)` }, ...TODAY_FIXED_CLOCKS],
    initial: profileTz,
  };
}

/** A rota day as YYYY-MM-DD, in the reader's own clock. */
export function toIsoDate(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

export function addDays(d: Date, n: number): Date {
  const out = new Date(d);
  out.setDate(out.getDate() + n);
  return out;
}

/** Whether a day is a special rotation day for a zone: a plain answer for
 *  the day, or one per zone (only the zones of the rota that has the span). */
export type SpecialFor = boolean | ((zoneCode: string) => boolean);

function specialAt(special: SpecialFor, zoneCode: string | undefined): boolean {
  if (!zoneCode) return false;
  return typeof special === "function" ? special(zoneCode) : special;
}

/** Is this window worked on this day at all? Its `day_scope` decides, with a
 *  special rotation day counted as a weekend for the rota's zoned windows --
 *  the server's `team_schedule_shift_works_on`, which `ApplyRange` follows. */
export function windowWorkedOn(shift: ScheduleShift, iso: string, special: SpecialFor = false): boolean {
  const d = new Date(`${iso}T00:00:00`);
  const weekend = d.getDay() === 0 || d.getDay() === 6 || specialAt(special, shift.zoneCode);
  if (shift.dayScope === "WEEKEND") return weekend;
  if (shift.dayScope === "WEEKDAY") return !weekend;
  return true;
}

/** One write of a Clear over a span: the days `from`..`to` get `code` ("" empties them). */
export interface ClearRun {
  code: string;
  from: string;
  to: string;
}

/**
 * What Clear writes over a span, a run of days at a time. A span that starts
 * on a weekend is emptied ("" over it, as before the special rotation).
 * Otherwise a day the standing window is worked on goes back to it, a special
 * rotation day the window is not worked on (a zoned window such as SRE regular
 * hours) is emptied, and a plain weekend keeps the standing code, which the
 * server skips, so its turns are left alone. Consecutive days with the same
 * answer share one run; a span that needs only one answer is one run.
 */
export function clearRuns(
  baseCode: string,
  base: ScheduleShift | undefined,
  from: string,
  to: string,
  specialDay: (iso: string, zoneCode?: string) => boolean,
): ClearRun[] {
  if (!baseCode || !base) return [{ code: baseCode, from, to }];
  if (isWeekend(new Date(`${from}T00:00:00`))) return [{ code: "", from, to }];
  const runs: ClearRun[] = [];
  for (let d = new Date(`${from}T00:00:00`); toIsoDate(d) <= to; d = addDays(d, 1)) {
    const iso = toIsoDate(d);
    const emptied = !windowWorkedOn(base, iso, (zone) => specialDay(iso, zone)) && specialAt((zone) => specialDay(iso, zone), base.zoneCode);
    const code = emptied ? "" : baseCode;
    const last = runs[runs.length - 1];
    if (last && last.code === code) last.to = iso;
    else runs.push({ code, from: iso, to: iso });
  }
  return runs;
}

/** The Monday of the week containing `d`. Weeks run Monday to Sunday here,
 *  which is how the rota is planned and how the roster sheet reads. */
export function mondayOf(d: Date): Date {
  const out = new Date(d);
  const dow = (out.getDay() + 6) % 7;
  out.setDate(out.getDate() - dow);
  out.setHours(0, 0, 0, 0);
  return out;
}

export function isWeekend(d: Date): boolean {
  return d.getDay() === 0 || d.getDay() === 6;
}

/** Whether the rota runs its special rotation (Day/Night, as at a weekend) on iso. */
export function specialOn(rota: ScheduleRota | undefined, iso: string): boolean {
  const from = rota?.specialStartsOn;
  return Boolean(from && iso >= from && (!rota?.specialEndsOn || iso <= rota.specialEndsOn));
}

const DOW_SHORT = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

/** Monday-first weekday name, matching how the week grid is laid out. */
export function shortDayName(d: Date): string {
  return DOW_SHORT[(d.getDay() + 6) % 7];
}

/**
 * The calendar day an instant falls on, as the reader's clock sees it:
 * "Thu 24 Sep 2026".
 *
 * A card that runs past midnight used to say only "started 21:00 yesterday".
 * "Yesterday" is relative to the day being looked at, not to today, so on any
 * view but the current one it quietly means the wrong thing -- and on a page
 * where the reader can also change timezone, "yesterday" can move under them.
 * The date says it outright.
 */
export function dayLabel(iso: string, tz?: string): string {
  const zone = tz ?? Intl.DateTimeFormat().resolvedOptions().timeZone;
  const [y, m, d] = partsInZone(iso, zone).date.split("-").map(Number);
  // Built as a local calendar date on purpose: the zone conversion already
  // happened above, and re-applying one here would shift it back.
  //
  // The locale is pinned rather than taken from the browser. This rota is read
  // in Colombo, São Paulo and the US, where a numeric date is genuinely
  // ambiguous -- 09/10 is two different days depending on who is reading it --
  // and a card that says when a night shift started cannot afford that. Day,
  // abbreviated month, year reads the same everywhere.
  return new Date(y, m - 1, d).toLocaleDateString("en-GB", {
    weekday: "short",
    day: "numeric",
    month: "short",
    year: "numeric",
  });
}

/** An instant as HH:MM on the clock the reader has picked. */
export function timeOf(iso: string, tz?: string): string {
  const { minutes } = partsInZone(iso, tz ?? Intl.DateTimeFormat().resolvedOptions().timeZone);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(Math.floor(minutes / 60))}:${p(minutes % 60)}`;
}

/** Minutes from the reader's midnight, for placing a block on the day ladder. */
export function minutesOfDay(iso: string): number {
  const d = new Date(iso);
  return d.getHours() * 60 + d.getMinutes();
}

/**
 * How a block should be drawn on a given day's ladder.
 *
 * A window that crosses midnight belongs to the day its crew was rostered for,
 * but it has to appear on both: as a block running off the bottom of the first
 * day, and as one arriving at the top of the next. `startMin`/`endMin` are
 * clamped to the day being drawn, and the flags say which edge was cut so the
 * card can say "runs to 06:00 tomorrow" or "started 21:00 yesterday".
 */
export interface LadderPlacement {
  startMin: number;
  endMin: number;
  continuesNextDay: boolean;
  startedPreviousDay: boolean;
}

export function placeOnDay(
  a: ScheduleAssignment,
  day: Date,
  tz?: string,
): LadderPlacement | null {
  const zone = tz ?? Intl.DateTimeFormat().resolvedOptions().timeZone;
  const target = toIsoDate(day);
  const start = partsInZone(a.startsAt, zone);
  const end = partsInZone(a.endsAt, zone);

  const startsToday = start.date === target;
  const endsToday = end.date === target;
  // A block that neither starts nor ends today can still cover it end to end
  // -- a long night window viewed from a clock far enough west.
  const spansToday = start.date < target && end.date > target;

  if (!startsToday && !endsToday && !spansToday) return null;
  // A window ending exactly at midnight belongs to the day it worked, not to
  // the empty minute after it.
  if (endsToday && !startsToday && !spansToday && end.minutes === 0) return null;

  const startMin = startsToday ? start.minutes : 0;
  const endMin = endsToday && !spansToday ? end.minutes : 1440;

  return {
    startMin,
    endMin: Math.max(endMin, startMin + 1),
    continuesNextDay: !endsToday || spansToday,
    startedPreviousDay: !startsToday,
  };
}

/** Is this instant inside the block? Drives the now-line and "on duty". */
export function isLive(a: ScheduleAssignment, at: Date = new Date()): boolean {
  return new Date(a.startsAt) <= at && at < new Date(a.endsAt);
}

/** Group assignments by a key, preserving the order they arrived in. */
export function groupBy<T>(rows: T[], key: (row: T) => string): Map<string, T[]> {
  const out = new Map<string, T[]>();
  for (const row of rows) {
    const k = key(row);
    const bucket = out.get(k);
    if (bucket) bucket.push(row);
    else out.set(k, [row]);
  }
  return out;
}

/** Index the shift catalogue by code, so a row can find its own window. */
export function shiftsByCode(shifts: ScheduleShift[]): Map<string, ScheduleShift> {
  return new Map(shifts.map((s) => [s.code, s]));
}

/** Initials for an avatar, from a display name. */
export function initialsOf(name: string): string {
  // Words only: a numbering suffix ("Engineer 11") is not an initial, and
  // made every numbered account read "A1".
  const words = stripStaffNameMarker(name).split(/\s+/).filter(Boolean);
  const parts = words.filter((w) => !/^\d+$/.test(w));
  if (parts.length === 0) return words.length ? words[0].slice(0, 2).toUpperCase() : "?";
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  // Only ever the first two real words -- first name, last name -- never
  // whatever comes after. More defensive than stripStaffNameMarker alone:
  // it keeps the avatar clean against any OTHER trailing marker/icon this
  // codebase doesn't yet know to recognize too, not just the ones matched
  // above, since a third (or later) word is never looked at at all.
  return (parts[0][0] + parts[1][0]).toUpperCase();
}

/**
 * Is this window a rotation, or just ordinary working hours?
 *
 * "Who else is on with me" means the people holding a rotation -- the morning
 * slot, the evening slot, the night, an escalation tier. Everyone else is at
 * their desk between nine and six, which is most of the team and tells a
 * reader nothing about cover.
 */
export function isRotationShift(shift: ScheduleShift | undefined): boolean {
  if (!shift) return false;
  return shift.isRotation;
}

/**
 * Should this window appear in "who else is on with me"?
 *
 * Regular hours are out, because on a normal weekday that is most of the team.
 * So is the Americas night cover: that team works its own standing shift every
 * day rather than taking a turn in the ABT rotation, so listing all twelve of
 * them under every CRE engineer's week says nothing about who is sharing the
 * rota with them.
 */
export function isPeerRotation(shift: ScheduleShift | undefined): boolean {
  return isRotationShift(shift);
}

/**
 * The key two windows share when they are the same working day and differ
 * only in which team works it.
 *
 * Regular hours and the India region shift are both 09:00-18:00, authored in
 * the same zone, worked on the same days -- the code says which team, not a
 * different set of hours. Anywhere the rota is shown grouped by team, listing
 * them apart says nothing the team names do not already say, and costs the
 * reader a second card to cross-reference.
 *
 * Only standing windows fold. A rotation is a turn somebody takes rather than
 * when their team works, and being on call or on an escalation tier is not a
 * fact about which team you are on -- a team list cannot carry either, so
 * those keep their own identity however their hours line up.
 */
export function standingWindowKey(shift: ScheduleShift | undefined, fallback: string): string {
  if (!shift || shift.isRotation || shift.isOnCall || shift.isEscalation) return fallback;
  return [
    "window",
    shift.family,
    shift.startMinute,
    shift.endMinute,
    shift.authoringTimeZone,
    shift.dayScope,
  ].join(":");
}

/**
 * The rotation a standing window is stored on the hours of, on a weekday or a
 * weekend: AEST regular hours sit on the Morning rotation's 06:00-09:00, so
 * the people on them are listed with that rotation (tagged with their own
 * window), not as a window of their own. Same family, same hours on the same
 * clock, a plain turn (not on-call, not escalation) worked on that kind of day. Undefined for a
 * rotation, or a standing window no rotation shares its hours with.
 */
export function rotationHostOf(
  window: ScheduleShift | undefined,
  shifts: Iterable<ScheduleShift>,
  weekend: boolean,
): ScheduleShift | undefined {
  if (!window || window.isRotation) return undefined;
  for (const s of shifts) {
    if (
      s.isRotation &&
      !s.isOnCall &&
      !s.isEscalation &&
      s.family === window.family &&
      // Minutes are on the window's own clock: the same numbers on another
      // clock are other hours.
      s.authoringTimeZone === window.authoringTimeZone &&
      s.startMinute === window.startMinute &&
      s.endMinute === window.endMinute &&
      (s.dayScope === "ANY" || (s.dayScope === "WEEKEND") === weekend)
    ) {
      return s;
    }
  }
  return undefined;
}

/** One zone's row of the escalation grid: which window each tier goes on. */
export interface EscalationRow {
  zoneCode: string;
  /** What the zone is called on this kind of day -- "TZ1+2" at the weekend,
   *  when TZ1 and TZ2 are one crew -- see zoneLabelOn. */
  label: string;
  tiers: { tier: ScheduleTier; shift?: ScheduleShift }[];
}

const ESCALATION_TIERS: ScheduleTier[] = ["L1", "L2", "L3"];

/**
 * The escalation grid a lead picks from: every zone worked on this kind of day
 * (weekday or weekend), and L1, L2 and L3 in each.
 *
 * A tier goes on the zone's window that fixes that tier where there is one
 * (TZ1's own L1 window), else on the zone's escalation window that leaves the
 * tier to the person (SRE_TZ1, SRE_TZ3). A tier with neither is left without
 * a window, and the picker shows it unavailable rather than guessing one.
 */
export function escalationGrid(shifts: ScheduleShift[], iso: string, special: SpecialFor = false): EscalationRow[] {
  const d = new Date(`${iso}T00:00:00`);
  const weekendDay = d.getDay() === 0 || d.getDay() === 6;
  // A special day is a weekend only for the special rota's own zones.
  const weekendIn = (zoneCode: string | undefined) => weekendDay || specialAt(special, zoneCode);
  const worked = (s: ScheduleShift) =>
    s.dayScope === "ANY" || (s.dayScope === "WEEKEND") === weekendIn(s.zoneCode);
  const esc = shifts.filter((s) => s.isEscalation && s.zoneCode && worked(s));
  const zones = [...new Set(esc.map((s) => s.zoneCode as string))].sort();
  return zones.map((zoneCode) => {
    const here = esc.filter((s) => s.zoneCode === zoneCode).sort((a, b) => a.sortOrder - b.sortOrder);
    return {
      zoneCode,
      // the weekend crew's own name where it has one ("TZ1+2"), else the
      // zone with its rotation ("Moesif Day"; SRE's zones keep their codes)
      label: (() => {
        const crew = zoneLabelOn(shifts, zoneCode, weekendIn(zoneCode));
        return crew !== zoneDisplayName(zoneCode) ? crew : rotaZoneName(shifts, zoneCode);
      })(),
      tiers: ESCALATION_TIERS.map((tier) => ({
        tier,
        shift: here.find((s) => s.tier === tier) ?? here.find((s) => !s.tier),
      })),
    };
  });
}

/** Which zone and tier an escalation turn is, where it is one. */
export interface EscalationTurn {
  zoneCode: string;
  tier: ScheduleTier;
  weekend: boolean;
}

/**
 * The zone and tier an assignment holds, if it is an escalation turn at all.
 *
 * The tier is the assignment's own, else the window's (TZ1's own L1 window
 * fixes it). A turn on a zone's shared escalation window with no tier is not
 * a turn -- see isTierlessEscalation -- and comes back null here.
 */
export function escalationTurnOf(
  a: ScheduleAssignment,
  shifts: Map<string, ScheduleShift>,
): EscalationTurn | null {
  const sh = shifts.get(a.shiftCode);
  const zoneCode = a.zoneCode ?? sh?.zoneCode;
  const tier = a.tier ?? sh?.tier;
  if (!sh?.isEscalation || !zoneCode || !tier) return null;
  return { zoneCode, tier, weekend: sh.dayScope === "WEEKEND" };
}

/**
 * A TZ1 or TZ2 turn a lead set by hand, kept on a special rotation weekday,
 * as the Day crew turn it stands in for: the generator treats it as filling
 * its team's Day slot for that tier (`saasClashesWithHand`), so the views
 * count it there instead of leaving the Day slot empty. A generated row, an
 * ordinary day or a weekend gets null: there such a row covers only its own
 * hours.
 */
export function specialDayStandIn(
  a: ScheduleAssignment,
  shifts: Map<string, ScheduleShift>,
  iso: string,
  special: boolean,
): EscalationTurn | null {
  const dow = new Date(`${iso}T00:00:00`).getDay();
  if (!special || dow === 0 || dow === 6 || a.source === "GENERATED") return null;
  const sh = shifts.get(a.shiftCode);
  const zone = a.zoneCode ?? sh?.zoneCode;
  if (!sh || sh.family !== "SRE" || !sh.isEscalation || sh.dayScope !== "WEEKDAY" || (zone !== "TZ1" && zone !== "TZ2")) {
    return null;
  }
  const day = [...shifts.values()].find(
    (s) => s.family === "SRE" && s.isEscalation && !s.tier && s.zoneCode && s.dayScope === "WEEKEND" && !s.sharedAcrossTeams,
  );
  const tier = a.tier ?? sh.tier ?? "L1";
  return day?.zoneCode ? { zoneCode: day.zoneCode, tier, weekend: true } : null;
}

/**
 * No tier on a zone's shared escalation window. That is what "works this
 * zone, is not on the escalation rota" looks like -- the zone's regular hours
 * -- so the views read it as that rather than as a turn missing its tier.
 * New ones cannot be written any more; this is for rows written before.
 */
export function isTierlessEscalation(a: ScheduleAssignment, shifts: Map<string, ScheduleShift>): boolean {
  const sh = shifts.get(a.shiftCode);
  return Boolean(sh?.isEscalation && (a.zoneCode ?? sh.zoneCode) && !a.tier && !sh.tier);
}

/**
 * What a zone is called on a weekday or at the weekend.
 *
 * At the weekend TZ1 and TZ2 are one crew, carried under TZ1, and the
 * catalogue's window for it says so in its short code ("TZ1+2"). Once SaaS
 * SRE's weekend is Day/Night, its two weekend windows (SRE_WE_DAY in TZ1,
 * SRE_WE_NIGHT in TZ3) are short-coded "Day" and "Night", and those name the
 * lanes instead. So the name is read off the zone's own escalation window for
 * that kind of day -- the one that leaves the tier open -- rather than written
 * down here, and a weekday, or a zone with no such window, is simply its code.
 */
/** The zone's own weekend escalation window, the one that leaves the tier open. */
function weekendWindowOf(
  shifts: ScheduleShift[] | Map<string, ScheduleShift>,
  zoneCode: string,
): ScheduleShift | undefined {
  const list = Array.isArray(shifts) ? shifts : [...shifts.values()];
  return list.find(
    (s) => s.isEscalation && !s.tier && s.zoneCode === zoneCode && s.dayScope === "WEEKEND",
  );
}

/**
 * The hover text of a weekend zone column whose name differs from the
 * weekday's: why TZ1+2 is one column, or the hours of a Day / Night weekend
 * window ("Day: Weekend Day, 06:00–18:00"). None when the name is the zone's.
 */
export function weekendZoneTitle(
  shifts: ScheduleShift[] | Map<string, ScheduleShift>,
  zoneCode: string,
): string | undefined {
  const name = zoneLabelOn(shifts, zoneCode, true);
  if (name === zoneLabelOn(shifts, zoneCode, false)) return undefined;
  const own = weekendWindowOf(shifts, zoneCode);
  if (!own || !WEEKEND_CREW_NAMES.has(name)) return `${name}: TZ1 and TZ2 are one crew at the weekend`;
  const hhmm = (m: number) =>
    `${String(Math.floor((m % 1440) / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
  return `${name}: ${own.label}, ${hhmm(own.startMinute)}–${hhmm(own.endMinute)}`;
}

/** Short codes a weekend window's crew is named by (SaaS SRE's Day/Night weekend). */
const WEEKEND_CREW_NAMES = new Set(["Day", "Night"]);

/** One crew of SaaS SRE's weekend: what the roster calls it and its hours (HH:MM, local to the rota). */
export interface WeekendCrew {
  name: string;
  from: string;
  to: string;
}

function hhmm(minute: number): string {
  const m = ((minute % 1440) + 1440) % 1440;
  return `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
}

/**
 * SaaS SRE's weekend crews as the catalogue serves them -- the ones a special
 * rotation day runs: the per-team Day window (SRE_WE_TZ1, or SRE_WE_DAY) and
 * the night crew shared across teams (SRE_TZ3, or SRE_WE_NIGHT). Named as the
 * roster names them ("TZ1+2" / "TZ3", or "Day" / "Night"). Undefined when the
 * catalogue has neither.
 */
export function saasWeekendCrews(
  shifts: ScheduleShift[] | Map<string, ScheduleShift>,
): { day: WeekendCrew; night: WeekendCrew } | undefined {
  const list = (Array.isArray(shifts) ? shifts : [...shifts.values()]).filter(
    (s) => s.family === "SRE" && s.isEscalation && !s.tier && s.zoneCode,
  );
  const day = list.find((s) => s.dayScope === "WEEKEND" && !s.sharedAcrossTeams);
  const nights = list.filter((s) => s.sharedAcrossTeams && s.dayScope !== "WEEKDAY");
  // A weekend-only night (SRE_WE_NIGHT) over one that runs every night (SRE_TZ3).
  const night = nights.find((s) => s.dayScope === "WEEKEND") ?? nights[0];
  if (!day || !night) return undefined;
  const crew = (s: ScheduleShift): WeekendCrew => ({
    name: zoneLabelOn(list, s.zoneCode as string, true),
    from: hhmm(s.startMinute),
    to: hhmm(s.endMinute),
  });
  return { day: crew(day), night: crew(night) };
}



export function zoneLabelOn(
  shifts: ScheduleShift[] | Map<string, ScheduleShift>,
  zoneCode: string,
  weekend: boolean,
  special: SpecialFor = false,
): string {
  // A special rotation day is named as a weekend is: "TZ1+2" / "TZ3" on the
  // TZ weekend, "Day" / "Night" once SaaS SRE's weekend is Day/Night -- for
  // the special rota's own zones only.
  if (!weekend && !specialAt(special, zoneCode)) return zoneDisplayName(zoneCode);
  const own = weekendWindowOf(shifts, zoneCode);
  // Only a short code that extends the zone's own ("TZ1" -> "TZ1+2"), or a
  // weekend crew's Day / Night, names the crew; anything else ("L1") is the
  // chip, not a zone name.
  const code = own?.shortCode;
  const namesCrew =
    !!code && ((code !== zoneCode && code.startsWith(zoneCode)) || WEEKEND_CREW_NAMES.has(code));
  return namesCrew ? (code as string) : zoneDisplayName(zoneCode);
}

/**
 * What a zone is called on screen. SaaS SRE's zones are their codes (TZ1); a
 * rotation's Day and Night zones are coded per product (MOE_D, MOE_N) so the
 * codes stay unique, but within one rota "Day" and "Night" is all there is to
 * say -- the rota is already named by the picker above the card.
 */
export function zoneDisplayName(zoneCode: string): string {
  if (/_D$/.test(zoneCode)) return "Day";
  if (/_N$/.test(zoneCode)) return "Night";
  return zoneCode;
}

/**
 * A rotation's zone named with its rotation -- "Asgardeo Day", "IaaS Night" --
 * read off the zone's own escalation window ("Asgardeo day escalation"), for
 * a view that can show several rotations' rows at once. SRE's time zones keep
 * their codes.
 */
export function rotaZoneName(
  shifts: ScheduleShift[] | Map<string, ScheduleShift>,
  zoneCode: string,
): string {
  const short = zoneDisplayName(zoneCode);
  if (short === zoneCode) return zoneCode;
  const list = Array.isArray(shifts) ? shifts : [...shifts.values()];
  const own = list.find((s) => s.isEscalation && s.zoneCode === zoneCode);
  const product = own?.label.replace(/\s+(day|night)?\s*escalation$/i, "").trim();
  return product ? `${product} ${short}` : short;
}

/**
 * The month roster's sub-column a zone falls in. A rotation's Day and Night
 * zones share the roster's Day and Night columns, whichever rotation they
 * belong to -- every SME rotation is a Day and a Night -- so a roster of
 * several rotations still reads two columns a day; SRE's time zones keep one
 * column each.
 */
export function zoneColumnOf(zoneCode: string): string {
  return zoneDisplayName(zoneCode);
}

/**
 * Whether a family's views are narrowed to one rota at a time. SRE is, once it
 * runs more than one: SaaS works TZ1-TZ3 and IaaS a Day and a Night, and a
 * grid drawn for both would give each the other's columns. SME never is:
 * every SME rotation is a Day and a Night, so they all share one grid (see
 * zoneColumnOf), and narrowing it to the first rotation left every other SME
 * team's people on the roster with none of their rota.
 */
export function narrowsToOneRota(family: RotaFamily, rotaCount: number): boolean {
  return rotaCount > 1 && family !== "SME";
}

/**
 * The rotas of a narrowed family (see narrowsToOneRota) a reader is shown.
 *
 * My week, This week and the roster are planning views of the reader's own
 * rota: a SaaS engineer plans with Apollo, Artemis and the TZ3 night crew, and
 * has no use for IaaS's Day and Night beside them, nor an IaaS engineer for
 * SaaS's. So on those views a reader gets their own rota, and any rota they
 * edit -- a lead, a rota marker, an SRE rota admin across both.
 *
 * Not a permission: Today and Case Paging still show every rota, because who
 * is covering right now is everybody's question, and the server answers reads
 * the same as before. A reader who may cross groups (a manager, Today, This
 * week opened from Case Paging) gets every rota.
 *
 * A reader whose team runs no rota yet (PaaS) is shown none, rather than
 * another sub-team's. One the page cannot place at all -- no team on their
 * profile and nothing they edit -- keeps every rota, as before, rather than
 * being locked into one that may not be theirs.
 */
export function rotasForReader(reader: {
  familyRotas: readonly string[];
  crosses: boolean;
  ownRota?: string;
  ownTeamKnown: boolean;
  editRotas: readonly string[];
}): string[] {
  const { familyRotas, crosses, ownRota, ownTeamKnown, editRotas } = reader;
  if (crosses) return [...familyRotas];
  const theirs = familyRotas.filter((code) => code === ownRota || editRotas.includes(code));
  if (theirs.length > 0) return theirs;
  return ownTeamKnown ? [] : [...familyRotas];
}


/** The kinds a lead may mark somebody away for on one rota: leave, and the
 *  time allocations that rota uses.
 *
 *  CRE and SRE allocate time to different things -- RnD is SRE's, Migration
 *  is CRE's -- so each is offered only its own, plus what both share (every
 *  kind of leave, Allo-INT, Allo-EXT, the Brazil rotation). EXCLUDED, off
 *  the rota entirely, is not a lead's to set from a cell, and a retired kind
 *  is served only so the days already marked with it keep their label. */
/** The half-day leave kinds (0234): still a day off the rota, but which
 *  half is shown -- beside the name on the Day view's Leave card, and always
 *  in the roster's legend. */
export const HALF_DAY_LEAVE_CODES: ReadonlySet<string> = new Set(["HALF_DAY_LEAVE_MORNING", "HALF_DAY_LEAVE_EVENING"]);

export function kindsOfferedOn(
  kinds: readonly ScheduleAbsenceKind[],
  family: RotaFamily,
): ScheduleAbsenceKind[] {
  return kinds.filter(
    (k) =>
      (k.bucket === "LEAVE" || k.bucket === "ALLOCATION") &&
      !k.retired &&
      (!k.family || k.family === family) &&
      // A tag that moves somebody to another team is not time away: it is
      // offered as the move it is -- see movesOfferedOn -- or, where it is
      // worked as that team's normal hours, as those hours (moveKindFor).
      !k.movesToTeamKey,
  );
}

/**
 * The moves a lead can make from a cell: tags that move somebody to another
 * team for a span ("Move to Migration"), on this rota. A move worked as that
 * team's normal hours is offered as those hours instead -- Americas cover, not
 * "Move to Americas" -- since that is how a lead thinks of it.
 */
export function movesOfferedOn(
  kinds: readonly ScheduleAbsenceKind[],
  family: RotaFamily,
): ScheduleAbsenceKind[] {
  return kinds.filter(
    (k) =>
      Boolean(k.movesToTeamKey) &&
      !k.retired &&
      (!k.family || k.family === family) &&
      !(k.worksRotaThere && k.showsAsShiftCode),
  );
}

/**
 * The tag picking `shiftCode` for somebody on `teamKey` stands for, where it
 * stands for one: a window that is another team's normal hours -- Americas
 * cover, the Americas team's -- picked for somebody who is not on that team
 * moves them there for the days picked (the Brazil rotation). The server then
 * writes the window as real shifts on that team for each of those days.
 * Undefined for everyone already on that team, and for every other window.
 */
export function moveKindFor(
  kinds: readonly ScheduleAbsenceKind[],
  shiftCode: string,
  teamKey: string,
): ScheduleAbsenceKind | undefined {
  return kinds.find(
    (k) =>
      k.worksRotaThere &&
      !k.retired &&
      k.showsAsShiftCode === shiftCode &&
      Boolean(k.movesToTeamKey) &&
      k.movesToTeamKey?.toLowerCase() !== teamKey.toLowerCase(),
  );
}

/** How many months the roster can show at once. */
export type RosterSpan = 1 | 3 | 6;

/** Days either side of the selected day for each span: a span is centred on
 *  the day the reader is looking at (today, until they move it), not a run of
 *  calendar months. One month is two weeks either way; three and six are a
 *  month and a half and three months either way. */
export const ROSTER_SPAN_HALF_DAYS: Record<RosterSpan, number> = { 1: 14, 3: 45, 6: 91 };

/** The first and last day the roster shows around `anchor`. */
export function rosterRange(anchor: Date, span: RosterSpan): { start: Date; end: Date } {
  const day = new Date(anchor.getFullYear(), anchor.getMonth(), anchor.getDate());
  const half = ROSTER_SPAN_HALF_DAYS[span];
  return { start: addDays(day, -half), end: addDays(day, half) };
}

/** A range cut into the calendar months it touches, each clipped to the
 *  range: the shape the rota is fetched in. A turn belongs to one rota day, so
 *  the pieces never overlap; the whole months in the middle keep the same
 *  query key as the reader steps a day, so only the two ends are re-read. */
export function monthPieces(start: Date, end: Date): { from: string; to: string }[] {
  const out: { from: string; to: string }[] = [];
  let y = start.getFullYear();
  let m = start.getMonth();
  const last = toIsoDate(end);
  const first = toIsoDate(start);
  for (;;) {
    const monthFrom = toIsoDate(new Date(y, m, 1));
    const monthTo = toIsoDate(new Date(y, m + 1, 0));
    if (monthFrom > last) break;
    out.push({ from: monthFrom < first ? first : monthFrom, to: monthTo > last ? last : monthTo });
    m += 1;
    if (m === 12) {
      m = 0;
      y += 1;
    }
  }
  return out;
}

/** The rota a reader belongs to, for deciding what the page shows them.
 *
 *  Their team says it where they have one. A rota admin holds no team, but
 *  runs one group's rota all the same, and reads that group's views as their
 *  own and the other group's Today only. Two things can say which group:
 *
 *   - the cre_rota_admin / sre_rota_admin role, where the sign-in carries it
 *     (matched on the part after any namespace, "x.cre_rota_admin");
 *   - the teams they may edit, which the server grants a rota admin as every
 *     team of their group -- the only signal when the sign-in carries only
 *     its groups, not the portal's own roles.
 *
 *  Both roles, or editable teams spanning both groups, or none of it, is
 *  nobody's group: a manager, who sees both groups everywhere. */
export function readerFamily(
  teamFamily: string | undefined | null,
  roles: readonly string[] | undefined | null,
  editableFamilies: readonly string[] = [],
): RotaFamily | undefined {
  const f = teamFamily?.toUpperCase();
  if (f) return familyOfType(f);
  const held = new Set((roles ?? []).map((r) => r.toLowerCase().replace(/^.*\./, "")));
  const admin = (["CRE", "SRE", "SME"] as const).filter((x) => held.has(`${x.toLowerCase()}_rota_admin`));
  if (admin.length === 1) return admin[0];
  if (admin.length > 1) return undefined;
  const edits = new Set(editableFamilies.map(familyOfType));
  return edits.size === 1 ? [...edits][0] : undefined;
}

/** The family a team type or family string names: "SRE-ABT" is SRE,
 *  "SME-Moesif" is SME, anything else CRE -- the same rule the server reads
 *  team.type by. */
function familyOfType(type: string): RotaFamily {
  const t = type.toUpperCase();
  if (t.startsWith("SRE")) return "SRE";
  if (t.startsWith("SME")) return "SME";
  return "CRE";
}

/**
 * The groups (CRE, SRE, SME) a reader runs teams in -- as a lead, or as a rota
 * admin of that group -- in the catalogue's order. Somebody who runs teams in
 * more than one group plans more than one rota, so every view offers them the
 * group switch, as it does a manager. Keys the catalogue does not list count
 * for nothing.
 */
export function familiesRun(
  teams: readonly { key: string; family: RotaFamily }[],
  runs: readonly string[],
): RotaFamily[] {
  const mine = new Set(runs.map((k) => k.toLowerCase()));
  const out: RotaFamily[] = [];
  for (const t of teams) {
    if (mine.has(t.key.toLowerCase()) && !out.includes(t.family)) out.push(t.family);
  }
  return out;
}

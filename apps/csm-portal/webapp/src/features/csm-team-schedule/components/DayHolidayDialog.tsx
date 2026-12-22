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

import { useEffect, useId, useLayoutEffect, useRef, useState, type JSX } from "react";
import {
  useAddPublicHolidays,
  usePublicHolidayList,
  useRemovePublicHoliday,
  useRemoveYearEndVacation,
  type ClearedVacation,
} from "../api/usePublicHolidayEditor";
import type { HolidayKind, StoredPublicHoliday } from "../types";
import { MAX_HOLIDAY_TITLE } from "../utils/holidayLines";
import {
  dayHolidayBadge,
  holidayKindColour,
  holidayKindLabel,
  holidayKindOf,
  holidaySourceLabel,
  MAX_VACATION_DAYS,
  shiftIsoDate,
  storedTitlesFor,
  vacationDays,
  vacationRun,
} from "../utils/publicHolidays";

/** What Tab stops on inside the dialog, in document order. */
const FOCUSABLE =
  'button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [href], [tabindex]:not([tabindex="-1"])';

interface DayHolidayDialogProps {
  /** The day clicked, YYYY-MM-DD. */
  date: string;
  /** The holidays stored on that day, every country. */
  holidays: readonly StoredPublicHoliday[];
  /** The countries to offer (stored ones plus Sri Lanka and India). */
  countries: readonly string[];
  /** The header cell clicked, so the dialog grows out of it. */
  anchor?: { top: number; left: number; bottom: number; right: number };
  onClose: () => void;
}

/** Most of the roster is in Sri Lanka, so it is offered first when free. */
const DEFAULT_COUNTRY = "Sri Lanka";

/** The name a year-end vacation day gets unless the reader types another. */
const VACATION_TITLE = "Year-end vacation";

/** How far either side of the day the names already used are read from, so
 *  they can be offered as you type (the list route takes at most 366 days). */
const SUGGESTION_REACH_DAYS = 180;

/** "18 May": the ends of a vacation, in the clear-all button's name. */
function shortDayLabel(iso: string): string {
  const [y, m, d] = iso.split("-").map(Number);
  return new Date(y, m - 1, d).toLocaleDateString("en-GB", { day: "numeric", month: "short" });
}

/** What a whole-vacation clear did, days that were left alone included. */
function clearedNotice({ cleared, skipped }: ClearedVacation, country: string): string {
  if (cleared === 0) return `Nothing was cleared: these days are no longer part of the ${country} vacation.`;
  const done = `Cleared ${cleared} day${cleared === 1 ? "" : "s"} of the ${country} vacation.`;
  if (skipped === 0) return done;
  return `${done} ${skipped} day${skipped === 1 ? " is" : "s are"} no longer part of it and stayed as ${skipped === 1 ? "it was" : "they were"}.`;
}

function dayLabel(iso: string): string {
  const [y, m, d] = iso.split("-").map(Number);
  return new Date(y, m - 1, d).toLocaleDateString("en-GB", {
    weekday: "short",
    day: "numeric",
    month: "short",
    year: "numeric",
  });
}

function isWeekend(iso: string): boolean {
  const [y, m, d] = iso.split("-").map(Number);
  const wd = new Date(y, m - 1, d).getDay();
  return wd === 0 || wd === 6;
}

/**
 * Marks or clears a holiday from the roster's day header, in edit mode, for a
 * portal or rota admin (`canEdit` of `GET /team-schedule/public-holidays`). The
 * same writes as Rota Settings > Public holidays: a day is per country, and the
 * server then tags that country's CRE members on each coming weekday (PH for a
 * public holiday, YE-VAC for the year-end vacation), or takes away the tags
 * nobody touched when it is cleared. A year-end vacation is marked over a range
 * of days in one go. Whoever works is made available by removing the tag from
 * their cell, as before.
 */
export default function DayHolidayDialog({ date, holidays, countries, anchor, onClose }: DayHolidayDialogProps): JSX.Element {
  const add = useAddPublicHolidays();
  const remove = useRemovePublicHoliday();
  const removeAll = useRemoveYearEndVacation();
  const known = usePublicHolidayList(shiftIsoDate(date, -SUGGESTION_REACH_DAYS), shiftIsoDate(date, SUGGESTION_REACH_DAYS));
  const titleId = useId();
  const suggestId = useId();
  const box = useRef<HTMLDivElement>(null);
  const [origin, setOrigin] = useState<string>();

  const taken = new Set(holidays.map((h) => h.country));
  const firstFree =
    (!taken.has(DEFAULT_COUNTRY) && countries.includes(DEFAULT_COUNTRY) ? DEFAULT_COUNTRY : undefined) ??
    countries.find((c) => !taken.has(c)) ??
    countries[0] ??
    DEFAULT_COUNTRY;
  const [country, setCountry] = useState(firstFree);
  const [kind, setKind] = useState<HolidayKind>("PUBLIC_HOLIDAY");
  const [title, setTitle] = useState("");
  const [lastDay, setLastDay] = useState(date);
  const [error, setError] = useState<string>();
  // What the last clear did. The dialog stays open after one, so the next day
  // or country can be cleared without opening it again.
  const [notice, setNotice] = useState<string>();
  const busy = add.isPending || remove.isPending || removeAll.isPending;
  const name = title.trim();
  const vacation = kind === "YEAR_END_VACATION";
  const range = vacation ? vacationDays(date, lastDay) : { days: [date] };
  const days = "days" in range ? range.days : [];
  const canMark = name.length > 0 && name.length <= MAX_HOLIDAY_TITLE && country !== "" && days.length > 0 && !busy;

  const stored = known.data?.holidays ?? [];
  const suggestions = storedTitlesFor(stored, country);
  // The days of the range already stored for the country: they take the new
  // name and kind.
  const inRange = new Set(days);
  const restated = new Set(stored.filter((h) => h.country === country && inRange.has(h.date)).map((h) => h.date));
  if (taken.has(country)) restated.add(date);
  const restatedDays = restated.size;

  useLayoutEffect(() => {
    const el = box.current;
    if (!el || !anchor) return;
    const x = (anchor.left + anchor.right) / 2 - el.offsetLeft;
    const y = (anchor.top + anchor.bottom) / 2 - el.offsetTop;
    setOrigin(`${Math.round(x)}px ${Math.round(y)}px`);
  }, [anchor]);

  // Focus goes in when it opens and back to the header when it closes.
  useEffect(() => {
    const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    box.current?.focus({ preventScroll: true });
    return () => {
      if (before && document.contains(before)) before.focus({ preventScroll: true });
    };
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape") {
        onClose();
        return;
      }
      // Tab goes round inside the dialog, as in the cell picker: the roster
      // behind it is not reachable while it is open.
      if (e.key !== "Tab" || !box.current) return;
      const stops = [...box.current.querySelectorAll<HTMLElement>("*")].filter((el) => el.matches(FOCUSABLE));
      if (stops.length === 0) return;
      const first = stops[0];
      const last = stops[stops.length - 1];
      const here = document.activeElement;
      if (e.shiftKey && (here === first || here === box.current || !box.current.contains(here))) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && (here === last || !box.current.contains(here))) {
        e.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);

  const pickKind = (next: HolidayKind): void => {
    setKind(next);
    // The vacation's usual name is filled in, and taken out again when the
    // reader goes back to a public holiday without changing it.
    if (next === "YEAR_END_VACATION" && name === "") setTitle(VACATION_TITLE);
    if (next === "PUBLIC_HOLIDAY" && name === VACATION_TITLE) setTitle("");
    if (next === "PUBLIC_HOLIDAY") setLastDay(date);
  };

  const mark = (): void => {
    if (!canMark) return;
    setError(undefined);
    setNotice(undefined);
    add.mutate(
      { country, kind, holidays: days.map((d) => ({ date: d, title: name })) },
      {
        onSuccess: () => onClose(),
        onError: (e) => setError(e.message || "The holiday was not saved. Try again."),
      },
    );
  };

  const clear = (h: StoredPublicHoliday): void => {
    setError(undefined);
    setNotice(undefined);
    remove.mutate(
      { country: h.country, date: h.date },
      {
        onSuccess: () => setNotice(`Cleared the ${h.country} holiday.`),
        onError: (e) => setError(e.message || "The holiday was not cleared. Try again."),
      },
    );
  };

  // Clears every day of the vacation the day belongs to (vacationRun), so a
  // two-week break is undone in one go rather than a day at a time.
  const clearVacation = (h: StoredPublicHoliday, run: readonly string[]): void => {
    setError(undefined);
    setNotice(undefined);
    removeAll.mutate(
      { country: h.country, dates: [...run] },
      {
        onSuccess: (done) => setNotice(clearedNotice(done, h.country)),
        onError: (e) => setError(e.message || "The vacation was not cleared. Try again."),
      },
    );
  };

  const tag = vacation ? "Year-end vacation" : "Public holiday";
  const note = vacation
    ? `CRE members in ${country || "that country"} get a Year-end vacation (YE-VAC) tag on each coming weekday of these ${days.length || ""} days, which takes them off the rota. Weekends are marked with no tag. Remove the tag from anyone who works.`
    : isWeekend(date)
      ? "A weekend holiday puts no tag on anyone; it only marks the day."
      : `CRE members in ${country || "that country"} get a Public holiday (PH) tag on this day (if it is still to come), which takes them off the rota. Remove the tag from anyone who works it.`;

  return (
    <div
      className="pk-scrim"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className="picker open dhd"
        ref={box}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        style={origin ? { transformOrigin: origin } : undefined}
      >
        <div className="pk-head">
          <span className="pk-who" id={titleId}>
            <b>Holiday on {dayLabel(date)}</b>
            <small>Every team, for the people of the country chosen</small>
          </span>
          <button type="button" className="pk-x" onClick={onClose} aria-label="Close">
            &times;
          </button>
        </div>

        <div className="dhd-body">
          {holidays.length === 0 ? (
            <p className="dhd-none">Not a holiday in any country.</p>
          ) : (
            <ul className="dhd-list" aria-label="Holidays on this day">
              {holidays.map((h) => {
                // Only a vacation row offers the whole clear: stored is read on its own and
                // may still call a day part of a vacation that this list says is not.
                const run = holidayKindOf(h) === "YEAR_END_VACATION" ? vacationRun(stored, h.country, h.date) : [];
                return (
                  <li key={h.country}>
                    <span className={`chip sm ${holidayKindColour(holidayKindOf(h))}`}>{dayHolidayBadge([h])}</span>
                    <span className="dhd-t">
                      <b>{h.title}</b>
                      <small>
                        {h.country} · {holidayKindLabel(holidayKindOf(h))} · {holidaySourceLabel(h)}
                      </small>
                    </span>
                    {run.length > 1 ? (
                      <button
                        type="button"
                        className="btn sm ghost"
                        disabled={busy}
                        onClick={() => clearVacation(h, run)}
                        aria-label={`Clear all ${run.length} days of the ${h.country} vacation, ${shortDayLabel(run[0])} to ${shortDayLabel(run[run.length - 1])}`}
                        title={`${shortDayLabel(run[0])} to ${shortDayLabel(run[run.length - 1])}`}
                      >
                        Clear all {run.length} days
                      </button>
                    ) : null}
                    <button
                      type="button"
                      className="btn sm ghost"
                      disabled={busy}
                      onClick={() => clear(h)}
                      aria-label={`Clear the ${h.country} holiday`}
                    >
                      Clear
                    </button>
                  </li>
                );
              })}
            </ul>
          )}

          <div className="dhd-kind" role="radiogroup" aria-label="What the day is">
            {(["PUBLIC_HOLIDAY", "YEAR_END_VACATION"] as const).map((k) => (
              <label key={k} className={kind === k ? "on" : undefined}>
                <input
                  type="radio"
                  name={`${titleId}-kind`}
                  value={k}
                  checked={kind === k}
                  onChange={() => pickKind(k)}
                  disabled={busy}
                />
                <span className={`chip sm ${holidayKindColour(k)}`}>{k === "YEAR_END_VACATION" ? "YE-VAC" : "PH"}</span>
                {holidayKindLabel(k)}
              </label>
            ))}
          </div>

          <div className="dhd-add" role="group" aria-label={`Mark as ${tag.toLowerCase()}`}>
            <label className="rrs-field">
              <span>Country</span>
              <select value={country} onChange={(e) => setCountry(e.target.value)} aria-label="Country" disabled={busy}>
                {countries.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
            </label>
            <label className="rrs-field">
              <span>{vacation ? "Name" : "Holiday name"}</span>
              <input
                value={title}
                maxLength={MAX_HOLIDAY_TITLE}
                onChange={(e) => setTitle(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") mark();
                }}
                placeholder={vacation ? VACATION_TITLE : "e.g. Vesak Full Moon Poya Day"}
                aria-label={vacation ? "Name" : "Holiday name"}
                aria-required="true"
                list={suggestions.length > 0 ? suggestId : undefined}
                disabled={busy}
              />
              {suggestions.length > 0 ? (
                <datalist id={suggestId} data-testid="holiday-name-suggestions">
                  {suggestions.map((t) => (
                    <option key={t} value={t} />
                  ))}
                </datalist>
              ) : null}
            </label>
            {vacation ? (
              <>
                <label className="rrs-field">
                  <span>First day</span>
                  <input value={dayLabel(date)} readOnly aria-label="First day" tabIndex={-1} />
                </label>
                <label className="rrs-field">
                  <span>Last day</span>
                  <input
                    type="date"
                    value={lastDay}
                    min={date}
                    max={shiftIsoDate(date, MAX_VACATION_DAYS - 1)}
                    onChange={(e) => setLastDay(e.target.value)}
                    aria-label="Last day"
                    disabled={busy}
                  />
                </label>
              </>
            ) : null}
          </div>

          <p className="cp-help dhd-note">
            {"error" in range ? null : note}
            {restatedDays === 0
              ? ""
              : vacation
                ? ` ${restatedDays} day${restatedDays === 1 ? "" : "s"} already stored for ${country} take${restatedDays === 1 ? "s" : ""} the new name and kind.`
                : ` ${country}'s holiday on this day takes the new name and kind.`}
          </p>

          {"error" in range ? (
            <div className="tf-err" role="alert">
              {range.error}
            </div>
          ) : null}
          {error ? (
            <div className="tf-err" role="alert">
              {error}
            </div>
          ) : null}
          {notice ? (
            <p className="cp-help dhd-done" role="status">
              {notice}
            </p>
          ) : null}
        </div>

        <div className="dhd-foot">
          <button type="button" className="btn sm ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="button" className="btn sm primary" disabled={!canMark} onClick={mark}>
            {add.isPending
              ? "Saving…"
              : vacation
                ? `Mark ${days.length} day${days.length === 1 ? "" : "s"} as year-end vacation`
                : "Mark as holiday"}
          </button>
        </div>
      </div>
    </div>
  );
}

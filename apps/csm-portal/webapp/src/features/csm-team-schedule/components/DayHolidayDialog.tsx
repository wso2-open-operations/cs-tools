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
import { useAddPublicHolidays, useRemovePublicHoliday } from "../api/usePublicHolidayEditor";
import type { StoredPublicHoliday } from "../types";
import { MAX_HOLIDAY_TITLE } from "../utils/holidayLines";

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
 * Marks or clears a public holiday from the roster's day header, in edit mode,
 * for a portal or rota admin (`canEdit` of `GET /team-schedule/public-holidays`).
 * The same writes as Rota Settings > Public holidays, one day at a time: a
 * holiday is per country, and the server then places the Public holiday tag on
 * that country's CRE members (a coming weekday only), or takes away the tags
 * nobody touched when it is cleared. Whoever works that day is made available
 * by removing the tag from their cell, as before.
 */
export default function DayHolidayDialog({ date, holidays, countries, anchor, onClose }: DayHolidayDialogProps): JSX.Element {
  const add = useAddPublicHolidays();
  const remove = useRemovePublicHoliday();
  const titleId = useId();
  const box = useRef<HTMLDivElement>(null);
  const [origin, setOrigin] = useState<string>();

  const taken = new Set(holidays.map((h) => h.country));
  const firstFree =
    (!taken.has(DEFAULT_COUNTRY) && countries.includes(DEFAULT_COUNTRY) ? DEFAULT_COUNTRY : undefined) ??
    countries.find((c) => !taken.has(c)) ??
    countries[0] ??
    DEFAULT_COUNTRY;
  const [country, setCountry] = useState(firstFree);
  const [title, setTitle] = useState("");
  const [error, setError] = useState<string>();
  const busy = add.isPending || remove.isPending;
  const name = title.trim();
  const canMark = name.length > 0 && name.length <= MAX_HOLIDAY_TITLE && country !== "" && !busy;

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
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);

  const mark = (): void => {
    if (!canMark) return;
    setError(undefined);
    add.mutate(
      { country, holidays: [{ date, title: name }] },
      {
        onSuccess: () => onClose(),
        onError: (e) => setError(e.message || "The holiday was not saved. Try again."),
      },
    );
  };

  const clear = (h: StoredPublicHoliday): void => {
    setError(undefined);
    remove.mutate(
      { country: h.country, date: h.date },
      {
        onSuccess: () => onClose(),
        onError: (e) => setError(e.message || "The holiday was not cleared. Try again."),
      },
    );
  };

  const restated = taken.has(country);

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
            <b>Public holiday on {dayLabel(date)}</b>
            <small>Every team, for the people of the country chosen</small>
          </span>
          <button type="button" className="pk-x" onClick={onClose} aria-label="Close">
            &times;
          </button>
        </div>

        <div className="dhd-body">
          {holidays.length === 0 ? (
            <p className="dhd-none">Not a public holiday in any country.</p>
          ) : (
            <ul className="dhd-list" aria-label="Holidays on this day">
              {holidays.map((h) => (
                <li key={h.country}>
                  <span className="chip sm EXC">PH</span>
                  <span className="dhd-t">
                    <b>{h.title}</b>
                    <small>
                      {h.country} ·{" "}
                      {h.source === "MANUAL" ? `By hand${h.updatedBy ? ` (${h.updatedBy})` : ""}` : "From the calendar"}
                    </small>
                  </span>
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
              ))}
            </ul>
          )}

          <div className="dhd-add" role="group" aria-label="Mark as a public holiday">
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
              <span>Holiday name</span>
              <input
                value={title}
                maxLength={MAX_HOLIDAY_TITLE}
                onChange={(e) => setTitle(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") mark();
                }}
                placeholder="e.g. Vesak Full Moon Poya Day"
                aria-label="Holiday name"
                aria-required="true"
                disabled={busy}
              />
            </label>
          </div>

          <p className="cp-help dhd-note">
            {isWeekend(date)
              ? "A weekend holiday puts no tag on anyone; it only marks the day."
              : `CRE members in ${country || "that country"} get a Public holiday tag on this day (if it is still to come), which takes them off the rota. Remove the tag from anyone who works it.`}
            {restated ? ` ${country}'s holiday on this day takes the new name.` : ""}
          </p>

          {error ? (
            <div className="tf-err" role="alert">
              {error}
            </div>
          ) : null}
        </div>

        <div className="dhd-foot">
          <button type="button" className="btn sm ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="button" className="btn sm primary" disabled={!canMark} onClick={mark}>
            {add.isPending ? "Saving…" : "Mark as holiday"}
          </button>
        </div>
      </div>
    </div>
  );
}

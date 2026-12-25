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

import { describe, expect, it } from "vitest";
import type { SchedulePublicHoliday, StoredPublicHoliday } from "../types";
import {
  dayHolidayBadge,
  dayHolidayColour,
  dayHolidayNote,
  HOLIDAY_TAG_KINDS,
  holidayKindColour,
  holidayNote,
  holidaysByPersonAndDay,
  holidaySourceLabel,
  shiftIsoDate,
  storedTitlesFor,
  vacationDays,
  vacationRun,
  withHolidayNote,
} from "./publicHolidays";

const poya: SchedulePublicHoliday = {
  userId: "u1",
  date: "2026-11-24",
  title: "Il Full Moon Poya Day",
  country: "Sri Lanka",
  countrySource: "TEAM",
};

describe("public holidays", () => {
  it("indexes by person and day, so a holiday applies to its own person only", () => {
    const m = holidaysByPersonAndDay([poya, { ...poya, userId: "u2", title: "Guru Nanak Jayanti", country: "India" }]);
    expect(m.get("u1|2026-11-24")?.country).toBe("Sri Lanka");
    expect(m.get("u2|2026-11-24")?.country).toBe("India");
    expect(m.has("u3|2026-11-24")).toBe(false);
  });

  it("adds the holiday to a cell's title, or is the title on an empty cell", () => {
    expect(holidayNote(poya)).toBe("Public holiday: Il Full Moon Poya Day (Sri Lanka)");
    expect(withHolidayNote("Ann · LK", poya)).toBe("Ann · LK · Public holiday: Il Full Moon Poya Day (Sri Lanka)");
    expect(withHolidayNote(undefined, poya)).toBe("Public holiday: Il Full Moon Poya Day (Sri Lanka)");
    expect(withHolidayNote("Ann · LK", undefined)).toBe("Ann · LK");
    expect(withHolidayNote(undefined, undefined)).toBeUndefined();
  });
});

const stored = (over: Partial<StoredPublicHoliday>): StoredPublicHoliday => ({
  country: "Sri Lanka",
  date: "2027-12-24",
  title: "Christmas Eve",
  source: "MANUAL",
  ...over,
});

describe("year-end vacation days", () => {
  it("names a person's year-end vacation day as such", () => {
    expect(holidayNote({ ...poya, title: "Year-end vacation", kind: "YEAR_END_VACATION" })).toBe(
      "Year-end vacation (Sri Lanka)",
    );
    // A different name is still given.
    expect(holidayNote({ ...poya, title: "Company shutdown", kind: "YEAR_END_VACATION" })).toBe(
      "Year-end vacation: Company shutdown (Sri Lanka)",
    );
  });

  it("badges a day YE-VAC only when every stored day is a vacation day", () => {
    const vac = stored({ kind: "YEAR_END_VACATION" });
    expect(dayHolidayBadge([vac])).toBe("YE-VAC");
    expect(dayHolidayBadge([vac, stored({ country: "India", kind: "PUBLIC_HOLIDAY" })])).toBe("PH");
    // An older server sends no kind: a public holiday.
    expect(dayHolidayBadge([stored({})])).toBe("PH");
  });

  it("gives each kind its own colour, the badge's colour following the badge", () => {
    expect(holidayKindColour("PUBLIC_HOLIDAY")).toBe("EXC");
    expect(holidayKindColour("YEAR_END_VACATION")).toBe("VAC");
    const vac = stored({ kind: "YEAR_END_VACATION" });
    expect(dayHolidayColour([vac])).toBe("VAC");
    expect(dayHolidayColour([vac, stored({ country: "India", kind: "PUBLIC_HOLIDAY" })])).toBe("EXC");
    expect(dayHolidayColour([stored({})])).toBe("EXC");
  });

  it("groups the hover line by kind", () => {
    expect(
      dayHolidayNote([
        stored({ title: "Year-end vacation", kind: "YEAR_END_VACATION" }),
        stored({ country: "India", title: "Christmas", kind: "PUBLIC_HOLIDAY" }),
      ]),
    ).toBe("Year-end vacation (Sri Lanka) · Public holiday: Christmas (India)");
  });

  it("takes both holiday tags off the rota", () => {
    expect(HOLIDAY_TAG_KINDS.has("PH")).toBe(true);
    expect(HOLIDAY_TAG_KINDS.has("YE-VAC")).toBe(true);
    expect(HOLIDAY_TAG_KINDS.has("ALLO_IND")).toBe(false);
  });
});

describe("holidaySourceLabel", () => {
  it("names who added a day, never their email", () => {
    expect(holidaySourceLabel(stored({ updatedBy: "lena@x.test", updatedByName: " Lena Perera " }))).toBe("Added by Lena Perera");
    expect(holidaySourceLabel(stored({ updatedBy: "lena@x.test" }))).toBe("Added in the portal");
    expect(holidaySourceLabel(stored({ source: "CALENDAR" }))).toBe("From the holiday calendar");
  });
});

describe("storedTitlesFor", () => {
  it("lists one country's names, most used first", () => {
    const list = [
      stored({ date: "2027-01-01", title: "Poya" }),
      stored({ date: "2027-02-01", title: "Poya" }),
      stored({ date: "2027-02-04", title: "Independence Day" }),
      stored({ country: "India", title: "Diwali" }),
      stored({ date: "2027-03-01", title: "  " }),
    ];
    expect(storedTitlesFor(list, "Sri Lanka")).toEqual(["Poya", "Independence Day"]);
    expect(storedTitlesFor(list, "India")).toEqual(["Diwali"]);
  });
});

describe("vacationDays", () => {
  it("lists every day of the range, across a year end", () => {
    expect(vacationDays("2027-12-30", "2028-01-02")).toEqual({
      days: ["2027-12-30", "2027-12-31", "2028-01-01", "2028-01-02"],
    });
    expect(vacationDays("2027-12-20", "2027-12-20")).toEqual({ days: ["2027-12-20"] });
  });

  it("refuses a backwards, too long or missing range", () => {
    expect(vacationDays("2027-12-20", "2027-12-19")).toEqual({ error: "The last day is before the first." });
    expect(vacationDays("2027-12-01", "2028-01-01")).toEqual({ error: "Mark at most 31 days at a time." });
    expect("days" in vacationDays("2027-12-01", "2027-12-31")).toBe(true);
    expect(vacationDays("2027-12-20", "")).toEqual({ error: "Pick the last day of the vacation." });
  });

  it("shifts a date by days", () => {
    expect(shiftIsoDate("2027-12-31", 1)).toBe("2028-01-01");
    expect(shiftIsoDate("2027-03-01", -1)).toBe("2027-02-28");
  });
});

describe("vacationRun", () => {
  const vac = (date: string, country = "Sri Lanka", title = "Year-end vacation"): StoredPublicHoliday => ({
    country,
    date,
    title,
    source: "MANUAL",
    kind: "YEAR_END_VACATION",
  });
  const stored: StoredPublicHoliday[] = [
    vac("2026-12-24"),
    vac("2026-12-21"),
    vac("2026-12-22"),
    vac("2026-12-23"),
    // A gap on the 25th ends the run.
    vac("2026-12-26"),
    // Another country, or a public holiday, on the same days is not part of it.
    vac("2026-12-20", "India"),
    { country: "Sri Lanka", date: "2026-12-20", title: "Poya", source: "MANUAL", kind: "PUBLIC_HOLIDAY" },
  ];

  it("finds the unbroken days of the vacation around the day, in order", () => {
    expect(vacationRun(stored, "Sri Lanka", "2026-12-22")).toEqual(["2026-12-21", "2026-12-22", "2026-12-23", "2026-12-24"]);
  });

  it("stops at a day with another name", () => {
    const named = [...stored, vac("2026-12-25", "Sri Lanka", "Christmas break")];
    expect(vacationRun(named, "Sri Lanka", "2026-12-24")).toEqual(["2026-12-21", "2026-12-22", "2026-12-23", "2026-12-24"]);
  });

  it("is the one day when it stands alone, and nothing for a day that is not a vacation", () => {
    expect(vacationRun(stored, "Sri Lanka", "2026-12-26")).toEqual(["2026-12-26"]);
    expect(vacationRun(stored, "Sri Lanka", "2026-12-20")).toEqual([]);
    expect(vacationRun(stored, "Sri Lanka", "2026-12-25")).toEqual([]);
  });
});

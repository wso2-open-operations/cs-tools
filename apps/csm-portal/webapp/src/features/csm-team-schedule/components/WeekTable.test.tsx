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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import WeekTable, { type WeekEditControls } from "./WeekTable";
import { SpecialDayContext } from "../utils/specialDayContext";
import type { EngagementAllocation } from "../types";
import {
  ANNUAL_LEAVE,
  EVENING,
  MONDAY,
  REGULAR,
  REGULAR_IND,
  TZ1,
  TZ1_L1,
  TZ2,
  TZ3,
  WE_DAY,
  absence,
  shift,
  assignment,
  scopeControls,
  shiftMap,
} from "../test/fixtures";

const SHIFTS = shiftMap(REGULAR, REGULAR_IND, EVENING);

function renderWeek(over: Partial<React.ComponentProps<typeof WeekTable>> = {}) {
  return render(
    <WeekTable
      weekStart={MONDAY}
      assignments={[]}
      shifts={SHIFTS}
      absences={[]}
      absenceKinds={[ANNUAL_LEAVE]}
      {...scopeControls()}
      {...over}
    />,
  );
}

describe("WeekTable", () => {
  it("lists people on AEST regular hours on the Morning row, untagged, not a row of their own", () => {
    const morning = shift({ code: "CRE_MORNING", shortCode: "6-9am", label: "Morning 6-9am", startMinute: 360, endMinute: 540, sortOrder: 10 });
    const aest = shift({ code: "CRE_REGULAR_AEST", shortCode: "AEST", label: "AEST regular hours", colourToken: "AEST", isRotation: false, startMinute: 360, endMinute: 540 });
    const { container } = renderWeek({
      shifts: shiftMap(REGULAR, EVENING, morning, aest),
      assignments: [
        assignment({ name: "Ben", rotaDate: "2026-09-21", shiftCode: morning.code }),
        assignment({ name: "Ava", rotaDate: "2026-09-21", shiftCode: aest.code, teamKey: "australia" }),
        assignment({ name: "Ava", rotaDate: "2026-09-22", shiftCode: aest.code, teamKey: "australia" }),
      ],
    });
    expect(screen.queryByText("AEST regular hours")).not.toBeInTheDocument();
    const row = [...container.querySelectorAll("tbody tr")].find((r) => r.textContent?.includes("Morning 6-9am"))!;
    expect(row).toHaveTextContent("Ben");
    const ava = [...row.querySelectorAll(".nm")].filter((n) => n.textContent?.includes("Ava"));
    expect(ava).toHaveLength(2);
    expect(ava[0].querySelector(".tier-t")).toBeNull();
    expect(row).not.toHaveTextContent(/AEST/);
  });

  it("holds regular hours and the India region shift in one row", () => {
    // Both are 09:00-18:00 in the same zone on the same days: the code says
    // which team works it, not a different working day. The row lists teams,
    // so the second row said nothing this one's second-team entry does not.
    renderWeek({
      assignments: [
        assignment({ name: "Asela", rotaDate: "2026-09-21", shiftCode: REGULAR.code, teamKey: "alpha" }),
        assignment({ name: "Akhil", rotaDate: "2026-09-21", shiftCode: REGULAR_IND.code, teamKey: "bravo" }),
      ],
    });
    expect(screen.getByText("Regular hours")).toBeInTheDocument();
    expect(screen.queryByText("India region shift")).not.toBeInTheDocument();
    // Both engineers sit under that one row. The India shift's person is
    // there as one more name on regular hours, not as a row of their own.
    expect(screen.getByText("Asela")).toBeInTheDocument();
    expect(screen.getByText("Akhil")).toBeInTheDocument();
  });

  it("keeps a rotation in a row of its own", () => {
    renderWeek({
      assignments: [
        assignment({ name: "Asela", rotaDate: "2026-09-21", shiftCode: REGULAR.code }),
        assignment({ name: "Nuwan", rotaDate: "2026-09-21", shiftCode: EVENING.code }),
      ],
    });
    expect(screen.getByText("Regular hours")).toBeInTheDocument();
    expect(screen.getByText("Evening 6-9pm")).toBeInTheDocument();
  });

  it("counts people, not rows: one engineer on two rotations is one engineer", () => {
    const { container } = renderWeek({
      assignments: [
        assignment({ name: "Asela", userId: "u1", rotaDate: "2026-09-21", shiftCode: REGULAR.code }),
        assignment({ name: "Asela", userId: "u1", rotaDate: "2026-09-22", shiftCode: EVENING.code }),
      ],
    });
    expect(container.querySelector(".card-head .count")).toHaveTextContent("1");
  });

  it("shows who is away over the week", () => {
    renderWeek({
      assignments: [assignment({ name: "Asela", rotaDate: "2026-09-21", shiftCode: REGULAR.code })],
      absences: [absence({ name: "Nuwan", startsOn: "2026-09-22", endsOn: "2026-09-23" })],
    });
    // Once per day of the span, which is the point of a week grid.
    expect(screen.getAllByText("Nuwan").length).toBeGreaterThan(0);
  });
});

describe("WeekTable: SRE escalation, a row per zone and tier", () => {
  const SRE = shiftMap(TZ1, TZ1_L1, TZ2, TZ3);
  const tiered = (name: string, shiftCode: string, zoneCode: string, tier: "L1" | "L2" | "L3") => ({
    ...assignment({ name, rotaDate: "2026-09-21", shiftCode, zoneCode }),
    tier,
  });

  it("gives every zone an L1, L2 and L3 row, in that order", () => {
    const { container } = renderWeek({
      family: "SRE",
      shifts: SRE,
      assignments: [tiered("Jane", TZ1_L1.code, "TZ1", "L1"), tiered("John", TZ1.code, "TZ1", "L2")],
    } as never);
    const labels = [...container.querySelectorAll("tbody th.lab small")].map((el) => el.textContent);
    expect(labels).toEqual([
      "TZ1 L1 support", "TZ1 L2 support", "TZ1 L3 support",
      "TZ2 L1 support", "TZ2 L2 support", "TZ2 L3 support",
      "TZ3 L1 support", "TZ3 L2 support", "TZ3 L3 support",
    ]);
  });

  it("files each engineer under their own tier, whichever window holds it", () => {
    const { container } = renderWeek({
      family: "SRE",
      shifts: SRE,
      assignments: [tiered("Jane", TZ1_L1.code, "TZ1", "L1"), tiered("John", TZ1.code, "TZ1", "L2"), tiered("Ada", TZ2.code, "TZ2", "L3")],
    } as never);
    const rowOf = (label: string) =>
      [...container.querySelectorAll("tbody tr")].find((tr) => tr.querySelector("th.lab small")?.textContent === label);
    expect(rowOf("TZ1 L1 support")).toHaveTextContent("Jane");
    expect(rowOf("TZ1 L2 support")).toHaveTextContent("John");
    expect(rowOf("TZ2 L3 support")).toHaveTextContent("Ada");
    // The row already says the tier, so no badge repeats it.
    expect(rowOf("TZ1 L2 support")?.querySelector(".tier-t")).toBeNull();
  });
});

describe("WeekTable: no tier on a zone's escalation window", () => {
  it("reads as the zone's regular hours, not as a turn missing its tier", () => {
    const TZ3_REGULAR = shift({
      code: "SRE_TZ3_REGULAR",
      label: "TZ3 regular hours",
      family: "SRE",
      zoneCode: "TZ3",
      isRotation: false,
      startMinute: 1260,
      endMinute: 1800,
      sortOrder: 103,
    });
    const { container } = renderWeek({
      family: "SRE",
      shifts: shiftMap(TZ1, TZ1_L1, TZ2, TZ3, TZ3_REGULAR),
      assignments: [assignment({ name: "Isuri", rotaDate: "2026-09-21", shiftCode: TZ3.code, zoneCode: "TZ3" })],
    } as never);
    const rowOf = (label: string) =>
      [...container.querySelectorAll("tbody tr")].find((tr) => tr.querySelector("th.lab small")?.textContent === label);
    expect(rowOf("TZ3 regular hours")).toHaveTextContent("Isuri");
    expect(container.textContent).not.toContain("tier not set");
  });
});

describe("WeekTable: customer engagements", () => {
  const JANE = "00000000-0000-0000-0000-000000000001";
  const PEOPLE = new Map([[JANE, { name: "Jane Doe", teamKey: "alpha" }]]);
  const onRota = [assignment({ name: "Jane Doe", userId: JANE, rotaDate: "2026-09-21", shiftCode: REGULAR.code })];
  const alloc = (over: Partial<EngagementAllocation> = {}): EngagementAllocation => ({
    id: "a1",
    userId: JANE,
    engagementId: "00000000-0000-0000-0000-0000000000e1",
    startDate: "2026-09-22",
    endDate: "2026-09-24",
    accountName: "Example Corp",
    engagementDisplayId: "ENG-1001",
    engagementType: "CONSULTANCY",
    modeOfDelivery: "ONSITE",
    allocationId: "ALLOC-7",
    utilization: 50,
    ...over,
  });
  const engRows = (c: HTMLElement) => [...c.querySelectorAll("tr.engrow")] as HTMLElement[];
  const bars = (el: ParentNode) => [...el.querySelectorAll(".engbar")] as HTMLElement[];

  it("draws one bar a day for each day the allocation covers, on the engineer's own row", () => {
    const { container } = renderWeek({
      assignments: onRota,
      engagementAllocations: [alloc()],
      engagementPeople: PEOPLE,
    });
    const rows = engRows(container);
    expect(rows).toHaveLength(1);
    expect(within(rows[0]).getByText("Jane Doe")).toBeInTheDocument();
    // Tuesday to Thursday: three of the seven day cells hold a bar.
    const cells = [...rows[0].querySelectorAll("td")];
    expect(cells.map((td) => bars(td).length)).toEqual([0, 1, 1, 1, 0, 0, 0]);
  });

  it("labels the bar with the account and engagement id and explains it in the tooltip", () => {
    const { container } = renderWeek({
      assignments: onRota,
      engagementAllocations: [alloc()],
      engagementPeople: PEOPLE,
    });
    const bar = bars(container)[0];
    expect(bar).toHaveTextContent("Example Corp - ENG-1001");
    expect(bar).toHaveAttribute("title", "Consultancy ● Onsite ● ALLOC-7 ● 50% ● 2026-09-22 - 2026-09-24");
  });

  it("falls back to Engagement when the server sent no names", () => {
    const { container } = renderWeek({
      assignments: onRota,
      engagementAllocations: [
        alloc({ accountName: undefined, engagementDisplayId: undefined, engagementType: undefined, modeOfDelivery: undefined, allocationId: undefined, utilization: undefined }),
      ],
      engagementPeople: PEOPLE,
    });
    const bar = bars(container)[0];
    expect(bar).toHaveTextContent("Engagement");
    expect(bar).toHaveAttribute("title", "2026-09-22 - 2026-09-24");
  });

  it("stacks every allocation on the same day without adding rows", () => {
    const { container } = renderWeek({
      assignments: onRota,
      engagementAllocations: [
        alloc({ id: "a1", accountName: "Alpha Ltd" }),
        alloc({ id: "a2", accountName: "Beta Ltd", startDate: "2026-09-22", endDate: "2026-09-22" }),
      ],
      engagementPeople: PEOPLE,
    });
    expect(engRows(container)).toHaveLength(1);
    const tuesday = engRows(container)[0].querySelectorAll("td")[1];
    expect(bars(tuesday).map((b) => b.textContent)).toEqual(["Alpha Ltd - ENG-1001", "Beta Ltd - ENG-1001"]);
    expect(tuesday.querySelectorAll(".engstack")).toHaveLength(1);
  });

  it("is read-only: a bar is not a link, button or form control", () => {
    const { container } = renderWeek({
      assignments: onRota,
      engagementAllocations: [alloc()],
      engagementPeople: PEOPLE,
    });
    const row = engRows(container)[0];
    expect(row.querySelector("a, button, input, select, textarea, [tabindex]")).toBeNull();
  });

  it("explains the bar in the legend, and only when there is one", () => {
    const withBar = renderWeek({ assignments: onRota, engagementAllocations: [alloc()], engagementPeople: PEOPLE });
    expect(withBar.container.querySelector("details.rlegend .engsw")).not.toBeNull();
    withBar.unmount();
    const without = renderWeek({ assignments: onRota });
    expect(without.container.querySelector("details.rlegend")).toBeNull();
    expect(without.container.querySelector("tr.engrow")).toBeNull();
  });

  it("leaves the week intact and says so quietly when the read failed", () => {
    const { container } = renderWeek({ assignments: onRota, engagementsFailed: true });
    expect(screen.getByText("Regular hours")).toBeInTheDocument();
    expect(screen.getAllByText("Jane Doe").length).toBeGreaterThan(0);
    expect(screen.getByRole("status")).toHaveTextContent(/engagements could not be loaded/i);
    expect(container.querySelector("tr.engrow")).toBeNull();
  });

  it("keeps the bars it has when the read failed in part", () => {
    const { container } = renderWeek({
      assignments: onRota,
      engagementAllocations: [alloc()],
      engagementPeople: PEOPLE,
      engagementsFailed: true,
    });
    expect(bars(container)).toHaveLength(3);
    expect(screen.getByRole("status")).toBeInTheDocument();
  });
});

describe("WeekTable: a rota admin editing the week", () => {
  const PEOPLE = [
    { userId: "u-jane", name: "Jane Doe", teamKey: "alpha" },
    { userId: "u-john", name: "John Roe", teamKey: "bravo" },
  ];

  /** The value of the option named `name`, as a user picking it would send. */
  function optionValue(select: HTMLElement, name: RegExp): string {
    return (within(select).getByRole("option", { name }) as HTMLOptionElement).value;
  }

  function editControls(over: Partial<WeekEditControls> = {}): WeekEditControls {
    return { people: PEOPLE, onAdd: vi.fn(), onRemove: vi.fn(), busy: false, ...over };
  }

  const WEEK = [
    assignment({ name: "Asela", rotaDate: "2026-09-21", shiftCode: REGULAR.code, teamKey: "alpha" }),
    assignment({ name: "Jane Doe", userId: "u-jane", rotaDate: "2026-09-21", shiftCode: EVENING.code, teamKey: "alpha" }),
  ];

  it("offers nothing to change while not editing", () => {
    renderWeek({ assignments: WEEK });
    expect(screen.queryByRole("combobox", { name: /Add someone/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Take .* off/ })).not.toBeInTheDocument();
  });

  it("adds someone to a rotation on a day, offering only people not already on it", () => {
    const edit = editControls();
    renderWeek({ assignments: WEEK, edit });
    const monday = screen.getByRole("combobox", { name: "Add someone to Evening 6-9pm on Mon 21" });
    // Jane is already on Monday's evening turn: only John is offered.
    expect(within(monday).queryByRole("option", { name: /Jane Doe/ })).not.toBeInTheDocument();
    fireEvent.change(monday, { target: { value: optionValue(monday, /John Roe/) } });
    expect(edit.onAdd).toHaveBeenCalledWith(
      { shiftCode: EVENING.code, tier: undefined, label: "Evening 6-9pm" },
      "2026-09-21",
      PEOPLE[1],
    );
    // Tuesday is empty, so both are offered there.
    const tuesday = screen.getByRole("combobox", { name: "Add someone to Evening 6-9pm on Tue 22" });
    expect(within(tuesday).getAllByRole("option")).toHaveLength(3);
  });

  it("adds someone who is in two teams with the team of the option picked", () => {
    const bothTeams = [
      { userId: "u-jane", name: "Jane Doe", teamKey: "alpha" },
      { userId: "u-jane", name: "Jane Doe", teamKey: "bravo" },
    ];
    const edit = editControls({ people: bothTeams });
    renderWeek({ assignments: WEEK, edit });
    const tuesday = screen.getByRole("combobox", { name: "Add someone to Evening 6-9pm on Tue 22" });
    const [first, second] = within(tuesday)
      .getAllByRole("option", { name: /Jane Doe/ })
      .map((o) => (o as HTMLOptionElement).value);
    expect(first).not.toBe(second);
    fireEvent.change(tuesday, { target: { value: second } });
    expect(edit.onAdd).toHaveBeenCalledTimes(1);
    expect(edit.onAdd).toHaveBeenCalledWith(expect.anything(), "2026-09-22", bothTeams[1]);
  });

  it("takes someone off the turn they hold in that cell", () => {
    const edit = editControls();
    renderWeek({ assignments: WEEK, edit });
    fireEvent.click(screen.getByRole("button", { name: "Take Jane Doe off Evening 6-9pm on Mon 21" }));
    expect(edit.onRemove).toHaveBeenCalledWith(expect.objectContaining({ shiftCode: EVENING.code, rotaDate: "2026-09-21" }));
  });

  it("keeps the AEST person on the Morning cell while editing, with no way to take them off it", () => {
    const morning = shift({ code: "CRE_MORNING", shortCode: "6-9am", label: "Morning 6-9am", startMinute: 360, endMinute: 540, sortOrder: 10 });
    const aest = shift({ code: "CRE_REGULAR_AEST", shortCode: "AEST", label: "AEST regular hours", isRotation: false, startMinute: 360, endMinute: 540 });
    const edit = editControls();
    renderWeek({
      shifts: shiftMap(REGULAR, EVENING, morning, aest),
      assignments: [
        assignment({ name: "Ben", userId: "u-ben", rotaDate: "2026-09-21", shiftCode: morning.code }),
        assignment({ name: "Ava", userId: "u-ava", rotaDate: "2026-09-21", shiftCode: aest.code, teamKey: "australia" }),
      ],
      edit,
    });
    const add = screen.getByRole("combobox", { name: "Add someone to Morning 6-9am on Mon 21" });
    const cell = add.closest("td")!;
    expect(cell).toHaveTextContent("Ava");
    expect(within(cell).getByRole("button", { name: "Take Ben off Morning 6-9am on Mon 21" })).toBeInTheDocument();
    expect(within(cell).queryByRole("button", { name: /Take Ava off/ })).not.toBeInTheDocument();
  });

  it("leaves regular hours and a weekday rotation's weekend alone", () => {
    renderWeek({ assignments: WEEK, edit: editControls() });
    expect(screen.queryByRole("combobox", { name: /Regular hours/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Take Asela off/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: /Evening 6-9pm on (Sat|Sun)/ })).not.toBeInTheDocument();
    expect(screen.getAllByRole("combobox", { name: /Add someone to Evening 6-9pm/ })).toHaveLength(5);
  });

  it("holds the controls while a change is saving", () => {
    renderWeek({ assignments: WEEK, edit: editControls({ busy: true }) });
    expect(screen.getByRole("combobox", { name: "Add someone to Evening 6-9pm on Tue 22" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Take Jane Doe off Evening 6-9pm on Mon 21" })).toBeDisabled();
  });

  it("adds to an SRE tier row with that tier, on the tier's own window", () => {
    const edit = editControls();
    renderWeek({
      shifts: shiftMap(TZ1_L1),
      ...scopeControls(),
      family: "SRE",
      assignments: [assignment({ name: "Kasun", rotaDate: "2026-09-21", shiftCode: TZ1_L1.code, zoneCode: "TZ1", tier: "L1" })],
      edit,
    });
    const tue = screen.getByRole("combobox", { name: /Add someone to .* on Tue 22/ });
    fireEvent.change(tue, { target: { value: optionValue(tue, /Jane Doe/) } });
    // The window carries its own tier, so none is sent with it.
    expect(edit.onAdd).toHaveBeenCalledWith(expect.objectContaining({ shiftCode: TZ1_L1.code, tier: undefined }), "2026-09-22", PEOPLE[0]);
  });
  it("edits a special rotation weekday as a weekend: the Day crew's tiers, not the weekday zones", () => {
    const edit = editControls();
    // Tuesday 22 is a special day for the SaaS rota's zones.
    const special = (iso: string, zone?: string) => iso === "2026-09-22" && (zone === undefined || zone === "TZ1");
    render(
      <SpecialDayContext.Provider value={special}>
        <WeekTable
          weekStart={MONDAY}
          shifts={shiftMap(TZ1_L1, WE_DAY)}
          absences={[]}
          absenceKinds={[ANNUAL_LEAVE]}
          {...scopeControls()}
          family="SRE"
          assignments={[assignment({ name: "Kasun", rotaDate: "2026-09-21", shiftCode: TZ1_L1.code, zoneCode: "TZ1", tier: "L1" })]}
          edit={edit}
        />
      </SpecialDayContext.Provider>,
    );
    // The Day crew has a row for every tier, though nobody holds one yet.
    for (const tier of ["L1", "L2", "L3"]) {
      expect(screen.getByRole("combobox", { name: `Add someone to Weekend Day ${tier} support on Tue 22` })).toBeInTheDocument();
      // Only on the special day: an ordinary weekday is still TZ1's.
      expect(screen.queryByRole("combobox", { name: `Add someone to Weekend Day ${tier} support on Wed 23` })).not.toBeInTheDocument();
    }
    // The weekday window is not worked on the special day, so it is not offered there.
    expect(screen.queryByRole("combobox", { name: /Add someone to TZ1 L1 support on Tue 22/ })).not.toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: /Add someone to TZ1 L1 support on Wed 23/ })).toBeInTheDocument();

    const tue = screen.getByRole("combobox", { name: "Add someone to Weekend Day L2 support on Tue 22" });
    fireEvent.change(tue, { target: { value: optionValue(tue, /Jane Doe/) } });
    expect(edit.onAdd).toHaveBeenCalledWith(expect.objectContaining({ shiftCode: WE_DAY.code, tier: "L2" }), "2026-09-22", PEOPLE[0]);
  });
  /** This Week for an SRE rota whose Tuesday 22 is a special rotation day. */
  function renderSpecialWeek(assignments: ReturnType<typeof assignment>[], edit: WeekEditControls, extra = shiftMap()) {
    const special = (iso: string, zone?: string) =>
      iso === "2026-09-22" && (zone === undefined || zone === "TZ1" || zone === "TZ3");
    return render(
      <SpecialDayContext.Provider value={special}>
        <WeekTable
          weekStart={MONDAY}
          shifts={new Map([...shiftMap(TZ1_L1, WE_DAY), ...extra])}
          absences={[]}
          absenceKinds={[ANNUAL_LEAVE]}
          {...scopeControls()}
          family="SRE"
          assignments={assignments}
          edit={edit}
        />
      </SpecialDayContext.Provider>,
    );
  }

  it("keeps a weekday turn set before the span removable on the special day, with nobody added to it", () => {
    const edit = editControls();
    renderSpecialWeek(
      [assignment({ name: "Kasun", userId: "u-kasun", rotaDate: "2026-09-22", shiftCode: TZ1_L1.code, zoneCode: "TZ1", tier: "L1" })],
      edit,
    );
    fireEvent.click(screen.getByRole("button", { name: "Take Kasun off TZ1 L1 support on Tue 22" }));
    expect(edit.onRemove).toHaveBeenCalledWith(expect.objectContaining({ rotaDate: "2026-09-22", shiftCode: TZ1_L1.code }));
    expect(screen.queryByRole("combobox", { name: /Add someone to TZ1 L1 support on Tue 22/ })).not.toBeInTheDocument();
  });

  it("gives a window worked every day (TZ3 before the Day/Night weekend) no second set of rows", () => {
    const anyTz3 = shift({ ...TZ3, dayScope: "ANY" });
    const { container } = renderSpecialWeek(
      [assignment({ name: "Kasun", rotaDate: "2026-09-21", shiftCode: TZ1_L1.code, zoneCode: "TZ1", tier: "L1" })],
      editControls(),
      shiftMap(anyTz3),
    );
    const labels = [...container.querySelectorAll("tbody th.lab small")].map((el) => el.textContent);
    for (const tier of ["L1", "L2", "L3"]) {
      expect(labels.filter((l) => l?.startsWith("TZ3") && l.endsWith(`${tier} support`))).toHaveLength(1);
    }
  });

  it("offers the special day's tiers in an empty week while editing, so the first turn can be added", () => {
    renderSpecialWeek([], editControls());
    expect(screen.getByRole("combobox", { name: "Add someone to Weekend Day L1 support on Tue 22" })).toBeInTheDocument();
  });
});

describe("WeekTable: a public holiday on the day header", () => {
  it("marks a stored holiday's day and names it on hover", () => {
    const { container } = renderWeek({
      assignments: [assignment({ name: "Ben", rotaDate: "2026-09-21", shiftCode: EVENING.code })],
      dayHolidays: [{ country: "Sri Lanka", date: "2026-09-22", title: "Vesak", source: "MANUAL" }],
    });
    const headers = [...container.querySelectorAll<HTMLElement>("thead th:not(.lab)")];
    expect(headers).toHaveLength(7);
    expect(headers[1]).toHaveClass("phd");
    expect(headers[1].title).toBe("Public holiday: Vesak (Sri Lanka)");
    expect(within(headers[1]).getByText("PH")).toHaveClass("phb", "EXC");
    expect(headers[1]).not.toHaveClass("vac");
    expect(headers[0]).not.toHaveClass("phd");
  });

  it("draws a year-end vacation day in the vacation's own colour", () => {
    const { container } = renderWeek({
      assignments: [assignment({ name: "Ben", rotaDate: "2026-09-21", shiftCode: EVENING.code })],
      dayHolidays: [{ country: "Sri Lanka", date: "2026-09-22", title: "Year-end vacation", source: "MANUAL", kind: "YEAR_END_VACATION" }],
    });
    const headers = [...container.querySelectorAll<HTMLElement>("thead th:not(.lab)")];
    expect(headers[1]).toHaveClass("phd", "vac");
    expect(within(headers[1]).getByText("YE-VAC")).toHaveClass("phb", "VAC");
  });
});

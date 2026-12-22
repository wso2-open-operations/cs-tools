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

import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { StoredPublicHoliday } from "../types";
// vi.mock below is hoisted above this import, so the dialog gets the mocks.
import DayHolidayDialog from "./DayHolidayDialog";

const addMutate = vi.fn();
const removeMutate = vi.fn();
const removeAllMutate = vi.fn();
// The days stored around the clicked one, for the name suggestions.
let known: StoredPublicHoliday[] = [];

vi.mock("../api/usePublicHolidayEditor", () => ({
  useAddPublicHolidays: () => ({ mutate: addMutate, isPending: false }),
  useRemovePublicHoliday: () => ({ mutate: removeMutate, isPending: false }),
  useRemoveYearEndVacation: () => ({ mutate: removeAllMutate, isPending: false }),
  usePublicHolidayList: () => ({ data: { holidays: known, countries: [], canEdit: true } }),
}));

type ClearCallbacks = { onSuccess: (done: { cleared: number; skipped: number }) => void };
type Callbacks = { onSuccess?: () => void; onError?: (e: Error) => void };

const VESAK: StoredPublicHoliday = { country: "Sri Lanka", date: "2027-05-20", title: "Vesak", source: "MANUAL" };

function renderDialog(over: Partial<React.ComponentProps<typeof DayHolidayDialog>> = {}) {
  const onClose = vi.fn();
  const utils = render(
    <DayHolidayDialog
      date="2027-05-20"
      holidays={[]}
      countries={["India", "Sri Lanka"]}
      anchor={{ top: 0, left: 0, bottom: 10, right: 10 }}
      onClose={onClose}
      {...over}
    />,
  );
  return { ...utils, onClose };
}

describe("DayHolidayDialog", () => {
  beforeEach(() => {
    addMutate.mockReset();
    removeMutate.mockReset();
    removeAllMutate.mockReset();
    known = [];
  });

  it("names the day and says it is not a holiday yet", () => {
    renderDialog();
    const dialog = screen.getByRole("dialog", { name: /Holiday on/ });
    expect(dialog).toHaveTextContent(/Thu,? 20 May 2027/);
    expect(dialog).toHaveTextContent("Not a holiday in any country.");
  });

  it("marks the day as a holiday for the chosen country", () => {
    const { onClose } = renderDialog();
    const mark = screen.getByRole("button", { name: "Mark as holiday" });
    expect(mark).toBeDisabled();

    // Sri Lanka is the default: most of the roster is there.
    expect(screen.getByLabelText("Country")).toHaveValue("Sri Lanka");
    fireEvent.change(screen.getByLabelText("Holiday name"), { target: { value: "  Vesak  " } });
    expect(mark).toBeEnabled();
    fireEvent.click(mark);
    expect(addMutate).toHaveBeenCalledWith(
      { country: "Sri Lanka", kind: "PUBLIC_HOLIDAY", holidays: [{ date: "2027-05-20", title: "Vesak" }] },
      expect.anything(),
    );
    act(() => (addMutate.mock.calls[0][1] as Callbacks).onSuccess?.());
    expect(onClose).toHaveBeenCalled();
  });

  it("marks it for another country when picked", () => {
    renderDialog();
    fireEvent.change(screen.getByLabelText("Country"), { target: { value: "India" } });
    fireEvent.change(screen.getByLabelText("Holiday name"), { target: { value: "Buddha Purnima" } });
    fireEvent.click(screen.getByRole("button", { name: "Mark as holiday" }));
    expect(addMutate.mock.calls[0][0]).toEqual({
      country: "India",
      kind: "PUBLIC_HOLIDAY",
      holidays: [{ date: "2027-05-20", title: "Buddha Purnima" }],
    });
  });

  it("offers first a country the day is not a holiday in yet", () => {
    renderDialog({ holidays: [VESAK] });
    expect(screen.getByLabelText("Country")).toHaveValue("India");
  });

  it("lists the day's holidays and clears one", () => {
    const { onClose } = renderDialog({
      holidays: [VESAK, { country: "India", date: "2027-05-20", title: "Buddha Purnima", source: "CALENDAR" }],
    });
    const list = screen.getByRole("list", { name: "Holidays on this day" });
    expect(within(list).getByText("Vesak")).toBeInTheDocument();
    expect(within(list).getByText("Buddha Purnima")).toBeInTheDocument();
    expect(within(list).getByText(/India · Public holiday · From the holiday calendar/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Clear the Sri Lanka holiday" }));
    expect(removeMutate).toHaveBeenCalledWith({ country: "Sri Lanka", date: "2027-05-20" }, expect.anything());
    act(() => (removeMutate.mock.calls[0][1] as Callbacks).onSuccess?.());
    // It stays open, so the next one can be cleared too.
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("status")).toHaveTextContent("Cleared the Sri Lanka holiday.");
  });

  it("clears a whole year-end vacation in one go", () => {
    const day = (date: string): StoredPublicHoliday => ({
      country: "Sri Lanka",
      date,
      title: "Year-end vacation",
      source: "MANUAL",
      kind: "YEAR_END_VACATION",
    });
    known = ["2027-05-18", "2027-05-19", "2027-05-20", "2027-05-21"].map(day);
    const { onClose } = renderDialog({ holidays: [day("2027-05-20")] });

    fireEvent.click(screen.getByRole("button", { name: "Clear all 4 days of the Sri Lanka vacation, 18 May to 21 May" }));
    expect(removeAllMutate).toHaveBeenCalledWith(
      { country: "Sri Lanka", dates: ["2027-05-18", "2027-05-19", "2027-05-20", "2027-05-21"] },
      expect.anything(),
    );
    const done = (result: { cleared: number; skipped: number }) =>
      act(() => (removeAllMutate.mock.calls[0][1] as ClearCallbacks).onSuccess(result));
    done({ cleared: 4, skipped: 0 });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("status")).toHaveTextContent(/^Cleared 4 days of the Sri Lanka vacation\.$/);
    // Days that became something else meanwhile are said to be left alone.
    done({ cleared: 3, skipped: 1 });
    expect(screen.getByRole("status")).toHaveTextContent(
      "Cleared 3 days of the Sri Lanka vacation. 1 day is no longer part of it and stayed as it was.",
    );
    done({ cleared: 0, skipped: 4 });
    expect(screen.getByRole("status")).toHaveTextContent("Nothing was cleared: these days are no longer part of the Sri Lanka vacation.");
  });

  it("says how far a whole clear got when it stops", () => {
    const day = (date: string): StoredPublicHoliday => ({
      country: "Sri Lanka",
      date,
      title: "Year-end vacation",
      source: "MANUAL",
      kind: "YEAR_END_VACATION",
    });
    known = ["2027-05-20", "2027-05-21"].map(day);
    renderDialog({ holidays: [day("2027-05-20")] });
    fireEvent.click(screen.getByRole("button", { name: /Clear all 2 days/ }));
    act(() => (removeAllMutate.mock.calls[0][1] as Callbacks).onError?.(new Error("Cleared 1 of 2 days; try again for the rest.")));
    expect(screen.getByRole("alert")).toHaveTextContent("Cleared 1 of 2 days; try again for the rest.");
  });

  it("offers no whole clear on a public holiday row, even when the other list is older", () => {
    // The day's list says PH; the wider list, read separately, still says the
    // day is part of a vacation. The destructive clear follows the row's own kind.
    known = ["2027-05-19", "2027-05-20", "2027-05-21"].map((date) => ({
      country: "Sri Lanka",
      date,
      title: "Year-end vacation",
      source: "MANUAL" as const,
      kind: "YEAR_END_VACATION" as const,
    }));
    renderDialog({ holidays: [VESAK] });
    expect(screen.queryByRole("button", { name: /Clear all/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Clear the Sri Lanka holiday" })).toBeInTheDocument();
  });

  it("offers no whole clear for a public holiday or a one-day vacation", () => {
    known = [{ country: "Sri Lanka", date: "2027-05-20", title: "Year-end vacation", source: "MANUAL", kind: "YEAR_END_VACATION" }];
    renderDialog({ holidays: [VESAK, ...known.map((h) => ({ ...h, country: "India" }))] });
    expect(screen.queryByRole("button", { name: /Clear all/ })).not.toBeInTheDocument();
  });

  it("shows why a save was refused and stays open", () => {
    const { onClose } = renderDialog();
    fireEvent.change(screen.getByLabelText("Holiday name"), { target: { value: "Vesak" } });
    fireEvent.click(screen.getByRole("button", { name: "Mark as holiday" }));
    act(() => (addMutate.mock.calls[0][1] as Callbacks).onError?.(new Error("holiday 1 (2027-05-20): too far ahead")));
    expect(screen.getByRole("alert")).toHaveTextContent("too far ahead");
    expect(onClose).not.toHaveBeenCalled();
  });

  it("says a weekend holiday tags nobody", () => {
    renderDialog({ date: "2027-05-22" });
    expect(screen.getByRole("dialog")).toHaveTextContent(/weekend/i);
  });

  it("names who added a day, never their email", () => {
    renderDialog({
      holidays: [
        { ...VESAK, updatedBy: "lena@example.com", updatedByName: "Lena Perera" },
        { country: "India", date: "2027-05-20", title: "Buddha Purnima", source: "MANUAL", updatedBy: "x@example.com" },
      ],
    });
    const list = screen.getByRole("list", { name: "Holidays on this day" });
    expect(within(list).getByText(/Sri Lanka · Public holiday · Added by Lena Perera/)).toBeInTheDocument();
    expect(within(list).getByText(/India · Public holiday · Added in the portal/)).toBeInTheDocument();
    expect(list).not.toHaveTextContent("@");
    expect(list).not.toHaveTextContent("By hand");
  });

  it("marks a stored year-end vacation day YE-VAC", () => {
    renderDialog({ holidays: [{ ...VESAK, title: "Year-end vacation", kind: "YEAR_END_VACATION" }] });
    const list = screen.getByRole("list", { name: "Holidays on this day" });
    expect(within(list).getByText("YE-VAC")).toHaveClass("chip", "VAC");
    expect(within(list).getByText(/Year-end vacation · Added in the portal/)).toBeInTheDocument();
  });

  it("draws each kind in its own colour, in the list and the kind picker", () => {
    renderDialog({ holidays: [VESAK] });
    const list = screen.getByRole("list", { name: "Holidays on this day" });
    expect(within(list).getByText("PH")).toHaveClass("chip", "EXC");
    const ph = screen.getByRole("radio", { name: /Public holiday/ }).closest("label") as HTMLElement;
    const vac = screen.getByRole("radio", { name: /Year-end vacation/ }).closest("label") as HTMLElement;
    expect(within(ph).getByText("PH")).toHaveClass("EXC");
    expect(within(vac).getByText("YE-VAC")).toHaveClass("VAC");
  });

  it("marks a year-end vacation over a range of days", () => {
    const { onClose } = renderDialog({ date: "2027-12-20" });
    fireEvent.click(screen.getByRole("radio", { name: /Year-end vacation/ }));
    // The vacation's usual name is filled in.
    expect(screen.getByLabelText("Name")).toHaveValue("Year-end vacation");
    fireEvent.change(screen.getByLabelText("Last day"), { target: { value: "2027-12-24" } });
    const mark = screen.getByRole("button", { name: "Mark 5 days as year-end vacation" });
    fireEvent.click(mark);
    expect(addMutate.mock.calls[0][0]).toEqual({
      country: "Sri Lanka",
      kind: "YEAR_END_VACATION",
      holidays: ["2027-12-20", "2027-12-21", "2027-12-22", "2027-12-23", "2027-12-24"].map((date) => ({
        date,
        title: "Year-end vacation",
      })),
    });
    expect(screen.getByRole("dialog")).toHaveTextContent(/YE-VAC/);
    act(() => (addMutate.mock.calls[0][1] as Callbacks).onSuccess?.());
    expect(onClose).toHaveBeenCalled();
  });

  it("refuses a last day before the first, or a range too long", () => {
    renderDialog({ date: "2027-12-20" });
    fireEvent.click(screen.getByRole("radio", { name: /Year-end vacation/ }));
    fireEvent.change(screen.getByLabelText("Last day"), { target: { value: "2027-12-19" } });
    expect(screen.getByRole("alert")).toHaveTextContent("The last day is before the first.");
    expect(screen.getByRole("button", { name: /as year-end vacation/ })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Last day"), { target: { value: "2028-01-31" } });
    expect(screen.getByRole("alert")).toHaveTextContent("Mark at most 31 days at a time.");
    expect(addMutate).not.toHaveBeenCalled();
  });

  it("going back to a public holiday marks the one day and drops the vacation's name", () => {
    renderDialog({ date: "2027-12-20" });
    fireEvent.click(screen.getByRole("radio", { name: /Year-end vacation/ }));
    fireEvent.change(screen.getByLabelText("Last day"), { target: { value: "2027-12-31" } });
    fireEvent.click(screen.getByRole("radio", { name: /Public holiday/ }));
    expect(screen.getByLabelText("Holiday name")).toHaveValue("");
    expect(screen.queryByLabelText("Last day")).toBeNull();
    fireEvent.change(screen.getByLabelText("Holiday name"), { target: { value: "Christmas" } });
    fireEvent.click(screen.getByRole("button", { name: "Mark as holiday" }));
    expect(addMutate.mock.calls[0][0].holidays).toEqual([{ date: "2027-12-20", title: "Christmas" }]);
  });

  it("suggests the names already stored for the chosen country", () => {
    known = [
      { country: "Sri Lanka", date: "2027-01-14", title: "Tamil Thai Pongal Day", source: "MANUAL" },
      { country: "Sri Lanka", date: "2027-02-04", title: "Independence Day", source: "CALENDAR" },
      { country: "India", date: "2027-01-26", title: "Republic Day", source: "MANUAL" },
    ];
    const { container } = renderDialog();
    const options = () => [...container.ownerDocument.querySelectorAll("datalist option")].map((o) => o.getAttribute("value"));
    expect(options()).toEqual(["Independence Day", "Tamil Thai Pongal Day"]);
    expect(screen.getByLabelText("Holiday name")).toHaveAttribute("list");
    fireEvent.change(screen.getByLabelText("Country"), { target: { value: "India" } });
    expect(options()).toEqual(["Republic Day"]);
  });

  it("says which days of the range are already stored and take the new kind", () => {
    known = [{ country: "Sri Lanka", date: "2027-12-25", title: "Christmas Day", source: "MANUAL" }];
    renderDialog({ date: "2027-12-20" });
    fireEvent.click(screen.getByRole("radio", { name: /Year-end vacation/ }));
    fireEvent.change(screen.getByLabelText("Last day"), { target: { value: "2027-12-31" } });
    expect(screen.getByRole("dialog")).toHaveTextContent("1 day already stored for Sri Lanka takes the new name and kind.");
  });

  it("keeps Tab inside the dialog", () => {
    renderDialog();
    const dialog = screen.getByRole("dialog");
    const close = within(dialog).getByRole("button", { name: "Close" });
    const cancel = within(dialog).getByRole("button", { name: "Cancel" });
    close.focus();
    fireEvent.keyDown(document, { key: "Tab", shiftKey: true });
    expect(cancel).toHaveFocus();
    fireEvent.keyDown(document, { key: "Tab" });
    expect(close).toHaveFocus();
  });

  it("closes on Escape and on Cancel", () => {
    const { onClose } = renderDialog();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});

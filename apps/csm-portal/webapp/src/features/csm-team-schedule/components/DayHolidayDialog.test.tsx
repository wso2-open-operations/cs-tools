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

vi.mock("../api/usePublicHolidayEditor", () => ({
  useAddPublicHolidays: () => ({ mutate: addMutate, isPending: false }),
  useRemovePublicHoliday: () => ({ mutate: removeMutate, isPending: false }),
}));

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
  });

  it("names the day and says it is not a holiday yet", () => {
    renderDialog();
    const dialog = screen.getByRole("dialog", { name: /Public holiday on/ });
    expect(dialog).toHaveTextContent(/Thu,? 20 May 2027/);
    expect(dialog).toHaveTextContent("Not a public holiday in any country.");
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
      { country: "Sri Lanka", holidays: [{ date: "2027-05-20", title: "Vesak" }] },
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
    expect(within(list).getByText(/India · From the calendar/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Clear the Sri Lanka holiday" }));
    expect(removeMutate).toHaveBeenCalledWith({ country: "Sri Lanka", date: "2027-05-20" }, expect.anything());
    act(() => (removeMutate.mock.calls[0][1] as Callbacks).onSuccess?.());
    expect(onClose).toHaveBeenCalled();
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

  it("closes on Escape and on Cancel", () => {
    const { onClose } = renderDialog();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});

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

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import SpecialRotationDialog from "./SpecialRotationDialog";
import type { ScheduleRota, ScheduleShift } from "../types";

const mutate = vi.fn();
vi.mock("../api/useGenerateRota", () => ({
  useSetSpecialRotation: () => ({ mutate, reset: vi.fn(), isPending: false, error: null }),
}));

const rota = (startsOn?: string, endsOn?: string): ScheduleRota => ({
  code: "SRE_SAAS",
  label: "SaaS",
  family: "SRE",
  rotates: "IRREGULAR",
  sortOrder: 0,
  specialStartsOn: startsOn,
  specialEndsOn: endsOn,
});

describe("SpecialRotationDialog", () => {
  it("keeps what the lead typed when the catalogue is read again while it is open", () => {
    const { rerender } = render(<SpecialRotationDialog open onClose={vi.fn()} rota={rota("2026-12-20", "2026-12-31")} />);
    const from = screen.getByLabelText("From");
    fireEvent.change(from, { target: { value: "2026-12-22" } });

    // A background refetch brings a different stored span.
    rerender(<SpecialRotationDialog open onClose={vi.fn()} rota={rota("2026-12-01", "2026-12-05")} />);

    expect(from).toHaveValue("2026-12-22");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(mutate).toHaveBeenCalledWith({ startsOn: "2026-12-22", endsOn: "2026-12-31" }, expect.anything());
  });

  it("starts from the stored span each time it opens", () => {
    const { rerender } = render(<SpecialRotationDialog open={false} onClose={vi.fn()} rota={rota("2026-12-20")} />);
    rerender(<SpecialRotationDialog open onClose={vi.fn()} rota={rota("2026-12-20")} />);
    expect(screen.getByLabelText("From")).toHaveValue("2026-12-20");
    expect(screen.getByLabelText(/To/)).toHaveValue("");
  });
});

describe("SpecialRotationDialog: what a special day runs", () => {
  const sre = (code: string, zoneCode: string, over: Record<string, unknown>) =>
    ({ id: code, code, shortCode: code, label: code, family: "SRE", zoneCode, dayScope: "WEEKDAY", startMinute: 0, endMinute: 0,
      authoringTimeZone: "Asia/Colombo", isOnCall: false, isEscalation: true, isRotation: true, crossesMidnight: false,
      colourToken: "TZ1", sortOrder: 0, ...over }) as ScheduleShift;

  it("names the Day/Night weekend and its hours", () => {
    const shifts = [
      sre("SRE_TZ3", "TZ3", { dayScope: "WEEKDAY", sharedAcrossTeams: true, startMinute: 1260, endMinute: 1800 }),
      sre("SRE_WE_DAY", "TZ1", { dayScope: "WEEKEND", shortCode: "Day", startMinute: 360, endMinute: 1080 }),
      sre("SRE_WE_NIGHT", "TZ3", { dayScope: "WEEKEND", shortCode: "Night", sharedAcrossTeams: true, startMinute: 1080, endMinute: 1800 }),
    ];
    render(<SpecialRotationDialog open onClose={vi.fn()} rota={rota()} shifts={shifts} />);
    expect(screen.getByText(/every day runs like a weekend/)).toHaveTextContent(
      "Day (06:00–18:00) and Night (18:00–06:00) instead of TZ1, TZ2 and TZ3",
    );
  });

  it("names the TZ1+2 / TZ3 weekend where the catalogue still serves it", () => {
    const shifts = [
      sre("SRE_TZ3", "TZ3", { dayScope: "ANY", sharedAcrossTeams: true, startMinute: 1260, endMinute: 1800 }),
      sre("SRE_WE_TZ1", "TZ1", { dayScope: "WEEKEND", shortCode: "TZ1+2", startMinute: 360, endMinute: 1260 }),
    ];
    render(<SpecialRotationDialog open onClose={vi.fn()} rota={rota()} shifts={shifts} />);
    expect(screen.getByText(/every day runs like a weekend/)).toHaveTextContent(
      "TZ1+2 (06:00–21:00) and TZ3 (21:00–06:00) instead of TZ1, TZ2 and TZ3",
    );
  });
});

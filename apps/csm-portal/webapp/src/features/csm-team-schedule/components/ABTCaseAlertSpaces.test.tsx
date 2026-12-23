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

import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { BackendApiError } from "@api/backend/client";
import type { JSX } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { ABTAlertOption, ABTAlertRule, ABTAlertRules } from "../types";
import { useCaseAlertDrafts } from "../utils/caseAlertDrafts";
import ABTCaseAlertSpaces from "./ABTCaseAlertSpaces";
import CaseAlertDraftsProvider from "./CaseAlertDraftsProvider";

vi.hoisted(() => {
  // The import tree reads this at module load (apiConfig throws without it).
  // The real value comes from public/config.js, which vitest does not load.
  window.config = {
    ...window.config,
    CSM_PORTAL_BACKEND_BASE_URL: "http://localhost:9090",
  };
});

const state: { data?: ABTAlertRules | null; isLoading: boolean; isError: boolean; testing?: string } = {
  isLoading: false,
  isError: false,
};
const create = vi.fn();
const update = vi.fn();
const remove = vi.fn();
const test = vi.fn();

vi.mock("../api/useABTAlertRules", () => ({
  useABTAlertRules: () => ({ data: state.data, isLoading: state.isLoading, isError: state.isError }),
  useCreateABTAlertRule: () => ({ mutateAsync: create, isPending: false }),
  useUpdateABTAlertRule: () => ({ mutateAsync: update, isPending: false }),
  useDeleteABTAlertRule: () => ({ mutateAsync: remove, isPending: false }),
  useTestABTAlertRule: () => ({ mutate: test, isPending: state.testing !== undefined, variables: state.testing }),
}));

// The provider also saves the other settings; none are changed here.
vi.mock("../api/useCaseAlertSettings", () => {
  const m = () => ({ mutateAsync: vi.fn(), isPending: false });
  return {
    useDeleteCaseAlertRoom: m,
    useDeleteCaseAlertRoute: m,
    useDeleteCaseAlertValue: m,
    useSaveCaseAlertRoom: m,
    useSaveCaseAlertRoute: m,
    useSaveCaseAlertValues: m,
    useSetCaseAlertWebhook: m,
  };
});

const ABTS = ["Atlas", "Castor", "Draco", "Phoenix", "Rigel", "Sirius", "Vega"].map((n) => ({
  key: n.toLowerCase(),
  name: n,
}));
const WEBHOOK = "https://chat.googleapis.com/v1/spaces/AAAA/messages?key=k&token=t";

/** When every test space was last saved: the baseline an edit sends. */
const SAVED_ON = "2026-11-18T00:00:00Z";

const space = (over: Partial<ABTAlertRule>): ABTAlertRule => ({
  id: "r1",
  team: { key: "draco", name: "Draco" },
  options: [
    { kind: "case_new", severities: [], slaLevels: [] },
    { kind: "case_wow", severities: [], slaLevels: [] },
  ],
  hasWebhook: true,
  webhookHint: "spaces/AAAA · …abcd",
  updatedBy: "rota.admin@example.test",
  updatedOn: SAVED_ON,
  canEdit: true,
  ...over,
});

function setSpaces(rules: ABTAlertRule[]) {
  state.data = { rules, abtTeams: ABTS, canManageEveryAbt: true };
}

/** What the America lead or an Americas Team lead is sent: every space
 *  editable, every-ABT ones too. */
function setLeadSpaces(rules: ABTAlertRule[]) {
  state.data = { rules, abtTeams: ABTS, canManageEveryAbt: true };
}

/** What Draco's Team lead is sent: every space, only Draco's editable, and
 *  only Draco to add a space for. */
function setDracoLeadSpaces(rules: ABTAlertRule[]) {
  state.data = {
    rules: rules.map((r) => ({ ...r, canEdit: !r.noAbt && r.team?.key === "draco" })),
    abtTeams: ABTS.filter((t) => t.key === "draco"),
    canManageEveryAbt: false,
  };
}

/** The section as a Team lead has it: on its own, with its own Submit. */
function renderStandalone() {
  return render(
    <CaseAlertDraftsProvider>
      <ABTCaseAlertSpaces standalone />
    </CaseAlertDraftsProvider>,
  );
}

/** CRE settings' pending list and Submit, as the tab shows them. */
function Pending(): JSX.Element {
  const drafts = useCaseAlertDrafts();
  return (
    <div>
      <ul aria-label="Pending changes">
        {drafts.changes.map((c) => (
          <li key={c.id}>{c.what}</li>
        ))}
      </ul>
      <button type="button" onClick={() => void drafts.submit("CRE")}>
        Submit CRE changes
      </button>
    </div>
  );
}

const onSaved = vi.fn();

function renderSection() {
  return render(
    <CaseAlertDraftsProvider>
      <ABTCaseAlertSpaces onSaved={onSaved} />
      <Pending />
    </CaseAlertDraftsProvider>,
  );
}

const pending = () =>
  within(screen.getByRole("list", { name: "Pending changes" }))
    .queryAllByRole("listitem")
    .map((li) => li.textContent);

/** Remove, then the row's own Remove that confirms it. */
function removeSpace(name: string) {
  fireEvent.click(screen.getByRole("button", { name: `Remove the ${name} space` }));
  fireEvent.click(screen.getByRole("button", { name: "Remove" }));
}

async function submit() {
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Submit CRE changes" }));
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
  state.isLoading = false;
  state.isError = false;
  state.testing = undefined;
  setSpaces([]);
});

/** An option with no severities or SLA levels. */
const none = (kind: ABTAlertOption["kind"]): ABTAlertOption => ({ kind, severities: [], slaLevels: [] });

describe("ABTCaseAlertSpaces for an ABT's Team lead", () => {
  it("may edit only its own ABT's spaces and sees the rest as view only", () => {
    setDracoLeadSpaces([
      space({ id: "all", team: null }),
      space({ id: "none", team: null, noAbt: true }),
      space({ id: "vega", team: { key: "vega", name: "Vega" } }),
      space({}),
    ]);
    renderStandalone();
    const rows = within(screen.getByRole("table")).getAllByRole("row").slice(1);
    const byName = (name: string) => rows.find((r) => within(r).getAllByRole("cell")[0].textContent === name)!;
    for (const name of ["All ABT teams", "No ABT assigned", "Vega"]) {
      expect(within(byName(name)).getByText("View only")).toBeInTheDocument();
      expect(within(byName(name)).queryByRole("button")).toBeNull();
    }
    expect(within(byName("Draco")).queryByText("View only")).toBeNull();
    expect(screen.getByRole("button", { name: "Edit the Draco space" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send test to the Draco space" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove the Draco space" })).toBeInTheDocument();
  });

  it("offers only its own ABT for a new space", () => {
    setDracoLeadSpaces([]);
    renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    const picker = within(dialog).getByRole("combobox", { name: /ABT/ });
    expect(within(picker).getAllByRole("option").map((o) => o.textContent)).toEqual(["Choose an ABT…", "Draco"]);
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Choose an ABT.");
  });

  it("offers only its own ABT when editing its space", () => {
    setDracoLeadSpaces([space({})]);
    renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    const picker = within(screen.getByRole("dialog")).getByRole("combobox", { name: /ABT/ });
    expect(within(picker).getAllByRole("option").map((o) => o.textContent)).toEqual(["Draco"]);
  });
});

describe("ABTCaseAlertSpaces for the America and Americas Team leads", () => {
  it("may edit the every-ABT spaces and an ABT's", () => {
    setLeadSpaces([space({ id: "all", team: null }), space({})]);
    renderStandalone();
    expect(screen.queryByText("View only")).toBeNull();
    expect(screen.getByRole("button", { name: "Edit the All ABT teams space" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit the Draco space" })).toBeInTheDocument();
  });

  it("still shows a space the server marks read-only as read-only", () => {
    setLeadSpaces([space({ id: "all", team: null, canEdit: false })]);
    renderStandalone();
    const rows = within(screen.getByRole("table")).getAllByRole("row");
    expect(within(rows[1]).getByText("View only")).toBeInTheDocument();
    expect(within(rows[1]).queryByRole("button")).toBeNull();
  });

  it("starts a new space on no ABT, offering All ABT teams, No ABT assigned and every ABT", () => {
    setLeadSpaces([]);
    renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    const picker = within(dialog).getByRole("combobox", { name: /ABT/ });
    expect(within(picker).getAllByRole("option").map((o) => o.textContent)).toEqual([
      "Choose an ABT…",
      "All ABT teams",
      "No ABT assigned",
      ...ABTS.map((t) => t.name),
    ]);
    expect(picker).toHaveDisplayValue("Choose an ABT…");
    // Every ABT is a choice, never the default.
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Choose an ABT, All ABT teams, or No ABT assigned.");
  });

  it("saves with its own Submit and says when it applies", async () => {
    setLeadSpaces([]);
    renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "draco" } });
    fireEvent.click(within(dialog).getByLabelText("Cases: WoW"));
    fireEvent.change(within(dialog).getByLabelText(/Google Chat webhook URL/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(screen.getByText("ABT space for Draco added")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Submit ABT changes" }));
    });
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ teamKey: "draco", webhookUrl: WEBHOOK }));
    expect(
      screen.getByText(/Saved 1 change\. Spaces apply at the alert service's next refresh \(every five minutes by default\)\./),
    ).toBeInTheDocument();
  });

  it("offers no Add to a reader with no ABT to add a space for", () => {
    state.data = { rules: [space({ id: "all", team: null, canEdit: false })], abtTeams: [], canManageEveryAbt: false };
    renderStandalone();
    expect(screen.queryByRole("button", { name: "Add chat space for an ABT" })).toBeNull();
  });
});

describe("ABTCaseAlertSpaces", () => {
  it("lists every ABT's spaces first, then by ABT, with their alerts one line per group and only a hint of the URL", () => {
    setSpaces([
      space({ id: "r1", team: { key: "vega", name: "Vega" } }),
      space({
        id: "r2",
        team: null,
        lastTestStatus: "delivered",
        options: [
          { kind: "case_new", severities: ["S0", "S1", "S2"], slaLevels: [] },
          { kind: "case_sla", severities: ["S0", "S3"], slaLevels: [75, 100] },
          none("security_report_new"),
          none("escalation"),
        ],
      }),
      space({ id: "r3" }),
    ]);
    renderSection();
    const rows = within(screen.getByRole("table", { name: "ABT case alert spaces" })).getAllByRole("row");
    expect(rows.map((r) => within(r).queryAllByRole("cell")[0]?.textContent)).toEqual([
      undefined,
      "All ABT teams",
      "Draco",
      "Vega",
    ]);
    // One line per group of alerts.
    const lines = (cell: HTMLElement) => Array.from(cell.children).map((c) => c.textContent);
    expect(lines(within(rows[1]).getAllByRole("cell")[1])).toEqual([
      "Cases: New S0–S2, SLA alerts S0, S3 75/100%",
      "Security reports: New",
      "Escalations",
    ]);
    expect(lines(within(rows[2]).getAllByRole("cell")[1])).toEqual(["Cases: New, WoW"]);
    // A past test's result is not kept on the row: it goes stale.
    expect(rows[1]).not.toHaveTextContent("Test delivered");
    expect(rows[2]).toHaveTextContent("spaces/AAAA · …abcd");
    expect(document.body.textContent).not.toContain("token=");
    expect(document.querySelector("summary")).toHaveTextContent(/ABT case alerts.*3 spaces/);
  });

  it("shows nothing to somebody the server refused", () => {
    state.data = null;
    renderSection();
    expect(screen.queryByText(/ABT case alerts/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add chat space for an ABT" })).not.toBeInTheDocument();
  });

  it("offers one ABT, All ABT teams, or No ABT assigned, nine choices in all", () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const options = within(screen.getByRole("combobox", { name: /ABT/ })).getAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual([
      "Choose an ABT…",
      "All ABT teams",
      "No ABT assigned",
      ...ABTS.map((t) => t.name),
    ]);
  });

  it("lays every alert out in one grid: a switch per alert, its choices always shown and disabled while it is off", () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    const grid = within(dialog).getByRole("table", { name: "Alerts" });
    expect(within(grid).getAllByRole("switch").map((s) => s.getAttribute("aria-label"))).toEqual([
      "Cases: New",
      "Cases: WoW",
      "Cases: Severity changes",
      "Cases: SLA alerts",
      "Security reports: New",
      "Security reports: WoW",
      "Security reports: SLA alerts",
      "Escalations: Every escalation",
    ]);
    expect(within(grid).getByRole("switch", { name: "Cases: New" })).toBeChecked();
    expect(within(grid).getByLabelText("Cases: New S2", { exact: false })).toBeEnabled();
    // An off alert keeps its cells in place, disabled: nothing moves when it is switched on.
    expect(within(grid).getByLabelText("Cases: SLA alerts S0", { exact: false })).toBeDisabled();
    expect(
      within(grid).getByRole("button", { name: "Remove the 75% checkpoint from Cases: SLA alerts" }),
    ).toBeDisabled();
    fireEvent.click(within(grid).getByRole("switch", { name: "Cases: SLA alerts" }));
    expect(
      within(grid).getByRole("button", { name: "Remove the 75% checkpoint from Cases: SLA alerts" }),
    ).toBeEnabled();
    // No checkpoint columns: only SLA alerts have checkpoints, on their own line.
    const head = within(grid).getAllByRole("rowgroup")[0];
    const headers = within(head)
      .getAllByRole("columnheader")
      .map((h) => h.textContent?.replace(/\s+/g, " ").trim());
    expect(headers).toEqual(["Alerts *", "Severity", "S0", "S1", "S2", "S3", "S4"]);
    expect(within(grid).queryByLabelText("Security reports: New S0", { exact: false })).not.toBeInTheDocument();
    expect(within(grid).queryByRole("group", { name: "Security reports: New checkpoints" })).not.toBeInTheDocument();
    expect(within(grid).getByRole("group", { name: "Security reports: SLA alerts checkpoints" })).toHaveTextContent(
      "50%×75%×100% (violated)×",
    );
    expect(within(grid).queryByLabelText("Escalations: Every escalation S0", { exact: false })).not.toBeInTheDocument();
  });

  it("keeps an alert's picks while it is switched off", () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByLabelText("Cases: New S4", { exact: false }));
    const newCases = within(dialog).getByRole("switch", { name: "Cases: New" });
    fireEvent.click(newCases);
    fireEvent.click(newCases);
    expect(within(dialog).getByLabelText("Cases: New S4", { exact: false })).not.toBeChecked();
    expect(within(dialog).getByLabelText("Cases: New S3", { exact: false })).toBeChecked();
  });

  it("adds a space as a pending change, saved with its options only on Submit CRE changes", async () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "draco" } });
    for (const s of ["S3", "S4"]) fireEvent.click(within(dialog).getByLabelText(`Cases: New ${s}`, { exact: false }));
    fireEvent.click(within(dialog).getByLabelText("Cases: Severity changes"));
    fireEvent.click(within(dialog).getByLabelText("Cases: SLA alerts"));
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove the 50% checkpoint from Cases: SLA alerts" }));
    fireEvent.click(within(dialog).getByLabelText("Security reports: New"));
    fireEvent.click(within(dialog).getByLabelText("Security reports: SLA alerts"));
    for (const l of ["50%", "75%"]) {
      fireEvent.click(
        within(dialog).getByRole("button", { name: `Remove the ${l} checkpoint from Security reports: SLA alerts` }),
      );
    }
    fireEvent.click(within(dialog).getByLabelText("Escalations: Every escalation"));
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(pending()).toEqual(["ABT space for Draco added"]);
    expect(onSaved).toHaveBeenCalledWith("ABT space for Draco added");
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(row).toHaveTextContent("Draco");
    expect(row).toHaveTextContent("New, waits for Submit");
    expect(create).not.toHaveBeenCalled();

    await submit();
    expect(create).toHaveBeenCalledWith({
      teamKey: "draco",
      options: [
        { kind: "case_new", severities: ["S0", "S1", "S2"], slaLevels: [] },
        { kind: "case_wow", severities: [], slaLevels: [] },
        { kind: "case_severity_changed", severities: [], slaLevels: [] },
        { kind: "case_sla", severities: [], slaLevels: [75, 100] },
        { kind: "security_report_new", severities: [], slaLevels: [] },
        { kind: "security_report_sla", severities: [], slaLevels: [100] },
        { kind: "escalation", severities: [], slaLevels: [] },
      ],
      webhookUrl: WEBHOOK,
    });
    expect(pending()).toEqual([]);
  });

  it("keeps two new spaces for the same choice apart", async () => {
    renderSection();
    for (const hook of [WEBHOOK, WEBHOOK.replace("AAAA", "BBBB")]) {
      fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
      const dialog = screen.getByRole("dialog");
      fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "" } });
      fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: hook } });
      fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    }
    expect(pending()).toEqual(["ABT space for All ABT teams added", "ABT space for All ABT teams added"]);
    await submit();
    expect(create).toHaveBeenCalledTimes(2);
    expect(create.mock.calls.map(([input]) => input.teamKey)).toEqual(["", ""]);
  });

  it("keeps new spaces apart when the section is closed and opened between them", async () => {
    const tree = (shown: boolean) => (
      <CaseAlertDraftsProvider>
        {shown ? <ABTCaseAlertSpaces onSaved={onSaved} /> : null}
        <Pending />
      </CaseAlertDraftsProvider>
    );
    const { rerender } = render(tree(true));
    const addSpace = (hook: string) => {
      fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
      const dialog = screen.getByRole("dialog");
      fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "" } });
      fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: hook } });
      fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    };
    addSpace(WEBHOOK);
    rerender(tree(false));
    rerender(tree(true));
    addSpace(WEBHOOK.replace("AAAA", "BBBB"));
    expect(pending()).toHaveLength(2);
    await submit();
    expect(create).toHaveBeenCalledTimes(2);
  });

  it("shows a saved space's team that is no longer an ABT, and keeps it", async () => {
    setSpaces([space({ team: { key: "orion", name: "Orion" } })]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Orion space" }));
    const picker = within(screen.getByRole("dialog")).getByRole("combobox", { name: /ABT/ });
    expect(picker).toHaveValue("orion");
    expect(within(picker).getByRole("option", { selected: true })).toHaveTextContent("Orion (no longer an ABT)");
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual(["ABT space for Orion changed"]);
  });

  it("picks up to three SLA checkpoints of any 5% from 10 to 100, saved in order", async () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "draco" } });
    const sla = within(dialog).getByRole("group", { name: "Cases: SLA alerts checkpoints" });
    // A new SLA alert starts at 50/75/100, which is the most there may be.
    expect(sla).toHaveTextContent("50%×75%×100% (violated)×three max");
    expect(within(sla).queryByRole("combobox")).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByLabelText("Cases: SLA alerts"));
    for (const l of ["50%", "75%"]) {
      fireEvent.click(within(sla).getByRole("button", { name: `Remove the ${l} checkpoint from Cases: SLA alerts` }));
    }
    const level = within(sla).getByRole("combobox", { name: "New checkpoint for Cases: SLA alerts" });
    const addButton = within(sla).getByRole("button", { name: "Add the checkpoint to Cases: SLA alerts" });
    expect(within(level).getAllByRole("option").map((o) => o.textContent)).toEqual([
      "Level…",
      ...[10, 15, 20, 25, 30, 35, 40, 45, 50, 55, 60, 65, 70, 75, 80, 85, 90, 95].map((l) => `${l}%`),
    ]);
    expect(addButton).toBeDisabled();
    // Choosing a level (as arrowing through the list does) adds nothing; Add does.
    fireEvent.change(level, { target: { value: "45" } });
    fireEvent.change(level, { target: { value: "90" } });
    expect(sla).not.toHaveTextContent("45%×");
    fireEvent.click(addButton);
    fireEvent.change(within(sla).getByRole("combobox"), { target: { value: "30" } });
    fireEvent.click(within(sla).getByRole("button", { name: "Add the checkpoint to Cases: SLA alerts" }));
    expect(sla).toHaveTextContent("30%×90%×100% (violated)×three max");
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));

    await submit();
    expect(create).toHaveBeenCalledWith({
      teamKey: "draco",
      options: [
        { kind: "case_new", severities: [], slaLevels: [] },
        { kind: "case_wow", severities: [], slaLevels: [] },
        { kind: "case_sla", severities: [], slaLevels: [30, 90, 100] },
      ],
      webhookUrl: WEBHOOK,
    });
  });

  it("shows a saved space's SLA checkpoints in its line and its dialog", () => {
    setSpaces([space({ options: [{ kind: "case_sla", severities: [], slaLevels: [25, 90] }] })]);
    renderSection();
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(within(row).getAllByRole("cell")[1]).toHaveTextContent(/^Cases: SLA alerts 25\/90%$/);
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("group", { name: "Cases: SLA alerts checkpoints" })).toHaveTextContent(
      /^Checkpoints25%×90%×Level…/,
    );
    // Saved as it is: no change.
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual([]);
  });

  it("changes a saved space, keeping its URL when the box is left empty", async () => {
    setSpaces([space({ options: [{ kind: "case_new", severities: ["S0"], slaLevels: [] }, none("case_wow")] })]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText(/Leave empty to keep the saved URL \(spaces\/AAAA/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Cases: New S0", { exact: false })).toBeChecked();
    expect(within(dialog).getByLabelText("Cases: New S1", { exact: false })).not.toBeChecked();
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "" } });
    for (const s of ["S1", "S2", "S3", "S4"]) {
      fireEvent.click(within(dialog).getByLabelText(`Cases: New ${s}`, { exact: false }));
    }
    fireEvent.click(within(dialog).getByLabelText("Cases: WoW"));
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));

    expect(pending()).toEqual(["ABT space for All ABT teams changed"]);
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(row).toHaveTextContent("All ABT teams");
    expect(row).toHaveTextContent("Change waits for Submit");

    await submit();
    expect(update).toHaveBeenCalledWith({
      id: "r1",
      input: {
        teamKey: "",
        options: [{ kind: "case_new", severities: [], slaLevels: [] }],
        expectedUpdatedOn: SAVED_ON,
      },
    });
  });

  it("sends only the fields the lead changed, so another lead's change to the rest stays", async () => {
    setSpaces([space({}), space({ id: "r2", team: { key: "vega", name: "Vega" } })]);
    renderSection();
    const newURL = WEBHOOK.replace("AAAA", "BBBB");
    // Only the webhook URL.
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.change(within(screen.getByRole("dialog")).getByPlaceholderText(/v1\/spaces/), {
      target: { value: newURL },
    });
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    // The alerts, then the URL on top: both are kept, the ABT is not sent.
    fireEvent.click(screen.getByRole("button", { name: "Edit the Vega space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit the Vega space" }));
    expect(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW")).not.toBeChecked();
    fireEvent.change(within(screen.getByRole("dialog")).getByPlaceholderText(/v1\/spaces/), {
      target: { value: newURL },
    });
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual(["ABT space for Draco changed", "ABT space for Vega changed"]);

    await submit();
    expect(update).toHaveBeenCalledWith({ id: "r1", input: { webhookUrl: newURL, expectedUpdatedOn: SAVED_ON } });
    expect(update).toHaveBeenCalledWith({ id: "r2", input: { options: [none("case_new")], webhookUrl: newURL, expectedUpdatedOn: SAVED_ON } });
  });

  it("reads every severity listed as no filter, so a URL-only edit sends only the URL", async () => {
    // Saved through the API with each severity named, out of order; the dialog
    // ticks all five and would send them as none.
    const every: ABTAlertOption = { kind: "case_new", severities: ["S4", "S0", "S2", "S1", "S3"], slaLevels: [] };
    setSpaces([
      space({ options: [every, { kind: "case_sla", severities: [], slaLevels: [100, 50] }] }),
      space({ id: "r2", team: { key: "vega", name: "Vega" }, options: [every] }),
    ]);
    renderSection();
    const newURL = WEBHOOK.replace("AAAA", "BBBB");
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.change(within(screen.getByRole("dialog")).getByPlaceholderText(/v1\/spaces/), {
      target: { value: newURL },
    });
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    // Narrowing every severity to some is still a change.
    fireEvent.click(screen.getByRole("button", { name: "Edit the Vega space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: New S4", { exact: false }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));

    await submit();
    expect(update).toHaveBeenCalledWith({ id: "r1", input: { webhookUrl: newURL, expectedUpdatedOn: SAVED_ON } });
    expect(update).toHaveBeenCalledWith({
      id: "r2",
      input: {
        options: [{ kind: "case_new", severities: ["S0", "S1", "S2", "S3"], slaLevels: [] }],
        expectedUpdatedOn: SAVED_ON,
      },
    });
  });

  it("holds each row's Undo while Submit runs, and gives it back when a removal fails", async () => {
    setSpaces([space({})]);
    let fail: (e: Error) => void = () => {};
    remove.mockReturnValueOnce(new Promise((_, reject) => (fail = reject)));
    renderSection();
    removeSpace("Draco");
    const undo = screen.getByRole("button", { name: "Undo ABT space for Draco removed" });
    expect(undo).toBeEnabled();
    await submit();
    // The removal is on its way: an Undo now would not stop it.
    expect(remove).toHaveBeenCalledWith("r1");
    expect(undo).toBeDisabled();
    await act(async () => fail(new Error("entity-service is unavailable")));
    expect(undo).toBeEnabled();
    expect(pending()).toEqual(["ABT space for Draco removed"]);
  });

  it("counts removing a space someone already removed as done, so later changes still save", async () => {
    setSpaces([space({}), space({ id: "r2", team: { key: "vega", name: "Vega" } })]);
    remove.mockRejectedValueOnce(new BackendApiError(404, "no such ABT case alert space"));
    renderSection();
    removeSpace("Draco");
    removeSpace("Vega");
    await submit();
    expect(remove).toHaveBeenCalledWith("r1");
    expect(remove).toHaveBeenCalledWith("r2");
    expect(pending()).toEqual([]);
  });

  it("removes a saved space on Submit, and Undo takes the removal back", async () => {
    setSpaces([space({})]);
    renderSection();
    removeSpace("Draco");
    expect(pending()).toEqual(["ABT space for Draco removed"]);
    expect(screen.getByText("Removed when you Submit")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Undo / })).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: /^Undo / }));
    expect(pending()).toEqual([]);
    // Focus goes to the row's Edit, not to the page.
    expect(screen.getByRole("button", { name: "Edit the Draco space" })).toHaveFocus();

    removeSpace("Draco");
    await submit();
    expect(remove).toHaveBeenCalledWith("r1");
  });

  it("brings back a pending edit when a removal is undone", () => {
    setSpaces([space({})]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual(["ABT space for Draco changed"]);

    removeSpace("Draco");
    expect(pending()).toEqual(["ABT space for Draco removed"]);
    fireEvent.click(screen.getByRole("button", { name: /^Undo / }));
    expect(pending()).toEqual(["ABT space for Draco changed"]);
  });

  it("brings back a pending edit when the removal is undone from the Submit bar's list", () => {
    setLeadSpaces([space({})]);
    renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    removeSpace("Draco");
    const bar = screen.getByRole("region", { name: "ABT case alert changes to submit" });
    fireEvent.click(within(bar).getByRole("button", { name: "Undo: ABT space for Draco removed" }));
    expect(within(bar).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["ABT space for Draco changed×"]);
  });

  it("brings back a pending edit on Undo after the section was closed and opened again", () => {
    setSpaces([space({})]);
    const view = renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    removeSpace("Draco");

    // Switching to SRE or the paging view unmounts the section; the pending
    // changes live above it and stay.
    view.rerender(
      <CaseAlertDraftsProvider>
        <Pending />
      </CaseAlertDraftsProvider>,
    );
    view.rerender(
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces onSaved={onSaved} />
        <Pending />
      </CaseAlertDraftsProvider>,
    );
    expect(pending()).toEqual(["ABT space for Draco removed"]);
    fireEvent.click(screen.getByRole("button", { name: /^Undo / }));
    expect(pending()).toEqual(["ABT space for Draco changed"]);
  });

  it("adds no change when the dialog is saved as the space already is", () => {
    setSpaces([space({})]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual([]);

    // Changing it and changing it back drops the pending change too.
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual(["ABT space for Draco changed"]);
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual([]);
  });

  it("asks before removing a space, and Cancel leaves it as it was", () => {
    setSpaces([space({})]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Remove the Draco space" }));
    expect(screen.getByText("Remove? Its alerts stop when you Submit.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove" })).toHaveFocus();
    expect(pending()).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByText("Remove? Its alerts stop when you Submit.")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove the Draco space" })).toHaveFocus();
    expect(pending()).toEqual([]);
  });

  it("drops a pending change to a space that is then removed", async () => {
    setSpaces([space({})]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(screen.getByRole("button", { name: "Edit the Draco space" })).toHaveFocus();

    removeSpace("Draco");
    expect(pending()).toEqual(["ABT space for Draco removed"]);
    await submit();
    expect(update).not.toHaveBeenCalled();
    expect(remove).toHaveBeenCalledWith("r1");
  });

  it("holds Send test while a new webhook URL waits for Submit, and says why on the page", () => {
    setSpaces([space({})]);
    renderSection();
    expect(screen.queryByText("Submit the new webhook URL first")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), {
      target: { value: WEBHOOK.replace("AAAA", "BBBB") },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    const send = screen.getByRole("button", { name: "Send test to the Draco space" });
    expect(send).toBeDisabled();
    expect(send).toHaveAccessibleDescription("Submit the new webhook URL first");
  });

  it("sends a test card to a saved space at once, and says how it went", () => {
    setSpaces([space({})]);
    renderSection();
    test.mockImplementationOnce((_id, opts) => opts.onSuccess({ lastTestStatus: "delivered" }));
    fireEvent.click(screen.getByRole("button", { name: "Send test to the Draco space" }));
    expect(test).toHaveBeenCalledWith("r1", expect.anything());
    expect(screen.getByRole("status")).toHaveTextContent("Test card sent to the Draco space.");
    expect(pending()).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();

    test.mockImplementationOnce((_id, opts) => opts.onSuccess({ lastTestStatus: "failed" }));
    fireEvent.click(screen.getByRole("button", { name: "Send test to the Draco space" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Google Chat did not take the test card for the Draco space.");
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says when a test card is on its way", () => {
    setSpaces([space({}), space({ id: "r2", team: { key: "vega", name: "Vega" } })]);
    state.testing = "r1";
    renderSection();
    expect(screen.getByRole("button", { name: "Sending test to the Draco space" })).toHaveTextContent("Sending…");
    expect(screen.getByRole("button", { name: "Send test to the Vega space" })).toHaveTextContent("Send test");
  });

  it("says when the spaces are loading or could not be loaded", () => {
    state.data = undefined;
    state.isLoading = true;
    const { rerender } = renderSection();
    expect(screen.getByText("Loading the ABT case alert spaces…")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add chat space for an ABT" })).not.toBeInTheDocument();

    state.isLoading = false;
    state.isError = true;
    rerender(
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces onSaved={onSaved} />
        <Pending />
      </CaseAlertDraftsProvider>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Could not load the ABT case alert spaces. Reload the page to try again.",
    );
  });

  it("shows nothing on the CRE tab until the list has loaded, nor after it failed", () => {
    state.data = undefined;
    state.isLoading = true;
    const { container, rerender } = renderStandalone();
    expect(container).toBeEmptyDOMElement();

    state.isLoading = false;
    state.isError = true;
    rerender(
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces standalone />
      </CaseAlertDraftsProvider>,
    );
    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("moves focus to the row's Edit after Undo of a pending edit, and to Add when the row goes", () => {
    setSpaces([space({})]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    fireEvent.click(screen.getByRole("button", { name: "Undo ABT space for Draco changed" }));
    expect(pending()).toEqual([]);
    expect(screen.getByRole("button", { name: "Edit the Draco space" })).toHaveFocus();

    // A new space's row goes with its Undo: focus goes to Add.
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "vega" } });
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    fireEvent.click(screen.getByRole("button", { name: "Undo ABT space for Vega added" }));
    expect(pending()).toEqual([]);
    expect(screen.getByRole("button", { name: "Add chat space for an ABT" })).toHaveFocus();
  });

  it("says how to add the first space", () => {
    renderSection();
    expect(screen.getByText(/No spaces yet\. Add one/)).toBeInTheDocument();
  });

  it("moves focus to the field an error is about, marked invalid, and names each severity", async () => {
    renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByLabelText("Cases: New S0, Catastrophic")).toBeChecked();
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    const picker = within(dialog).getByRole("combobox", { name: /ABT/ });
    await waitFor(() => expect(picker).toHaveFocus());
    expect(picker).toHaveAttribute("aria-invalid", "true");
    fireEvent.change(picker, { target: { value: "draco" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    const urlBox = within(dialog).getByPlaceholderText(/v1\/spaces/);
    await waitFor(() => expect(urlBox).toHaveFocus());
    expect(urlBox).toHaveAttribute("aria-invalid", "true");
    expect(picker).not.toHaveAttribute("aria-invalid");
  });

  it("keeps a pending space's ABT when a sync takes it off the list, never widening it to every ABT", async () => {
    const { rerender } = renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "vega" } });
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    state.data = { ...state.data!, abtTeams: ABTS.filter((t) => t.key !== "vega") };
    rerender(
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces standalone />
      </CaseAlertDraftsProvider>,
    );
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(within(row).getAllByRole("cell")[0]).toHaveTextContent("vega");
    expect(row).not.toHaveTextContent("All ABT teams");
  });

  it("sends the space's updatedOn as it was opened, and starts again from the latest after a 409", async () => {
    setLeadSpaces([space({})]);
    // A new element each time, so rerender renders again.
    const tree = () => (
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces standalone />
      </CaseAlertDraftsProvider>
    );
    const { rerender } = render(tree());
    const edit = (click: string) => {
      fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
      fireEvent.click(within(screen.getByRole("dialog")).getByLabelText(click));
      fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    };
    edit("Cases: WoW");
    // Another lead switches on escalations, and the list is read again.
    const LATER = "2026-11-19T00:00:00Z";
    const theirs = [...space({}).options, none("escalation")];
    setLeadSpaces([space({ options: theirs, updatedOn: LATER })]);
    rerender(tree());
    const row = () => within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(row()).toHaveTextContent("Changed by someone else since; Edit to make your change again");
    // The server refuses the old copy, and the change stays pending.
    const msg =
      "This space was changed by someone else after you opened it; reopen it to see the latest and make your change again.";
    update.mockRejectedValueOnce(new BackendApiError(409, msg));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Submit ABT changes" }));
    });
    expect(update).toHaveBeenCalledWith({ id: "r1", input: { options: [none("case_new")], expectedUpdatedOn: SAVED_ON } });
    expect(screen.getByRole("alert")).toHaveTextContent(msg);
    expect(screen.getByRole("listitem")).toHaveTextContent("ABT space for Draco changed");

    // Edit opens the space as it is now, says so, and the change made again
    // keeps the other lead's escalations and goes from the latest updatedOn.
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("status")).toHaveTextContent("Someone else changed this space");
    expect(within(dialog).getByLabelText("Cases: WoW")).toBeChecked();
    expect(within(dialog).getByLabelText("Escalations: Every escalation")).toBeChecked();
    fireEvent.click(within(dialog).getByLabelText("Cases: WoW"));
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(screen.getAllByRole("listitem")).toHaveLength(1);
    expect(row()).toHaveTextContent("Change waits for Submit");
    update.mockResolvedValueOnce(undefined);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Submit ABT changes" }));
    });
    expect(update).toHaveBeenLastCalledWith({
      id: "r1",
      input: { options: [none("case_new"), none("escalation")], expectedUpdatedOn: LATER },
    });
  });

  it("asks for an ABT again when a list read drops the one a new space had chosen", () => {
    // A new element each time, so rerender renders again.
    const tree = () => (
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces standalone />
      </CaseAlertDraftsProvider>
    );
    const { rerender } = render(tree());
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const picker = () => within(screen.getByRole("dialog")).getByRole("combobox", { name: /ABT/ });
    fireEvent.change(picker(), { target: { value: "vega" } });
    fireEvent.change(within(screen.getByRole("dialog")).getByPlaceholderText(/v1\/spaces/), {
      target: { value: WEBHOOK },
    });
    state.data = { ...state.data!, abtTeams: ABTS.filter((t) => t.key !== "vega") };
    rerender(tree());
    expect(picker()).toHaveValue("\u0000choose");
    expect(picker()).toHaveDisplayValue("Choose an ABT…");
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(within(screen.getByRole("dialog")).getByRole("alert")).toHaveTextContent("Choose an ABT");
    expect(screen.queryByRole("listitem")).not.toBeInTheDocument();
  });

  it("shows each space's last test, and counts changes not submitted in the summary", () => {
    setLeadSpaces([space({ lastTestStatus: "failed", lastTestAt: "2026-11-18T10:00:00Z" })]);
    renderStandalone();
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(row).toHaveTextContent("Last test: failed ·");
    expect(document.querySelector("summary")).toHaveTextContent(/1 space$/);
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    expect(document.querySelector("summary")).toHaveTextContent("1 space · 1 not submitted");
  });

  it("shows a pending edit of a space removed elsewhere, with only Undo", () => {
    setLeadSpaces([space({})]);
    const { rerender } = renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    setLeadSpaces([]);
    rerender(
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces standalone />
      </CaseAlertDraftsProvider>,
    );
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(row).toHaveTextContent("This space was removed elsewhere");
    // Shown as it was left in the dialog, though only the alerts are sent.
    expect(within(row).getAllByRole("cell")[0]).toHaveTextContent("Draco");
    expect(within(row).getAllByRole("cell")[1]).toHaveTextContent("Cases: New");
    expect(within(row).queryByRole("button", { name: /^Edit / })).not.toBeInTheDocument();
    fireEvent.click(within(row).getByRole("button", { name: /^Undo / }));
    expect(screen.queryByText("This space was removed elsewhere")).not.toBeInTheDocument();
  });

  it("shows each error under the field it is about, linked to that field", () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    const add = () => fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    const picker = within(dialog).getByRole("combobox", { name: /ABT/ });
    const urlBox = within(dialog).getByPlaceholderText(/v1\/spaces/);
    const linked = (field: HTMLElement) =>
      expect(within(dialog).getByRole("alert")).toHaveAttribute("id", field.getAttribute("aria-errormessage"));

    add();
    // Under the ABT picker, before the alerts grid.
    expect(within(dialog).getByRole("alert").previousElementSibling).toContainElement(picker);
    linked(picker);

    fireEvent.change(picker, { target: { value: "draco" } });
    fireEvent.click(within(dialog).getByLabelText("Cases: New"));
    fireEvent.click(within(dialog).getByLabelText("Cases: WoW"));
    add();
    // Under the alerts grid.
    expect(within(dialog).getByRole("alert").previousElementSibling).toContainElement(
      within(dialog).getByRole("table", { name: "Alerts" }),
    );
    linked(within(dialog).getByRole("switch", { name: "Cases: New" }));

    fireEvent.click(within(dialog).getByLabelText("Cases: New"));
    add();
    // Under the webhook URL and its help.
    expect(within(dialog).getByRole("alert").parentElement).toContainElement(urlBox);
    linked(urlBox);
  });

  it("keeps a row's Remove quiet until it is confirmed", () => {
    setSpaces([space({})]);
    renderSection();
    const remove = screen.getByRole("button", { name: "Remove the Draco space" });
    expect(remove).not.toHaveClass("danger");
    fireEvent.click(remove);
    expect(screen.getByRole("button", { name: "Remove" })).toHaveClass("danger");
  });

  it("refuses a space without an alert, an alert with nothing picked, or a bad URL", () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    const add = () => fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    add();
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Choose an ABT, All ABT teams, or No ABT assigned.");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "" } });
    add();
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Paste the space's Google Chat webhook URL");
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), {
      target: { value: "https://example.com/hook" },
    });
    add();
    expect(within(dialog).getByRole("alert")).toHaveTextContent("isn't a Google Chat webhook URL");
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });

    for (const s of ["S0", "S1", "S2", "S3", "S4"]) {
      fireEvent.click(within(dialog).getByLabelText(`Cases: New ${s}`, { exact: false }));
    }
    add();
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Pick a severity for Cases: New, or switch it off.");
    fireEvent.click(within(dialog).getByLabelText("Cases: New"));

    fireEvent.click(within(dialog).getByLabelText("Security reports: SLA alerts"));
    for (const l of ["50%", "75%", "100%"]) {
      fireEvent.click(
        within(dialog).getByRole("button", { name: `Remove the ${l} checkpoint from Security reports: SLA alerts` }),
      );
    }
    add();
    expect(within(dialog).getByRole("alert")).toHaveTextContent(
      "Pick an SLA checkpoint for Security reports: SLA alerts, or switch it off.",
    );
    fireEvent.click(within(dialog).getByLabelText("Security reports: SLA alerts"));

    fireEvent.click(within(dialog).getByLabelText("Cases: WoW"));
    add();
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Switch on at least one alert.");
    expect(pending()).toEqual([]);
  });
});

describe("ABTCaseAlertSpaces: No ABT assigned", () => {
  const noAbt = (over: Partial<ABTAlertRule> = {}) => space({ id: "n1", team: null, noAbt: true, ...over });

  it("lists a No ABT space right after every ABT's, and names it in its actions", () => {
    setSpaces([space({ id: "r1", team: { key: "atlas", name: "Atlas" } }), noAbt(), space({ id: "r2", team: null })]);
    renderSection();
    const rows = within(screen.getByRole("table", { name: "ABT case alert spaces" })).getAllByRole("row");
    expect(rows.map((r) => within(r).queryAllByRole("cell")[0]?.textContent)).toEqual([
      undefined,
      "All ABT teams",
      "No ABT assigned",
      "Atlas",
    ]);
    expect(screen.getByRole("button", { name: "Edit the space for cases with no ABT" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send test to the space for cases with no ABT" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Remove the space for cases with no ABT" })).toBeInTheDocument();
  });

  it("adds a No ABT space as noAbt with no teamKey", async () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add chat space for an ABT" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByRole("combobox", { name: /ABT/ }), { target: { value: "\u0000noabt" } });
    expect(within(dialog).getByRole("combobox", { name: /ABT/ })).toHaveDisplayValue("No ABT assigned");
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: WEBHOOK } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual(["ABT space for cases with no ABT added"]);
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(within(row).getAllByRole("cell")[0]).toHaveTextContent("No ABT assigned");

    await submit();
    expect(create).toHaveBeenCalledWith({ noAbt: true, options: [none("case_new"), none("case_wow")], webhookUrl: WEBHOOK });
  });

  it("opens a No ABT space on its choice, titled for it, and a URL-only edit sends only the URL", async () => {
    setSpaces([noAbt()]);
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Edit the space for cases with no ABT" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("heading")).toHaveTextContent("Edit the space for cases with no ABT");
    expect(within(dialog).getByRole("combobox", { name: /ABT/ })).toHaveDisplayValue("No ABT assigned");
    const newURL = WEBHOOK.replace("AAAA", "BBBB");
    fireEvent.change(within(dialog).getByPlaceholderText(/v1\/spaces/), { target: { value: newURL } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add to changes" }));
    expect(pending()).toEqual(["ABT space for cases with no ABT changed"]);

    await submit();
    expect(update).toHaveBeenCalledWith({ id: "n1", input: { webhookUrl: newURL, expectedUpdatedOn: SAVED_ON } });
  });

  it("moves a space to No ABT with noAbt alone, and back with a teamKey, every ABT's included", async () => {
    setSpaces([space({}), noAbt(), noAbt({ id: "n2" })]);
    renderSection();
    const pick = (value: string) => {
      fireEvent.change(within(screen.getByRole("dialog")).getByRole("combobox", { name: /ABT/ }), {
        target: { value },
      });
      fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    };
    fireEvent.click(screen.getByRole("button", { name: "Edit the Draco space" }));
    pick("\u0000noabt");
    const edits = screen.getAllByRole("button", { name: "Edit the space for cases with no ABT" });
    // The moved Draco space now reads as a No ABT space too.
    expect(edits).toHaveLength(3);
    fireEvent.click(edits[1]);
    pick("");
    fireEvent.click(screen.getAllByRole("button", { name: "Edit the space for cases with no ABT" })[1]);
    pick("vega");
    expect(pending()).toEqual([
      "ABT space for cases with no ABT changed",
      "ABT space for All ABT teams changed",
      "ABT space for Vega changed",
    ]);
    const names = within(screen.getByRole("table"))
      .getAllByRole("row")
      .map((r) => within(r).queryAllByRole("cell")[0]?.textContent);
    expect(names).toEqual([undefined, "All ABT teams", "No ABT assigned", "Vega"]);

    await submit();
    expect(update).toHaveBeenCalledWith({ id: "r1", input: { noAbt: true, expectedUpdatedOn: SAVED_ON } });
    expect(update).toHaveBeenCalledWith({ id: "n1", input: { teamKey: "", expectedUpdatedOn: SAVED_ON } });
    expect(update).toHaveBeenCalledWith({ id: "n2", input: { teamKey: "vega", expectedUpdatedOn: SAVED_ON } });
  });

  it("shows a pending edit of a No ABT space removed elsewhere under its own name", () => {
    setLeadSpaces([noAbt()]);
    const { rerender } = renderStandalone();
    fireEvent.click(screen.getByRole("button", { name: "Edit the space for cases with no ABT" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Cases: WoW"));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add to changes" }));
    setLeadSpaces([]);
    rerender(
      <CaseAlertDraftsProvider>
        <ABTCaseAlertSpaces standalone />
      </CaseAlertDraftsProvider>,
    );
    const row = within(screen.getByRole("table")).getAllByRole("row")[1];
    expect(row).toHaveTextContent("This space was removed elsewhere");
    expect(within(row).getAllByRole("cell")[0]).toHaveTextContent("No ABT assigned");
  });

  it("names a No ABT space in its removal and its test card", () => {
    setSpaces([noAbt()]);
    renderSection();
    test.mockImplementationOnce((_id, opts) => opts.onSuccess({ lastTestStatus: "delivered" }));
    fireEvent.click(screen.getByRole("button", { name: "Send test to the space for cases with no ABT" }));
    expect(screen.getByRole("status")).toHaveTextContent("Test card sent to the space for cases with no ABT.");
    fireEvent.click(screen.getByRole("button", { name: "Remove the space for cases with no ABT" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(pending()).toEqual(["ABT space for cases with no ABT removed"]);
  });
});

// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { JSX, ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useNavigate } from "react-router";

const getMock = vi.fn();
const postMock = vi.fn();
const putMock = vi.fn();
const patchMock = vi.fn();

vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: { email: "admin@example.com" }, isLoading: false, isError: false, error: null }),
}));

vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {},
  useBackendApi: () => ({ get: getMock, post: postMock, put: putMock, patch: patchMock, delete: vi.fn() }),
}));

import CsmAuditLogPage from "@features/csm-admin/audit-log/CsmAuditLogPage";

function renderPage(url = "/"): ReturnType<typeof render> {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[url]}>
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    </MemoryRouter>
  );
  return render(<CsmAuditLogPage />, { wrapper });
}

const tables = [
  {
    schemaName: "public", tableName: "account", status: "AUDITED", keyColumns: ["id"],
    excludedColumns: ["sync_time_stamp"], maskedColumns: ["phone"], reason: null, registeredOn: "2026-11-01T00:00:00Z", triggerPresent: true,
  },
  {
    schemaName: "public", tableName: "widget", status: "UNREGISTERED", keyColumns: [],
    excludedColumns: [], maskedColumns: [], reason: null, registeredOn: null, triggerPresent: false,
  },
  {
    schemaName: "public", tableName: "gadget", status: "NOT_AUDITED", keyColumns: ["id"],
    excludedColumns: ["note"], maskedColumns: [], reason: "retired", registeredOn: "2026-10-01T00:00:00Z", triggerPresent: false,
  },
];

const columns = [
  { columnName: "id", dataType: "uuid", isKey: true, isBinary: false },
  { columnName: "name", dataType: "text", isKey: false, isBinary: false },
  { columnName: "secret", dataType: "text", isKey: false, isBinary: false },
  { columnName: "blob", dataType: "bytea", isKey: false, isBinary: true },
];

const entry = (over: Record<string, unknown>) => ({
  id: "0199aaaa-0000-7000-8000-000000000001", createdOn: "2026-12-02T08:30:00Z", schemaName: "public", tableName: "account",
  recordId: "42", fieldName: "name", action: "UPDATE", oldValue: "Acme", newValue: "Acme Ltd", createdBy: "admin@example.com",
  transactionId: 7, requestId: null, ...over,
});

const changeRequest = (over: Record<string, unknown>) => ({
  id: "0199bbbb-0000-7000-8000-000000000001", tableName: "widget", action: "START", keyColumns: [], excludedColumns: ["note"],
  maskedColumns: [], reason: null, requestedBy: "other@example.com", requestedOn: "2026-12-03T08:00:00Z",
  expiresOn: "2026-12-10T08:00:00Z", status: "PENDING", decidedBy: null, decidedOn: null, decisionNote: null, ...over,
});

let requestRows: unknown[] = [];
/** What a POST to /audit-log/requests... answers; a test can hold it open. */
let requestAnswer: (path: string) => Promise<unknown> = async (path) =>
  changeRequest({ status: path.endsWith("/approve") ? "APPROVED" : "PENDING" });

function mockApi(searchPages: Array<{ entries: unknown[]; nextCursor: string }>): void {
  requestRows = [];
  requestAnswer = async (path) => changeRequest({ status: path.endsWith("/approve") ? "APPROVED" : "PENDING" });
  getMock.mockImplementation(async (path: string) => {
    if (path === "/audit-log/tables") return { tables };
    if (path.endsWith("/columns")) return { columns };
    if (path.startsWith("/audit-log/requests")) return { requests: requestRows };
    throw new Error(`unexpected GET ${path}`);
  });
  let call = 0;
  postMock.mockImplementation(async (path: string) => {
    if (path.startsWith("/audit-log/requests")) return requestAnswer(path);
    const page = searchPages[Math.min(call, searchPages.length - 1)];
    call += 1;
    return { ...page, from: "", to: "" };
  });
}

const searchCalls = (): unknown[][] => postMock.mock.calls.filter((c) => !String(c[0]).startsWith("/audit-log/requests"));

describe("CsmAuditLogPage: the log", () => {
  beforeEach(() => {
    for (const m of [getMock, postMock, putMock, patchMock]) m.mockReset();
  });

  it("opens on the last week, 25 rows, and shows what changed", async () => {
    mockApi([{ entries: [entry({}), entry({ id: "0199aaaa-0000-7000-8000-000000000002", fieldName: "phone", oldValue: "[hidden]", newValue: "[hidden]" })], nextCursor: "" }]);
    renderPage();
    expect(await screen.findByText("Acme Ltd")).toBeInTheDocument();
    expect(screen.getAllByText("hidden")).toHaveLength(2);

    const [path, body] = postMock.mock.calls[0];
    expect(path).toBe("/audit-log/search");
    expect(body.pagination).toEqual({ limit: 25 });
    expect(Date.parse(body.filters.to) - Date.parse(body.filters.from)).toBe(7 * 24 * 60 * 60 * 1000);
  });

  it("connects the selected tab to its panel", async () => {
    mockApi([{ entries: [], nextCursor: "" }]);
    renderPage();
    const tab = await screen.findByRole("tab", { name: "Log" });
    const panel = await screen.findByRole("tabpanel");
    expect(tab).toHaveAttribute("aria-controls", panel.id);
    expect(panel).toHaveAttribute("aria-labelledby", tab.id);
    fireEvent.click(screen.getByRole("tab", { name: "Audit settings" }));
    expect(await screen.findByRole("tabpanel")).toHaveAttribute("aria-labelledby", screen.getByRole("tab", { name: "Audit settings" }).id);
  });

  it("follows a link opened while the page is showing", async () => {
    mockApi([{ entries: [], nextCursor: "" }]);
    function GoToLink(): JSX.Element {
      const navigate = useNavigate();
      return <button onClick={() => navigate("/?table=account&action=DELETE")}>open link</button>;
    }
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <MemoryRouter initialEntries={["/"]}>
        <QueryClientProvider client={queryClient}>
          <GoToLink />
          <CsmAuditLogPage />
        </QueryClientProvider>
      </MemoryRouter>,
    );
    await screen.findByRole("tab", { name: "Log" });
    await waitFor(() => expect(searchCalls()).toHaveLength(1));

    fireEvent.click(screen.getByText("open link"));
    await waitFor(() => expect(searchCalls().length).toBeGreaterThan(1));
    expect(screen.getByLabelText("Table")).toHaveValue("account");
    const body = searchCalls()[searchCalls().length - 1][1] as { filters: { tableName: string; action: string } };
    expect(body.filters.tableName).toBe("account");
    expect(body.filters.action).toBe("DELETE");
  });

  it("shows a delete as one row that opens in full", async () => {
    mockApi([{
      entries: [entry({ fieldName: "__row__", action: "DELETE", oldValue: { id: 42, name: "Acme" }, newValue: null })],
      nextCursor: "",
    }]);
    renderPage();
    fireEvent.click(await screen.findByText("View the deleted row"));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Row deleted: account/)).toBeInTheDocument();
    expect(within(dialog).getByText(/"name": "Acme"/)).toBeInTheDocument();
    expect(within(dialog).queryByText("After")).not.toBeInTheDocument();
  });

  it("applies the filters on Search, not as they are typed", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    await screen.findByText("Acme Ltd");
    expect(searchCalls()).toHaveLength(1);

    fireEvent.change(screen.getByLabelText("Record id"), { target: { value: "42" } });
    expect(searchCalls()).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    await waitFor(() => expect(searchCalls()).toHaveLength(2));
    expect(postMock.mock.calls[1][1].filters.recordId).toBe("42");
  });

  it("searches at once when an action is chosen from the list", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    await screen.findByText("Acme Ltd");

    fireEvent.mouseDown(screen.getByRole("combobox", { name: /action/i }));
    fireEvent.click(await screen.findByRole("option", { name: "Delete" }));
    await waitFor(() => expect(searchCalls()).toHaveLength(2));
    expect(postMock.mock.calls[1][1].filters.action).toBe("DELETE");
  });

  it("copies a link for the filters in the form, searching them first", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    await screen.findByText("Acme Ltd");

    fireEvent.change(screen.getByLabelText("Record id"), { target: { value: "42" } });
    fireEvent.click(screen.getByRole("button", { name: "Copy link" }));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    expect(writeText.mock.calls[0][0]).toContain("record=42");
    await waitFor(() => expect(searchCalls()).toHaveLength(2));
    expect(postMock.mock.calls[1][1].filters.recordId).toBe("42");
  });

  it("pages with the cursor the server gave, and back", async () => {
    mockApi([
      { entries: [entry({})], nextCursor: "cursor-1" },
      { entries: [entry({ id: "0199aaaa-0000-7000-8000-000000000009", newValue: "Second page" })], nextCursor: "" },
    ]);
    renderPage();
    await screen.findByText("Acme Ltd");
    expect(screen.getByRole("button", { name: /previous page/i })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(await screen.findByText("Second page")).toBeInTheDocument();
    expect(postMock.mock.calls[1][1].pagination).toEqual({ limit: 25, cursor: "cursor-1" });
    expect(screen.getByRole("button", { name: /next page/i })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: /previous page/i }));
    expect(await screen.findByText("Acme Ltd")).toBeInTheDocument();
  });

  it("offers the fields of the table that was picked", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    await screen.findByText("Acme Ltd");
    const field = screen.getByLabelText("Field");

    fireEvent.change(screen.getByLabelText("Table"), { target: { value: "account" } });
    await waitFor(() => expect(getMock).toHaveBeenCalledWith("/audit-log/tables/account/columns"));
    fireEvent.keyDown(field, { key: "ArrowDown" });
    expect(await screen.findByRole("option", { name: "secret" })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "__row__" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "blob" })).not.toBeInTheDocument();
  });

  it("picks a highlighted field suggestion on Enter without also searching", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage("/?table=account");
    await screen.findByText("Acme Ltd");
    await waitFor(() => expect(getMock).toHaveBeenCalledWith("/audit-log/tables/account/columns"));
    const field = screen.getByLabelText("Field");
    fireEvent.keyDown(field, { key: "ArrowDown" });
    await screen.findByRole("option", { name: "secret" });
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "Enter" });
    expect(postMock).toHaveBeenCalledTimes(1);
    expect((field as HTMLInputElement).value).not.toBe("");

    // With nothing highlighted, Enter still searches.
    fireEvent.keyDown(screen.getByLabelText("Record id"), { key: "Enter" });
    await waitFor(() => expect(postMock).toHaveBeenCalledTimes(2));
  });

  it("shows the link to copy by hand when the browser refuses", async () => {
    Object.defineProperty(navigator, "clipboard", { value: { writeText: vi.fn().mockRejectedValue(new Error("no")) }, configurable: true });
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    fireEvent.click(await screen.findByRole("button", { name: /View the change to name of account record 42/ }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Copy link" }));
    const box = await screen.findByLabelText("Link to this change");
    const url = new URL((box as HTMLInputElement).value);
    expect(url.searchParams.get("entry")).toBeTruthy();
    expect(url.searchParams.get("table")).toBe("account");
  });

  it("starts from the filters in the link and opens the entry it names", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    const id = (entry({}) as { id: string }).id;
    renderPage(`/?table=account&record=42&field=name&action=UPDATE&from=2026-11-01&to=2026-11-02&entry=${id}`);
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(postMock.mock.calls[0][1].filters).toMatchObject({
      tableName: "account",
      recordId: "42",
      fieldName: "name",
      action: "UPDATE",
      from: "2026-11-01T00:00:00.000Z",
      to: "2026-11-03T00:00:00.000Z",
    });
  });

  it("says so when the entry in the link is not in the results", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage("/?entry=0199ffff-0000-7000-8000-00000000ffff");
    expect(await screen.findByText(/The change in this link is not in these results/)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("copies a link to one entry that finds it by itself", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    fireEvent.click(await screen.findByRole("button", { name: /View the change to name of account record 42/ }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Copy link" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledTimes(1));
    const url = new URL(writeText.mock.calls[0][0] as string);
    expect(url.searchParams.get("table")).toBe("account");
    expect(url.searchParams.get("record")).toBe("42");
    expect(url.searchParams.get("field")).toBe("name");
    expect(url.searchParams.get("from")).toBe(url.searchParams.get("to"));
    expect(url.searchParams.get("entry")).toBeTruthy();
  });

  it("shows a delete written one column at a time like any other row", async () => {
    mockApi([{ entries: [entry({ fieldName: "name", action: "DELETE", oldValue: "Acme", newValue: null })], nextCursor: "" }]);
    renderPage();
    expect(await screen.findByText("Acme")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /View the change to name of account record 42/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Deleted column value: account/)).toBeInTheDocument();
    expect(within(dialog).queryByText("After")).not.toBeInTheDocument();
  });

  it("opens a row from its own View button, without a pointer", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    fireEvent.click(await screen.findByRole("button", { name: /View the change to name of account record 42/ }));
    expect(await screen.findByText("Changed field: account")).toBeInTheDocument();
  });

  it("reads the log again when Search is pressed with nothing changed", async () => {
    mockApi([{ entries: [entry({})], nextCursor: "" }]);
    renderPage();
    await screen.findByText("Acme Ltd");
    expect(searchCalls()).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    await waitFor(() => expect(searchCalls()).toHaveLength(2));
  });

  it("says so when nothing matched", async () => {
    mockApi([{ entries: [], nextCursor: "" }]);
    renderPage();
    expect(await screen.findByText(/Nothing was changed in this period/)).toBeInTheDocument();
  });
});

describe("CsmAuditLogPage: audited tables", () => {
  beforeEach(() => {
    for (const m of [getMock, postMock, putMock, patchMock]) m.mockReset();
    mockApi([{ entries: [], nextCursor: "" }]);
    putMock.mockResolvedValue(undefined);
    patchMock.mockResolvedValue(undefined);
  });

  async function openTables(): Promise<void> {
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: "Audit settings" }));
    await screen.findByText("widget");
  }

  it("lists every table with its state and what is left out or hidden", async () => {
    await openTables();
    expect(screen.getByText(/1 audited, 1 stopped, 1 not audited/)).toBeInTheDocument();
    expect(screen.getByText("Stopped: retired")).toBeInTheDocument();
    expect(screen.getByText("1 left out")).toBeInTheDocument();
    expect(screen.getByText("1 hidden")).toBeInTheDocument();
  });

  const requestCalls = (): unknown[][] => postMock.mock.calls.filter((c) => String(c[0]) === "/audit-log/requests");

  it("asks to turn auditing on for a new table with the columns chosen, and not before", async () => {
    await openTables();
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Request to start" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/cannot be taken back/)).toBeInTheDocument();
    expect(within(dialog).getByText(/until another admin approves|Nothing changes until another admin approves/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Changes made before then are not/)).toBeInTheDocument();
    fireEvent.click(await within(dialog).findByLabelText("Hide the value of secret"));
    fireEvent.click(within(dialog).getByLabelText("Leave out name"));
    // A column is left out or hidden, not both: choosing the other clears it.
    fireEvent.click(within(dialog).getByLabelText("Hide the value of name"));
    expect(within(dialog).getByLabelText("Leave out name")).not.toBeChecked();
    expect(requestCalls()).toHaveLength(0);

    // The key and binary columns cannot be chosen.
    expect(within(dialog).getByLabelText("Leave out id")).toBeDisabled();
    expect(within(dialog).getByLabelText("Hide the value of blob")).toBeDisabled();

    fireEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    await waitFor(() => expect(requestCalls()).toHaveLength(1));
    expect(requestCalls()[0][1]).toEqual({
      tableName: "widget",
      action: "START",
      excludedColumns: [],
      maskedColumns: ["secret", "name"],
    });
    // Nothing was changed directly, and the person is told someone else has to approve.
    expect(putMock).not.toHaveBeenCalled();
    expect(patchMock).not.toHaveBeenCalled();
    expect(await screen.findByText(/Another admin has to approve it before anything changes/)).toBeInTheDocument();
  });

  it("asks for an edit with the table's own keys and without settings for columns it no longer has", async () => {
    await openTables();
    // "account" is registered with excluded and masked columns the table does not have now.
    const row = screen.getByText("account").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: /Request edit/ }));
    const dialog = await screen.findByRole("dialog");
    await within(dialog).findByLabelText("Hide the value of secret");
    fireEvent.click(within(dialog).getByLabelText("Leave out name"));
    fireEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    await waitFor(() => expect(requestCalls()).toHaveLength(1));
    expect(requestCalls()[0][1]).toEqual({
      tableName: "account",
      action: "EDIT",
      keyColumns: ["id"],
      excludedColumns: ["name"],
      maskedColumns: [],
    });
  });

  it("asks to stop auditing only with a reason", async () => {
    await openTables();
    const row = screen.getByText("account").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Request stop" }));

    const dialog = await screen.findByRole("dialog");
    const stop = within(dialog).getByRole("button", { name: "Request to stop" });
    expect(stop).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText(/Reason/), { target: { value: "  moved to another table " } });
    fireEvent.click(stop);

    await waitFor(() => expect(requestCalls()).toHaveLength(1));
    expect(requestCalls()[0][1]).toEqual({ tableName: "account", action: "STOP", reason: "moved to another table" });
  });

  it("asks to turn a stopped table back on", async () => {
    await openTables();
    const row = screen.getByText("gadget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Request to turn on" }));
    await waitFor(() => expect(requestCalls()).toHaveLength(1));
    expect(requestCalls()[0][1]).toEqual({ tableName: "gadget", action: "RESUME" });
  });

  it("does not let the choices change while the request is being sent", async () => {
    await openTables();
    let finish: () => void = () => undefined;
    requestAnswer = () => new Promise((resolve) => { finish = () => resolve(changeRequest({})); });
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Request to start" }));
    const dialog = await screen.findByRole("dialog");
    await within(dialog).findByLabelText("Hide the value of secret");
    fireEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    await waitFor(() => expect(within(dialog).getByLabelText("Hide the value of secret")).toBeDisabled());
    expect(within(dialog).getByLabelText("Leave out name")).toBeDisabled();
    finish();
  });

  it("marks a table whose request is waiting and does not offer another", async () => {
    await openTables();
    requestRows = [changeRequest({ tableName: "widget" })];
    // The page reads the waiting requests once; load it again with one waiting.
    cleanup();
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: /Audit settings/ }));
    await screen.findByText("widget");
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    expect(await within(row).findByText("Waiting for approval")).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Request to start" })).toBeDisabled();
  });

  it("treats a tables answer with no body as a failure, not an empty schema", async () => {
    getMock.mockImplementation(async (path: string) => (path === "/audit-log/tables" ? null : { columns }));
    renderPage();
    expect(await screen.findByText(/audit log is not available/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Audit settings" }));
    expect(await screen.findByText("Could not load the tables.")).toBeInTheDocument();
  });

  it("lists the most recently set up tables first, and the other way round on request", async () => {
    await openTables();
    const order = (): string[] =>
      screen.getAllByRole("row").slice(1).map((row) => within(row).getAllByRole("cell")[0].textContent ?? "");
    // account (Nov 2026) is newer than gadget (Oct 2026); widget was never set up and comes last.
    expect(order()).toEqual(["account", "gadget", "widget"]);

    fireEvent.mouseDown(screen.getByLabelText("Sort by"));
    fireEvent.click(await screen.findByRole("option", { name: "Oldest first" }));
    expect(order()).toEqual(["gadget", "account", "widget"]);
  });

  it("flags an audited table whose trigger is missing", async () => {
    getMock.mockImplementation(async (path: string) =>
      path === "/audit-log/tables" ? { tables: [{ ...tables[0], triggerPresent: false }] } : { columns },
    );
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: "Audit settings" }));
    expect(await screen.findByText("Trigger missing")).toBeInTheDocument();
  });

  it("pages the tables 25 at a time and starts over when the search changes", async () => {
    const many = Array.from({ length: 60 }, (_, n) => ({
      ...tables[2],
      tableName: `t_${String(n).padStart(2, "0")}`,
    }));
    getMock.mockImplementation(async (path: string) => (path === "/audit-log/tables" ? { tables: many } : { columns }));
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: "Audit settings" }));
    expect(await screen.findByText("t_00")).toBeInTheDocument();
    expect(screen.getByText("t_24")).toBeInTheDocument();
    expect(screen.queryByText("t_25")).not.toBeInTheDocument();
    expect(screen.getByText("1\u201325 of 60")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(await screen.findByText("t_25")).toBeInTheDocument();
    expect(screen.queryByText("t_00")).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Search tables"), { target: { value: "t_5" } });
    expect(await screen.findByText("t_50")).toBeInTheDocument();
    expect(screen.getByText("1\u201310 of 10")).toBeInTheDocument();
  });
});

describe("CsmAuditLogPage: requests", () => {
  beforeEach(() => {
    for (const m of [getMock, postMock, putMock, patchMock]) m.mockReset();
    mockApi([{ entries: [], nextCursor: "" }]);
    requestRows = [
      changeRequest({ id: "0199bbbb-0000-7000-8000-000000000001", tableName: "widget", requestedBy: "other@example.com" }),
      changeRequest({ id: "0199bbbb-0000-7000-8000-000000000002", tableName: "account", action: "STOP", reason: "retired", requestedBy: "admin@example.com" }),
    ];
  });

  async function openRequests(): Promise<void> {
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: /Requests/ }));
    await screen.findByText("widget");
  }

  const decisionCalls = (): unknown[][] => postMock.mock.calls.filter((c) => /\/audit-log\/requests\/.+\/(approve|reject|cancel)$/.test(String(c[0])));

  it("counts the waiting requests on the tab", async () => {
    renderPage();
    expect(await screen.findByRole("tab", { name: "Requests (2)" })).toBeInTheDocument();
  });

  it("offers Approve and Reject on somebody else's request and only Cancel on your own", async () => {
    await openRequests();
    const others = screen.getByText("widget").closest("tr") as HTMLElement;
    expect(within(others).getByRole("button", { name: "Approve" })).toBeInTheDocument();
    expect(within(others).getByRole("button", { name: "Reject" })).toBeInTheDocument();
    expect(within(others).queryByRole("button", { name: "Cancel request" })).not.toBeInTheDocument();

    const own = screen.getByText("account").closest("tr") as HTMLElement;
    expect(within(own).getByText(/\(you\)/)).toBeInTheDocument();
    expect(within(own).getByRole("button", { name: "Cancel request" })).toBeInTheDocument();
    expect(within(own).queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  it("says what an approval will do before it makes the change", async () => {
    await openRequests();
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Approve" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/will start being audited from now on/)).toBeInTheDocument();
    expect(decisionCalls()).toHaveLength(0);

    fireEvent.click(within(dialog).getByRole("button", { name: "Approve" }));
    await waitFor(() => expect(decisionCalls()).toHaveLength(1));
    expect(decisionCalls()[0][0]).toBe("/audit-log/requests/0199bbbb-0000-7000-8000-000000000001/approve");
    expect(await screen.findByText(/widget: Approved: the change was made/)).toBeInTheDocument();
  });

  it("rejects only with a note", async () => {
    await openRequests();
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Reject" }));
    const dialog = await screen.findByRole("dialog");
    const reject = within(dialog).getByRole("button", { name: "Reject" });
    expect(reject).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText(/Why/), { target: { value: " not now " } });
    fireEvent.click(reject);
    await waitFor(() => expect(decisionCalls()).toHaveLength(1));
    expect(decisionCalls()[0]).toEqual(["/audit-log/requests/0199bbbb-0000-7000-8000-000000000001/reject", { note: "not now" }]);
  });

  it("cancels your own request", async () => {
    await openRequests();
    const row = screen.getByText("account").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Cancel request" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel the request" }));
    await waitFor(() => expect(decisionCalls()).toHaveLength(1));
    expect(decisionCalls()[0][0]).toBe("/audit-log/requests/0199bbbb-0000-7000-8000-000000000002/cancel");
  });

  it("shows the server's reason when a decision is refused", async () => {
    await openRequests();
    requestAnswer = async () => {
      throw new Error("another admin has to approve your request");
    };
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Approve" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Approve" }));
    expect(await within(dialog).findByText("another admin has to approve your request")).toBeInTheDocument();
  });

  it("says older requests were left out", async () => {
    getMock.mockImplementation(async (path: string) => {
      if (path === "/audit-log/tables") return { tables };
      if (path.startsWith("/audit-log/requests")) return { requests: requestRows, truncated: true };
      return { columns };
    });
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: /Requests/ }));
    expect(await screen.findByText(/Showing the newest 200 requests/)).toBeInTheDocument();
  });

  it("does not present a failed check of the waiting requests as none waiting", async () => {
    getMock.mockImplementation(async (path: string) => {
      if (path === "/audit-log/tables") return { tables };
      if (path.startsWith("/audit-log/requests")) throw new Error("down");
      return { columns };
    });
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: "Audit settings" }));
    expect(await screen.findByText(/Could not check which requests are waiting/)).toBeInTheDocument();
  });

  it("says so when nothing is waiting", async () => {
    requestRows = [];
    renderPage();
    fireEvent.click(await screen.findByRole("tab", { name: "Requests" }));
    expect(await screen.findByText("Nothing is waiting for approval.")).toBeInTheDocument();
  });

  it("copies a link to one request for another admin", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    await openRequests();
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Copy link" }));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    const url = new URL(writeText.mock.calls[0][0]);
    expect(url.searchParams.get("view")).toBe("requests");
    expect(url.searchParams.get("request")).toBe("0199bbbb-0000-7000-8000-000000000001");
    expect([...url.searchParams.keys()].sort()).toEqual(["request", "view"]);
    expect(await within(row).findByRole("button", { name: "Link copied" })).toBeInTheDocument();
  });

  it("says so on the row when the browser refuses to copy", async () => {
    Object.defineProperty(navigator, "clipboard", { value: { writeText: vi.fn().mockRejectedValue(new Error("no")) }, configurable: true });
    await openRequests();
    const row = screen.getByText("widget").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Copy link" }));
    expect(await within(row).findByText(/could not be copied/)).toBeInTheDocument();
    const box = within(row).getByLabelText("Link to this request") as HTMLInputElement;
    expect(new URL(box.value).searchParams.get("request")).toBe("0199bbbb-0000-7000-8000-000000000001");
  });

  it("opens a shared link on the Requests tab with that request marked, even if it is decided", async () => {
    const all = [
      changeRequest({ id: "0199bbbb-0000-7000-8000-000000000001", tableName: "widget" }),
      changeRequest({ id: "0199bbbb-0000-7000-8000-000000000003", tableName: "gadget", status: "APPROVED", decidedBy: "other@example.com", decidedOn: "2026-12-04T08:00:00Z" }),
    ];
    // Like the server: a PENDING query leaves out the approved one.
    getMock.mockImplementation(async (path: string) => {
      if (path === "/audit-log/tables") return { tables };
      if (path.startsWith("/audit-log/requests")) {
        return { requests: path.includes("status=PENDING") ? all.filter((r) => r.status === "PENDING") : all };
      }
      return { columns };
    });
    renderPage("/?view=requests&request=0199bbbb-0000-7000-8000-000000000003");
    const row = (await screen.findByText("gadget")).closest("tr") as HTMLElement;
    expect(row).toHaveAttribute("aria-current", "true");
    expect(screen.getByText("widget").closest("tr")).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("tab", { name: /Requests/ })).toHaveAttribute("aria-selected", "true");
    const listCalls = getMock.mock.calls.map((c) => String(c[0])).filter((p) => p.startsWith("/audit-log/requests"));
    expect(listCalls.some((p) => p.includes("status=ALL") || !p.includes("status="))).toBe(true);
  });

  it("goes back to the log when the address loses its view", async () => {
    function Go(): JSX.Element {
      const navigate = useNavigate();
      return <button onClick={() => navigate("/")}>clear link</button>;
    }
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <MemoryRouter initialEntries={["/?view=requests"]}>
        <QueryClientProvider client={queryClient}>
          <Go />
          <CsmAuditLogPage />
        </QueryClientProvider>
      </MemoryRouter>,
    );
    expect(await screen.findByRole("tab", { name: /Requests/ })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByText("clear link"));
    expect(screen.getByRole("tab", { name: "Log" })).toHaveAttribute("aria-selected", "true");
  });

  it("says so when the request in a shared link is not there", async () => {
    renderPage("/?view=requests&request=0199bbbb-0000-7000-8000-0000000000ff");
    expect(await screen.findByText(/The request in this link was not found/)).toBeInTheDocument();
  });

  it("does not mention a link when none was opened", async () => {
    await openRequests();
    expect(screen.queryByText(/The request in this link was not found/)).not.toBeInTheDocument();
  });
});

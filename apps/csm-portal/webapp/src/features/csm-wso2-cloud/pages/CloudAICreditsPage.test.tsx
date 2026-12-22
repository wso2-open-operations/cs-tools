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
// under the License.
import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fakeCloudBackend } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import CloudAICreditsPage from "./CloudAICreditsPage";

vi.mock("@api/backend/client", async () => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { useBackendApi: () => fakeCloudBackend.api };
});

function LocationProbe(): JSX.Element {
  const location = useLocation();
  return <p>at {location.pathname}</p>;
}

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/wso2-cloud/ai-credits"]}>
        <Routes>
          <Route path="/wso2-cloud/ai-credits" element={<CloudAICreditsPage />} />
          <Route path="/wso2-cloud/requests/:requestId" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const rowFor = (text: string) => screen.getByText(text).closest("tr") as HTMLElement;
const findRowFor = async (text: string) => (await screen.findByText(text)).closest("tr") as HTMLElement;

describe("CloudAICreditsPage", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  it("shows the month's totals and each organisation's usage against its allowance", async () => {
    renderPage();
    expect(await screen.findByText("org-northwind")).toBeInTheDocument();
    // 20,000 + 96,400 + 17,850 + 12,600 credits.
    expect(screen.getByText("146,850")).toBeInTheDocument();
    expect(screen.getByText("Credits this month ($146.85)")).toBeInTheDocument();
    expect(within(screen.getByText("At 80 % or more").parentElement as HTMLElement).getByText("3")).toBeInTheDocument();
    expect(within(screen.getByText("Allowance used up").parentElement as HTMLElement).getByText("1")).toBeInTheDocument();

    const northwind = rowFor("org-northwind");
    expect(within(northwind).getByText("Used up")).toBeInTheDocument();
    expect(within(northwind).getByText("$20.00")).toBeInTheDocument();
    // A name, when billing gives one, with the id under it.
    expect(within(rowFor("Blue Harbor")).getByText("96 %")).toBeInTheDocument();
    expect(within(rowFor("org-cedar")).getByText("25 %")).toBeInTheDocument();
    // No override column unless billing returns overrides with the list.
    expect(screen.queryByRole("columnheader", { name: "Override" })).not.toBeInTheDocument();
    // One read each for the list and the totals; overrides are read only for a raise.
    expect(fakeCloudBackend.aiCreditReads).toHaveLength(2);
  });

  it("shows last month without the Raise action", async () => {
    renderPage();
    await screen.findByText("org-quanta");
    fireEvent.click(screen.getByRole("button", { name: "Last month" }));
    expect(await screen.findByText("Credits last month ($15.00)")).toBeInTheDocument();
    expect(screen.queryByText("org-quanta")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Raise" })).not.toBeInTheDocument();
  });

  it("asks for the region when there is more than one, and says when it has no AI credits yet", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    fakeCloudBackend.aiCreditsMissingIn = ["eu"];
    renderPage();
    expect(await screen.findByText(/Choose a WSO2 Cloud region/)).toBeInTheDocument();
    expect(fakeCloudBackend.aiCreditReads).toHaveLength(0);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Region" }));
    fireEvent.click(await within(await screen.findByRole("listbox")).findByRole("option", { name: "Europe (eu)" }));
    expect(await screen.findByText("AI credit usage is not available in the EU region yet.")).toBeInTheDocument();
  });

  it("goes to the last page there is when a refresh returns fewer organizations", async () => {
    const orgs = (n: number) =>
      Array.from({ length: n }, (_, i) => ({ organizationId: `org-${i}`, used: 1, limit: 100, exceeded: false, planCode: "free" }));
    fakeCloudBackend.aiCredits = orgs(30);
    renderPage();
    await screen.findByText("org-0");
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(await screen.findByText("org-29")).toBeInTheDocument();

    fakeCloudBackend.aiCredits = orgs(3);
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText("org-2")).toBeInTheDocument();
    expect(screen.queryByText("org-29")).not.toBeInTheDocument();
  });

  it("says when WSO2 Cloud is not connected", async () => {
    fakeCloudBackend.aiCredits = null;
    renderPage();
    expect(await screen.findByText(/WSO2 Cloud is not connected yet/)).toBeInTheDocument();
  });

  it("shows an active override when the list carries one", async () => {
    fakeCloudBackend.aiCredits = [
      {
        organizationId: "org-orbit", used: 38200, limit: 40000, exceeded: false, planCode: "free",
        override: { limit: 40000, expiresAt: "2026-12-31T23:59:59Z", active: true },
      },
    ];
    renderPage();
    expect(await screen.findByRole("columnheader", { name: "Override" })).toBeInTheDocument();
    expect(within(rowFor("org-orbit")).getByText("40,000 until Dec 31, 2026")).toBeInTheDocument();
  });
});

describe("CloudAICreditsPage: raising an allowance", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  async function openRaise(org: string) {
    renderPage();
    fireEvent.click(within(await screen.findByText(org).then((el) => el.closest("tr") as HTMLElement)).getByRole("button", { name: "Raise" }));
    return screen.findByRole("dialog");
  }

  it("raises a request with the new allowance, its end, the ticket and the reason, then opens it", async () => {
    fakeCloudBackend.aiCreditOverrides["org-northwind"] = [
      { limit: 30000, expiresAt: "2026-10-31T23:59:59Z", active: false },
    ];
    const dialog = await openRaise("org-northwind");
    expect(await within(dialog).findByText("No active override: the plan's allowance applies.")).toBeInTheDocument();
    expect(within(dialog).getByText(/Earlier overrides: 30,000 until Oct 31, 2026/)).toBeInTheDocument();
    // The dialog read this org's overrides, and only this org's.
    expect(fakeCloudBackend.aiCreditReads.filter((p) => p.includes("ai-credit-overrides"))).toEqual([
      "/wso2-cloud/organizations/org-northwind/ai-credit-overrides?region=us",
    ]);
    // Starts at twice the current allowance.
    expect(within(dialog).getByRole("textbox", { name: /New allowance/ })).toHaveValue("40000");

    fireEvent.change(within(dialog).getByRole("textbox", { name: /New allowance/ }), { target: { value: "60000" } });
    fireEvent.change(within(dialog).getByLabelText(/^Until/), { target: { value: "2099-01-01" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Request raise" }));
    expect(await within(dialog).findByText("The new allowance can last at most a year.")).toBeInTheDocument();

    const inAMonth = new Date();
    inAMonth.setDate(inAMonth.getDate() + 20);
    const until = `${inAMonth.getFullYear()}-${String(inAMonth.getMonth() + 1).padStart(2, "0")}-${String(inAMonth.getDate()).padStart(2, "0")}`;
    fireEvent.change(within(dialog).getByLabelText(/^Until/), { target: { value: until } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Ticket link/ }), { target: { value: "https://support.example.com/T-42" } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Reason/ }), { target: { value: "PoC this month" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Request raise" }));

    const raised = await waitFor(() => {
      const r = fakeCloudBackend.requests.find((x) => x.type === "raise_ai_credit_limit");
      if (!r) throw new Error("not raised yet");
      return r;
    });
    expect(await screen.findByText(`at /wso2-cloud/requests/${raised.id}`)).toBeInTheDocument();
    expect(raised).toMatchObject({
      targetId: "org-northwind",
      status: "pending",
      region: "us",
      creditLimit: 60000,
      creditLimitExpiresOn: until,
      previousCreditLimit: 20000,
      creditPlanCode: "free",
      reason: "https://support.example.com/T-42\nPoC this month",
    });
  });

  it("caps the raise at ten times the plan's allowance", async () => {
    const dialog = await openRaise("org-quanta");
    fireEvent.change(within(dialog).getByRole("textbox", { name: /New allowance/ }), { target: { value: "200001" } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Ticket link/ }), { target: { value: "https://support.example.com/T-1" } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Reason/ }), { target: { value: "More" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Request raise" }));
    expect(await within(dialog).findByText(/at most 200,000 credits/)).toBeInTheDocument();
    expect(fakeCloudBackend.requests.some((r) => r.type === "raise_ai_credit_limit")).toBe(false);
  });

  it("shows the backend's refusal, such as a raise already waiting", async () => {
    fakeCloudBackend.raise(
      {
        type: "raise_ai_credit_limit", targetId: "org-cedar", region: "us",
        creditLimit: 60000, creditLimitExpiresOn: "2026-12-31", reason: "https://x.example/T-1\nfirst",
      },
      "someone@example.com",
    );
    const dialog = await openRaise("org-cedar");
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Ticket link/ }), { target: { value: "https://support.example.com/T-2" } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Reason/ }), { target: { value: "Again" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Request raise" }));
    expect(await within(dialog).findByText(/already pending/)).toBeInTheDocument();
  });

  describe("the handle column", () => {
    const orgReads = (spy: { mock: { calls: unknown[][] } }) =>
      spy.mock.calls.map((c) => String(c[0])).filter((p) => p.startsWith("/wso2-cloud/organizations/"));

    it("reads no handle until one is asked for, then reads only that one, in the page's region", async () => {
      fakeCloudBackend.directory["org-northwind"] = "northwind";
      const get = vi.spyOn(fakeCloudBackend.api, "get");
      renderPage();
      await screen.findByText("org-northwind");
      expect(screen.getByRole("columnheader", { name: "Handle" })).toBeInTheDocument();
      expect(orgReads(get)).toEqual([]);

      fireEvent.click(within(rowFor("org-northwind")).getByRole("button", { name: "Show the handle of org-northwind" }));
      expect(await within(rowFor("org-northwind")).findByText("northwind")).toBeInTheDocument();
      expect(orgReads(get)).toEqual(["/wso2-cloud/organizations/org-northwind?region=us"]);
      // The other rows still only offer the button.
      expect(within(rowFor("org-cedar")).getByRole("button", { name: "Show the handle of org-cedar" })).toBeInTheDocument();
      get.mockRestore();
    });

    it("never asks the newly chosen region about a row listed for the old one", async () => {
      fakeCloudBackend.regions = ["us", "eu"];
      fakeCloudBackend.directory["org-northwind"] = "northwind";
      const get = vi.spyOn(fakeCloudBackend.api, "get");
      renderPage();
      const pick = async (name: RegExp) => {
        fireEvent.mouseDown(await screen.findByRole("combobox", { name: "Region" }));
        fireEvent.click(await within(await screen.findByRole("listbox")).findByRole("option", { name }));
      };
      await pick(/\(us\)/);
      fireEvent.click(await within(await findRowFor("org-northwind")).findByRole("button", { name: "Show the handle of org-northwind" }));
      expect(await within(rowFor("org-northwind")).findByText("northwind")).toBeInTheDocument();

      await pick(/\(eu\)/);
      // The EU list loads; its row starts with Show again, and nothing asked EU about the US row.
      expect(await within(await findRowFor("org-northwind")).findByRole("button", { name: "Show the handle of org-northwind" })).toBeInTheDocument();
      expect(orgReads(get)).toEqual(["/wso2-cloud/organizations/org-northwind?region=us"]);
      get.mockRestore();
    });

    it("says so when WSO2 Cloud does not know the org", async () => {
      renderPage();
      await screen.findByText("org-cedar");
      fireEvent.click(within(rowFor("org-cedar")).getByRole("button", { name: "Show the handle of org-cedar" }));
      expect(await within(rowFor("org-cedar")).findByText("Not found")).toBeInTheDocument();
    });

    it("shows the lookup limit plainly, with the backend's words on hover, and can try again", async () => {
      fakeCloudBackend.directory["org-northwind"] = "northwind";
      const limited = Object.assign(
        new Error("You've looked up a lot of WSO2 Cloud organizations and users in a short time. Try again in 12 seconds."),
        { status: 429 },
      );
      renderPage();
      await screen.findByText("org-northwind");
      // The list is loaded; from here every read is refused with the backend's per-user limit.
      const get = vi.spyOn(fakeCloudBackend.api, "get").mockImplementation(async () => {
        throw limited;
      });
      fireEvent.click(within(rowFor("org-northwind")).getByRole("button", { name: "Show the handle of org-northwind" }));
      const note = await within(rowFor("org-northwind")).findByText("Too many lookups");
      expect(note).toHaveAttribute("title", limited.message);

      get.mockRestore();
      fireEvent.click(within(rowFor("org-northwind")).getByRole("button", { name: "Try the handle of org-northwind again" }));
      expect(await within(rowFor("org-northwind")).findByText("northwind")).toBeInTheDocument();
    });
  });
});

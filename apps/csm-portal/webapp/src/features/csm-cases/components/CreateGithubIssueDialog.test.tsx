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

import type React from "react";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { CreateGithubIssueDialog } from "@features/csm-cases/components/CreateGithubIssueDialog";
import { useGetProductRepoMapping } from "@features/csm-cases/api/useGetProductRepoMapping";
import { useSearchProductDiscussionsForLink } from "@features/csm-cases/api/useProductDiscussionLinks";

// Git internals is on for these tests unless a test turns it off.
const gitInternalsEnabledMock = vi.fn(() => true);
vi.mock("@config/gitInternalsConfig", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@config/gitInternalsConfig")>()),
  isGitInternalsEnabled: () => gitInternalsEnabledMock(),
}));

// CreateGithubIssueDialog consumes this hook directly; mock the hook module
// itself (per this app's testing convention — mock the hook when testing a
// component that just consumes an already-built hook) rather than the
// backend client it wraps. Product-name matching lives in the entity service.
vi.mock("@features/csm-cases/api/useGetProductRepoMapping", () => ({
  useGetProductRepoMapping: vi.fn(),
}));

vi.mock("@features/csm-cases/api/useProductDiscussionLinks", () => ({
  useSearchProductDiscussionsForLink: vi.fn(),
}));

const mockUseGetProductRepoMapping = vi.mocked(useGetProductRepoMapping);
const mockSearch = vi.mocked(useSearchProductDiscussionsForLink);

function discussion(over: { owner?: string; repository?: string; issueNumber: number; title: string; htmlUrl?: string; state?: "OPEN" | "CLOSED" }) {
  return {
    id: `wi-${over.issueNumber}`,
    number: `PD${over.issueNumber}`,
    title: over.title,
    github: {
      owner: over.owner ?? "wso2",
      repository: over.repository ?? "product-is",
      issueNumber: over.issueNumber,
      htmlUrl: over.htmlUrl,
      state: over.state ?? "OPEN",
    },
    linkState: "ACTIVE",
  };
}

const MAPPING_FIXTURE = {
  productName: "Alpha",
  owner: "example-org",
  repository: "example-repo",
  githubLabel: "Alpha",
};

beforeEach(() => {
  mockSearch.mockReturnValue({
    data: [],
    isFetching: false,
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
  } as any);
  mockUseGetProductRepoMapping.mockReturnValue({
    data: MAPPING_FIXTURE,
    isLoading: false,
    isError: false,
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
  } as any);
});

/** Opens the dropdown named `comboboxName` and chooses `option`. */
function pick(comboboxName: RegExp, option: RegExp | string): void {
  fireEvent.mouseDown(screen.getByRole("combobox", { name: comboboxName }));
  fireEvent.click(screen.getByRole("option", { name: option }));
}

type IssueTypeName = "Patch" | "Discussion" | "Feature Request";

/** Chooses the issue Type ("Patch", "Discussion" or "Feature Request"). */
function chooseType(option: IssueTypeName): void {
  pick(/^type$/i, option);
}

/** Fills the two required text fields. */
function fillSubjectAndDescription(): void {
  fireEvent.change(screen.getByLabelText(/subject/i), {
    target: { value: "Token issuance is slow" },
  });
  fireEvent.change(screen.getByLabelText(/^description/i), {
    target: { value: "Latency spiked after the last deploy." },
  });
}

const JUSTIFICATION = "Customer go-live is blocked on Friday";

/** Types the P0/P1 justification and ticks Reviewed by CS Leadership. */
function justifyAndApprove(): void {
  fireEvent.change(screen.getByRole("textbox", { name: /priority justification/i }), {
    target: { value: JUSTIFICATION },
  });
  fireEvent.click(approvalBox());
}

/** Types the justification only (P2 has no review tick). */
function justify(): void {
  fireEvent.change(screen.getByRole("textbox", { name: /priority justification/i }), {
    target: { value: JUSTIFICATION },
  });
}

/** The Reviewed by CS Leadership tick box. */
function approvalBox(): HTMLElement {
  return screen.getByRole("checkbox", { name: /reviewed by cs leadership/i });
}

/** Fills Subject, Description, Priority P1, its justification and the leadership approval. */
function fillRequiredFields(): void {
  chooseType("Discussion");
  fillSubjectAndDescription();
  pick(/^priority$/i, /P1 – High Priority/);
  justifyAndApprove();
}

/**
 * Renders the dialog open with a resolved repository mapping; `props` override
 * the defaults. The Type is chosen as `type` ("Discussion" unless told
 * otherwise; null leaves it unset).
 */
function renderDialog(
  props: Partial<React.ComponentProps<typeof CreateGithubIssueDialog>> = {},
  type: IssueTypeName | null = "Discussion",
) {
  const result = render(
    <CreateGithubIssueDialog
      open
      productName="Alpha"
      submitting={false}
      error={null}
      onClose={() => {}}
      onSubmit={() => {}}
      {...props}
    />,
  );
  if (type) chooseType(type);
  return result;
}

/** The Related Internal Issue(s) input. */
function relatedInput(): HTMLElement {
  return screen.getByRole("combobox", { name: /related internal issue/i });
}

/** Types `text` into Related Internal Issue(s) and presses Enter to commit it as a free entry. */
function addFreeEntry(text: string): void {
  fireEvent.change(relatedInput(), { target: { value: text } });
  fireEvent.keyDown(relatedInput(), { key: "Enter" });
}

/** Types into Related Internal Issue(s) and chooses the search result matching `option`. */
function pickDiscussion(option: RegExp): void {
  fireEvent.change(relatedInput(), { target: { value: "login" } });
  fireEvent.click(screen.getByRole("option", { name: option }));
}

/** The form's "Open discussion…" button. */
function createButton(): HTMLElement {
  return screen.getByRole("button", { name: /^open discussion…$/i });
}

/** Clicks "Open discussion…", then "Open discussion" on the confirm step. */
function submit(): void {
  fireEvent.click(createButton());
  fireEvent.click(screen.getByRole("button", { name: /^open discussion$/i }));
}

describe("CreateGithubIssueDialog — fields", () => {
  it("starts with Type unset and an empty Subject and Description", () => {
    renderDialog({}, null);
    expect(screen.getByRole("combobox", { name: /^type/i })).toHaveTextContent("-- Select --");
    expect(screen.getByLabelText(/subject/i)).toHaveValue("");
    expect(screen.getByLabelText(/^description/i)).toHaveValue("");
  });

  it("tells the user the case details and their email are added to the issue body", () => {
    renderDialog();
    expect(screen.getByLabelText(/^description/i)).toHaveAccessibleDescription(
      /your email \(as Opened by\) are added to the issue body/,
    );
  });

  it("shows the fields in the agreed order", () => {
    renderDialog();
    pick(/^priority$/i, /P1 – High Priority/);
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    // Each control by its role and exact name, so two labels that share a
    // word (Priority, Priority Justification) can never stand in for each other.
    const controls: [string, HTMLElement][] = [
      ["Type", screen.getByRole("combobox", { name: /^type/i })],
      ["Subject", screen.getByRole("textbox", { name: /^subject/i })],
      ["Description", screen.getByRole("textbox", { name: /^description/i })],
      ["Reproducing Steps", screen.getByRole("textbox", { name: /^reproducing steps/i })],
      ["Priority", screen.getByRole("combobox", { name: /^priority$/i })],
      ["Priority Justification", screen.getByRole("textbox", { name: /^priority justification/i })],
      ["Reviewed by CS Leadership", screen.getByRole("checkbox", { name: /^reviewed by cs leadership/i })],
      ["Update Level", screen.getByRole("textbox", { name: /^update level/i })],
      [
        "Public Git Issue",
        screen.getByRole("textbox", { name: /^public git issue or security internal jira/i }),
      ],
      ["Related Internal Issue(s)", screen.getByRole("combobox", { name: /^related internal issue\(s\)/i })],
      ["Hotfix Required", screen.getByRole("switch", { name: /^hotfix required/i })],
      ["Hotfix Reason", screen.getByRole("combobox", { name: /^hotfix reason/i })],
      ["Regression", screen.getByRole("switch", { name: /^regression/i })],
      ["Migration", screen.getByRole("switch", { name: /^migration/i })],
    ];
    controls.slice(1).forEach(([name, control], i) => {
      const [previousName, previous] = controls[i];
      expect(
        previous.compareDocumentPosition(control) & Node.DOCUMENT_POSITION_FOLLOWING,
        `${name} comes after ${previousName}`,
      ).toBeTruthy();
    });
  });

  it("leaves Reproducing Steps, Update Level and Related Internal Issue(s) optional", () => {
    renderDialog();
    expect(screen.getByLabelText(/reproducing steps/i)).not.toBeRequired();
    expect(screen.getByLabelText(/update level/i)).not.toBeRequired();
    expect(screen.getByLabelText(/public git issue/i)).not.toBeRequired();
    expect(screen.getByLabelText(/related internal issue/i)).not.toBeRequired();
  });
});

describe("CreateGithubIssueDialog — required fields gate submission", () => {
  const fillSubject = () =>
    fireEvent.change(screen.getByLabelText(/subject/i), { target: { value: "Token issuance is slow" } });
  const fillDescription = () =>
    fireEvent.change(screen.getByLabelText(/^description/i), {
      target: { value: "Latency spiked after the last deploy." },
    });
  const pickP3 = () => pick(/^priority$/i, /P3 – Low Priority/);

  it.each([
    // Priority is not on the form until a type is chosen.
    ["Type", [fillSubject, fillDescription], null],
    ["Subject", [fillDescription, pickP3], "Discussion"],
    ["Description", [fillSubject, pickP3], "Discussion"],
    ["Priority", [fillSubject, fillDescription], "Discussion"],
  ] as const)("disables Open discussion while only %s is empty", (_, fills, type) => {
    renderDialog({}, type);
    fills.forEach((fill) => fill());
    expect(createButton()).toBeDisabled();
  });

  it("enables Open discussion once Type, Subject, Description and Priority are filled", () => {
    renderDialog({}, null);
    expect(createButton()).toBeDisabled();
    chooseType("Discussion");
    expect(createButton()).toBeDisabled();
    fillSubject();
    fillDescription();
    pickP3();
    expect(createButton()).toBeEnabled();
  });
});

describe("CreateGithubIssueDialog — priorities (Internal Issue Handling Policy)", () => {
  it("offers P0 to P3 in order", () => {
    renderDialog();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: /^priority$/i }));
    const names = screen.getAllByRole("option").map((o) => o.textContent);
    expect(names).toEqual([
      "-- Select --",
      "P0 – Immediate Attention",
      "P1 – High Priority",
      "P2 – Medium Priority",
      "P3 – Low Priority",
    ]);
  });

  it("shows no SLA text under the field", () => {
    renderDialog();
    for (const option of [/P0 – Immediate Attention/, /P1 – High Priority/, /P2 – Medium Priority/, /P3 – Low Priority/]) {
      pick(/^priority$/i, option);
      expect(screen.queryByText(/SLA:/)).not.toBeInTheDocument();
    }
  });

  it("files each priority with the policy's GitHub label", () => {
    for (const [option, label] of [
      [/P0 – Immediate Attention/, "Priority/Immediate(P0)"],
      [/P1 – High Priority/, "Priority/High(P1)"],
      [/P2 – Medium Priority/, "Priority/Medium(P2)"],
      [/P3 – Low Priority/, "Priority/Low(P3)"],
    ] as const) {
      const onSubmit = vi.fn();
      const { unmount } = renderDialog({ onSubmit });
      fillSubjectAndDescription();
      pick(/^priority$/i, option);
      if (label.endsWith("(P0)") || label.endsWith("(P1)")) justifyAndApprove();
      if (label.endsWith("(P2)")) justify();
      submit();
      expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ priorityLevel: label }));
      unmount();
    }
  });
});

describe("CreateGithubIssueDialog — priority justification and CS leadership review", () => {
  it("are hidden for P3 and until a priority is chosen", () => {
    renderDialog();
    const absent = () => {
      expect(screen.queryByRole("textbox", { name: /priority justification/i })).not.toBeInTheDocument();
      expect(screen.queryByRole("checkbox", { name: /reviewed by cs leadership/i })).not.toBeInTheDocument();
    };
    absent();
    pick(/^priority$/i, /P3 – Low Priority/);
    absent();
  });

  it("for P2, needs a justification but no review tick", () => {
    renderDialog();
    fillSubjectAndDescription();
    pick(/^priority$/i, /P2 – Medium Priority/);
    const justification = screen.getByRole("textbox", { name: /priority justification/i });
    expect(justification).toBeRequired();
    expect(screen.queryByRole("checkbox", { name: /reviewed by cs leadership/i })).not.toBeInTheDocument();
    expect(createButton()).toBeDisabled();
    fireEvent.change(justification, { target: { value: JUSTIFICATION } });
    expect(createButton()).toBeEnabled();
  });

  it.each([
    [/P0 – Immediate Attention/, "P0"],
    [/P1 – High Priority/, "P1"],
    [/P2 – Medium Priority/, "P2"],
  ])("for %s, the justification asks about that priority only", (option, level) => {
    renderDialog();
    pick(/^priority$/i, option);
    expect(screen.getByRole("textbox", { name: /priority justification/i })).toHaveAttribute(
      "placeholder",
      `Why does this need ${level} attention from the product team?`,
    );
  });

  it.each([[/P0 – Immediate Attention/], [/P1 – High Priority/]])(
    "for %s, need a free-text justification and the approval tick before Create is enabled",
    (option) => {
      renderDialog();
      fillSubjectAndDescription();
      pick(/^priority$/i, option);
      const justification = screen.getByRole("textbox", { name: /priority justification/i });
      expect(justification).toBeRequired();
      expect(approvalBox()).not.toBeChecked();
      expect(createButton()).toBeDisabled();

      fireEvent.change(justification, { target: { value: "   " } });
      fireEvent.click(approvalBox());
      // A blank justification is not one.
      expect(createButton()).toBeDisabled();

      fireEvent.change(justification, { target: { value: JUSTIFICATION } });
      expect(createButton()).toBeEnabled();

      fireEvent.click(approvalBox());
      expect(createButton()).toBeDisabled();
    },
  );

  it("gives the review requirement as the tick box's tooltip and description", async () => {
    renderDialog();
    pick(/^priority$/i, /P0 – Immediate Attention/);
    const hint = "CS leadership review is required before raising a P0 or P1 internal issue.";
    expect(approvalBox()).toHaveAccessibleDescription(hint);
    fireEvent.mouseOver(screen.getByText("Reviewed by CS Leadership"));
    expect(await screen.findByRole("tooltip")).toHaveTextContent(hint);
  });

  it("clears the approval when the priority changes, but keeps the justification text", () => {
    renderDialog();
    fillRequiredFields();
    expect(createButton()).toBeEnabled();
    pick(/^priority$/i, /P0 – Immediate Attention/);
    expect(approvalBox()).not.toBeChecked();
    expect(screen.getByRole("textbox", { name: /priority justification/i })).toHaveValue(JUSTIFICATION);
    expect(createButton()).toBeDisabled();
    fireEvent.click(approvalBox());
    expect(createButton()).toBeEnabled();
  });

  it("does not send the justification or the approval once the priority is P3", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    fillRequiredFields();
    pick(/^priority$/i, /P3 – Low Priority/);
    submit();
    const payload = onSubmit.mock.calls[0][0];
    expect(payload).not.toHaveProperty("priorityJustification");
    expect(Object.keys(payload).some((k) => /approv|leadership/i.test(k))).toBe(false);
  });

  it("sends the trimmed justification, and never the approval tick", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    fillSubjectAndDescription();
    pick(/^priority$/i, /P0 – Immediate Attention/);
    fireEvent.change(screen.getByRole("textbox", { name: /priority justification/i }), {
      target: { value: `  ${JUSTIFICATION}  ` },
    });
    fireEvent.click(approvalBox());
    submit();
    const payload = onSubmit.mock.calls[0][0];
    expect(payload.priorityJustification).toBe(JUSTIFICATION);
    expect(Object.keys(payload).some((k) => /approv|leadership/i.test(k))).toBe(false);
  });
});

describe("CreateGithubIssueDialog — Hotfix Reason", () => {
  it("is shown and required only while Hotfix Required is on", () => {
    renderDialog();
    fillRequiredFields();
    expect(screen.queryByRole("combobox", { name: /hotfix reason/i })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    expect(createButton()).toBeDisabled();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: /hotfix reason/i }));
    for (const o of [
      "Customer-Requested Hotfix",
      "Critical Production Bug / Downtime",
      "Defect Blocking Operations / Development",
      "Unable to Upgrade to Latest U2",
    ]) {
      expect(screen.getByRole("option", { name: o })).toBeInTheDocument();
    }
    fireEvent.click(screen.getByRole("option", { name: "Customer-Requested Hotfix" }));
    expect(createButton()).toBeEnabled();
  });

  it("drops the reason when Hotfix Required is switched off again", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    fillRequiredFields();
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    pick(/hotfix reason/i, "Customer-Requested Hotfix");
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    submit();
    const payload = onSubmit.mock.calls[0][0];
    expect(payload).not.toHaveProperty("hotFixRequired");
    expect(payload).not.toHaveProperty("hotFixReason");
  });
});

describe("CreateGithubIssueDialog — Migration", () => {
  it("is off by default", () => {
    renderDialog();
    expect(screen.getByRole("switch", { name: /migration/i })).not.toBeChecked();
  });

  it("is on by default for a migration engagement and sends reason migration", () => {
    const onSubmit = vi.fn();
    renderDialog({ defaultMigration: true, onSubmit });
    expect(screen.getByRole("switch", { name: /migration/i })).toBeChecked();
    fillRequiredFields();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ reason: "migration" }));
  });
});

describe("CreateGithubIssueDialog — payload", () => {
  it("files a Discussion with every field set", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, onboardingInProgress: true });
    fillRequiredFields();
    fireEvent.change(screen.getByLabelText(/reproducing steps/i), {
      target: { value: "1. Log in\n2. Request a token" },
    });
    fireEvent.change(screen.getByLabelText(/update level/i), { target: { value: "7.1.0.42" } });
    fireEvent.change(screen.getByLabelText(/public git issue/i), {
      target: { value: "https://github.com/example/example/issues/1" },
    });
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    pick(/hotfix reason/i, "Unable to Upgrade to Latest U2");
    fireEvent.click(screen.getByRole("switch", { name: /regression/i }));
    addFreeEntry("example/internal#12");
    submit();
    expect(onSubmit).toHaveBeenCalledWith({
      reason: "default",
      title: "Token issuance is slow",
      description: "Latency spiked after the last deploy.",
      issueTypeLabel: "Type/Discussion",
      priorityLevel: "Priority/High(P1)",
      priorityJustification: JUSTIFICATION,
      reproducingSteps: "1. Log in\n2. Request a token",
      updateLevel: "7.1.0.42",
      publicIssueUrl: "https://github.com/example/example/issues/1",
      onboardingInProgress: true,
      hotFixRequired: true,
      hotFixReason: "Unable to Upgrade to Latest U2",
      regression: true,
      relatedInternalIssues: "example/internal#12",
      repoOverride: { owner: "example-org", repo: "example-repo" },
    });
  });

  it("sends text typed in Related Internal Issue(s) but not committed, once", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    fillRequiredFields();
    addFreeEntry("example/internal#12");
    fireEvent.change(relatedInput(), { target: { value: "  https://github.com/example/internal/issues/9  " } });
    submit();
    expect(onSubmit.mock.calls[0][0].relatedInternalIssues).toBe(
      "example/internal#12\nhttps://github.com/example/internal/issues/9",
    );
  });

  it("does not repeat an uncommitted entry equal to an existing free chip", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    fillRequiredFields();
    addFreeEntry("example/internal#12");
    fireEvent.change(relatedInput(), { target: { value: "example/internal#12" } });
    submit();
    expect(onSubmit.mock.calls[0][0].relatedInternalIssues).toBe("example/internal#12");
  });

  it("omits the optional fields when they are left empty", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    fillSubjectAndDescription();
    pick(/^priority$/i, /P3 – Low Priority/);
    submit();
    expect(onSubmit).toHaveBeenCalledWith({
      reason: "default",
      title: "Token issuance is slow",
      description: "Latency spiked after the last deploy.",
      issueTypeLabel: "Type/Discussion",
      priorityLevel: "Priority/Low(P3)",
      repoOverride: { owner: "example-org", repo: "example-repo" },
    });
  });

  it("hides Update Level and Public Git Issue on a cloud case, but still sends the prefilled update level", () => {
    const onSubmit = vi.fn();
    renderDialog({ showRepoField: true, defaultUpdateLevel: "7.1.0.42", onSubmit });
    expect(screen.queryByLabelText(/update level/i)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/public git issue/i)).not.toBeInTheDocument();
    fillRequiredFields();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ updateLevel: "7.1.0.42" }));
  });
});

describe("CreateGithubIssueDialog — Type", () => {
  it("offers Patch, Discussion and Feature Request, and keeps Open discussion disabled until one is chosen", () => {
    renderDialog({}, null);
    fillSubjectAndDescription();
    expect(createButton()).toBeDisabled();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: /^type$/i }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "-- Select --",
      "Patch",
      "Discussion",
      "Feature Request",
    ]);
    fireEvent.click(screen.getByRole("option", { name: "Discussion" }));
    pick(/^priority$/i, /P3 – Low Priority/);
    expect(createButton()).toBeEnabled();
  });

  it("shows only Type, Subject and Description until a type is chosen", () => {
    renderDialog({}, null);
    expect(screen.getAllByRole("combobox").map((c) => c.getAttribute("aria-labelledby"))).toHaveLength(1);
    expect(screen.getAllByRole("textbox")).toHaveLength(2);
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /urgency|references|flags/i })).not.toBeInTheDocument();
    chooseType("Discussion");
    expect(screen.getByRole("combobox", { name: /^priority/i })).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: /migration/i })).toBeInTheDocument();
  });

  it("does not show the Feature Request fields for a Discussion or an unset Type", () => {
    for (const type of [null, "Discussion"] as const) {
      const { unmount } = renderDialog({}, type);
      expect(screen.queryByRole("textbox", { name: /business use case/i })).not.toBeInTheDocument();
      expect(screen.queryByRole("textbox", { name: /related git issue\(s\)/i })).not.toBeInTheDocument();
      unmount();
    }
  });
});

describe("CreateGithubIssueDialog — Patch", () => {
  const PATCH_PAYLOAD = {
    reason: "default",
    title: "Token issuance is slow",
    description: "Latency spiked after the last deploy.",
    issueTypeLabel: "Type/Patch",
    updateLevel: "7.1.0.42",
    repoOverride: { owner: "example-org", repo: "example-repo" },
  };

  const fillUpdateLevel = () =>
    fireEvent.change(screen.getByLabelText(/update level/i), { target: { value: "7.1.0.42" } });

  it("shows exactly Type, Subject, Description, Reproducing Steps, Update Level, Public Git Issue, Hotfix Required, Regression and Migration, in order", () => {
    renderDialog({}, "Patch");
    const controls: [string, HTMLElement][] = [
      ["Type", screen.getByRole("combobox", { name: /^type/i })],
      ["Subject", screen.getByRole("textbox", { name: /^subject/i })],
      ["Description", screen.getByRole("textbox", { name: /^description/i })],
      ["Reproducing Steps", screen.getByRole("textbox", { name: /^reproducing steps/i })],
      ["Update Level", screen.getByRole("textbox", { name: /^update level/i })],
      [
        "Public Git Issue",
        screen.getByRole("textbox", { name: /^public git issue or security internal$/i }),
      ],
      ["Hotfix Required", screen.getByRole("switch", { name: /^hotfix required/i })],
      ["Regression", screen.getByRole("switch", { name: /^regression/i })],
      ["Migration", screen.getByRole("switch", { name: /^migration/i })],
    ];
    controls.slice(1).forEach(([name, control], i) => {
      const [previousName, previous] = controls[i];
      expect(
        previous.compareDocumentPosition(control) & Node.DOCUMENT_POSITION_FOLLOWING,
        `${name} comes after ${previousName}`,
      ).toBeTruthy();
    });
    expect(screen.getByRole("heading", { name: /version and references/i })).toBeInTheDocument();
    expect(screen.getByLabelText(/reproducing steps/i)).not.toBeRequired();
    expect(screen.getByLabelText(/public git issue/i)).not.toBeRequired();
    expect(screen.queryByRole("combobox", { name: /^priority/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /priority justification/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /related internal issue/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /business use case/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /related git issue/i })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /^subject/i })).toHaveAttribute(
      "placeholder",
      "Short summary of the problem",
    );
    expect(screen.getByRole("textbox", { name: /^description/i })).toHaveAttribute(
      "placeholder",
      "What needs to be fixed?",
    );
  });

  it("requires Update Level on a non-cloud case", () => {
    renderDialog({}, "Patch");
    fillSubjectAndDescription();
    expect(screen.getByLabelText(/update level/i)).toBeRequired();
    expect(createButton()).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/update level/i), { target: { value: "   " } });
    expect(createButton()).toBeDisabled();
    fillUpdateLevel();
    expect(createButton()).toBeEnabled();
  });

  it("does not require Update Level when it is prefilled", () => {
    renderDialog({ defaultUpdateLevel: "7.1.0.42" }, "Patch");
    fillSubjectAndDescription();
    expect(createButton()).toBeEnabled();
  });

  it("hides Update Level, Public Git Issue and their section on a cloud case, and does not require them", () => {
    const onSubmit = vi.fn();
    renderDialog({ showRepoField: true, defaultUpdateLevel: "7.1.0.42", onSubmit }, "Patch");
    expect(screen.queryByLabelText(/update level/i)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/public git issue/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /version and references|references/i })).not.toBeInTheDocument();
    fillSubjectAndDescription();
    expect(createButton()).toBeEnabled();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ updateLevel: "7.1.0.42" }));
    expect(onSubmit.mock.calls[0][0]).not.toHaveProperty("publicIssueUrl");
  });

  it("requires Subject and Description", () => {
    renderDialog({ defaultUpdateLevel: "7.1.0.42" }, "Patch");
    expect(createButton()).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/subject/i), { target: { value: "A patch" } });
    expect(createButton()).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/^description/i), { target: { value: "Fix it" } });
    expect(createButton()).toBeEnabled();
  });

  it("sends exactly the Patch payload with every field set, through the confirm step", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, onboardingInProgress: true }, "Patch");
    fillSubjectAndDescription();
    fireEvent.change(screen.getByLabelText(/reproducing steps/i), {
      target: { value: "  1. Log in\n2. Request a token  " },
    });
    fillUpdateLevel();
    fireEvent.change(screen.getByLabelText(/public git issue/i), {
      target: { value: "https://github.com/example/example/issues/1" },
    });
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    pick(/hotfix reason/i, "Unable to Upgrade to Latest U2");
    fireEvent.click(screen.getByRole("switch", { name: /regression/i }));
    fireEvent.click(createButton());
    expect(onSubmit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion$/i }));
    expect(onSubmit).toHaveBeenCalledWith({
      ...PATCH_PAYLOAD,
      reproducingSteps: "1. Log in\n2. Request a token",
      publicIssueUrl: "https://github.com/example/example/issues/1",
      onboardingInProgress: true,
      hotFixRequired: true,
      hotFixReason: "Unable to Upgrade to Latest U2",
      regression: true,
    });
    const payload = onSubmit.mock.calls[0][0];
    for (const key of ["priorityLevel", "priorityJustification", "relatedInternalIssues"]) {
      expect(payload).not.toHaveProperty(key);
    }
  });

  it("omits the optional fields when they are left empty", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit }, "Patch");
    fillSubjectAndDescription();
    fillUpdateLevel();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(PATCH_PAYLOAD);
  });

  it("sends reason migration when Migration is on", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, defaultMigration: true }, "Patch");
    expect(screen.getByRole("switch", { name: /migration/i })).toBeChecked();
    fillSubjectAndDescription();
    fillUpdateLevel();
    submit();
    expect(onSubmit).toHaveBeenCalledWith({ ...PATCH_PAYLOAD, reason: "migration" });
  });

  it("sends none of the Discussion-only fields after switching from a filled-in Discussion", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, defaultUpdateLevel: "7.1.0.42" });
    fillRequiredFields();
    fireEvent.change(screen.getByLabelText(/related internal issue/i), {
      target: { value: "example/internal#12" },
    });
    chooseType("Patch");
    expect(createButton()).toBeEnabled();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(PATCH_PAYLOAD);
    const payload = onSubmit.mock.calls[0][0];
    for (const key of ["priorityLevel", "priorityJustification", "relatedInternalIssues"]) {
      expect(payload).not.toHaveProperty(key);
    }
  });
});

describe("CreateGithubIssueDialog — Feature Request", () => {
  const FEATURE_PAYLOAD = {
    reason: "default",
    title: "Token issuance is slow",
    description: "Latency spiked after the last deploy.",
    issueTypeLabel: "Type/Feature",
    // Never the case's update level: a feature request is filed with "-".
    updateLevel: "-",
    repoOverride: { owner: "example-org", repo: "example-repo" },
  };

  it("shows exactly Type, Subject, Description, Business Use Case, Related Git Issue(s) and Migration, in order", () => {
    renderDialog({}, "Feature Request");
    const controls: [string, HTMLElement][] = [
      ["Type", screen.getByRole("combobox", { name: /^type/i })],
      ["Subject", screen.getByRole("textbox", { name: /^subject/i })],
      ["Description", screen.getByRole("textbox", { name: /^description/i })],
      ["Business Use Case", screen.getByRole("textbox", { name: /^business use case/i })],
      ["Related Git Issue(s)", screen.getByRole("textbox", { name: /^related git issue\(s\)/i })],
      ["Migration", screen.getByRole("switch", { name: /^migration/i })],
    ];
    controls.slice(1).forEach(([name, control], i) => {
      const [previousName, previous] = controls[i];
      expect(
        previous.compareDocumentPosition(control) & Node.DOCUMENT_POSITION_FOLLOWING,
        `${name} comes after ${previousName}`,
      ).toBeTruthy();
    });
    expect(screen.getByRole("textbox", { name: /^subject/i })).toHaveAttribute(
      "placeholder",
      "Short summary of the feature",
    );
    expect(screen.getByRole("textbox", { name: /^description/i })).toHaveAttribute(
      "placeholder",
      "What should the feature do?",
    );
    expect(screen.getByLabelText(/business use case/i)).not.toBeRequired();
    expect(screen.getByLabelText(/related git issue/i)).not.toBeRequired();
    expect(screen.queryByRole("combobox", { name: /^priority/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /reproducing steps/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /update level/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /public git issue/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /related internal issue/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: /hotfix required/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: /regression/i })).not.toBeInTheDocument();
  });

  it("requires Subject and Description, one blank at a time", () => {
    renderDialog({}, "Feature Request");
    expect(createButton()).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/subject/i), { target: { value: "A feature" } });
    expect(createButton()).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/subject/i), { target: { value: "" } });
    fireEvent.change(screen.getByLabelText(/^description/i), { target: { value: "Does a thing" } });
    expect(createButton()).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/subject/i), { target: { value: "A feature" } });
    expect(createButton()).toBeEnabled();
  });

  it("sends exactly the Feature Request payload, through the confirm step", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, onboardingInProgress: true }, "Feature Request");
    fillSubjectAndDescription();
    fireEvent.change(screen.getByLabelText(/business use case/i), {
      target: { value: "  Customer needs SSO  " },
    });
    fireEvent.change(screen.getByLabelText(/related git issue/i), {
      target: { value: "example/repo#7" },
    });
    fireEvent.click(createButton());
    expect(onSubmit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion$/i }));
    expect(onSubmit).toHaveBeenCalledWith({
      ...FEATURE_PAYLOAD,
      businessUseCase: "Customer needs SSO",
      relatedGitIssues: "example/repo#7",
      onboardingInProgress: true,
    });
  });

  it("omits the business use case and related Git issues when blank", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit }, "Feature Request");
    fillSubjectAndDescription();
    fireEvent.change(screen.getByLabelText(/business use case/i), { target: { value: "   " } });
    submit();
    expect(onSubmit).toHaveBeenCalledWith(FEATURE_PAYLOAD);
  });

  it("sends none of the Discussion fields after switching from a filled-in Discussion", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, defaultUpdateLevel: "7.1.0.42" });
    fillRequiredFields();
    fireEvent.change(screen.getByLabelText(/reproducing steps/i), { target: { value: "1. Log in" } });
    fireEvent.change(screen.getByLabelText(/public git issue/i), {
      target: { value: "https://github.com/example/example/issues/1" },
    });
    fireEvent.click(screen.getByRole("switch", { name: /hotfix required/i }));
    pick(/hotfix reason/i, "Unable to Upgrade to Latest U2");
    fireEvent.click(screen.getByRole("switch", { name: /regression/i }));
    fireEvent.change(screen.getByLabelText(/related internal issue/i), {
      target: { value: "example/internal#12" },
    });
    chooseType("Feature Request");
    expect(createButton()).toBeEnabled();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(FEATURE_PAYLOAD);
    const payload = onSubmit.mock.calls[0][0];
    for (const key of [
      "priorityLevel",
      "priorityJustification",
      "reproducingSteps",
      "publicIssueUrl",
      "hotFixRequired",
      "hotFixReason",
      "regression",
      "relatedInternalIssues",
    ]) {
      expect(payload).not.toHaveProperty(key);
    }
  });

  it("sends reason migration when Migration is on", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit }, "Feature Request");
    fillSubjectAndDescription();
    fireEvent.click(screen.getByRole("switch", { name: /migration/i }));
    submit();
    expect(onSubmit).toHaveBeenCalledWith({ ...FEATURE_PAYLOAD, reason: "migration" });
  });

  it("still pre-ticks Migration from defaultMigration", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit, defaultMigration: true }, "Feature Request");
    expect(screen.getByRole("switch", { name: /migration/i })).toBeChecked();
    fillSubjectAndDescription();
    submit();
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ reason: "migration" }));
  });
});

describe("CreateGithubIssueDialog — repo options (showRepoField)", () => {
  it("resolves the selected option's real owner/repo into repoOverride, not a hardcoded owner", () => {
    const onSubmit = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        showRepoField
        onClose={() => {}}
        onSubmit={onSubmit}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^open discussion$/i }));
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        repoOverride: { owner: "example-org", repo: "example-repo" },
      }),
    );
  });

  it("shows the resolved owner/repo (not a hardcoded string) on the confirm step", () => {
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        showRepoField
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    const confirmDialog = screen.getByRole("dialog", {
      name: /open this product discussion/i,
    });
    expect(within(confirmDialog).getAllByText(/example-org\/example-repo/)).toHaveLength(1);
    expect(within(confirmDialog).getByText("example-org/example-repo")).toBeInTheDocument();
  });

  it("disables the repo select while options are loading, instead of rendering broken values", () => {
    mockUseGetProductRepoMapping.mockReturnValue({
      data: undefined,
      isLoading: true,
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
    } as any);
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        showRepoField
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    expect(screen.queryByRole("combobox", { name: /choose repository/i })).not.toBeInTheDocument();
    expect(screen.getByText(/looking up the github repository/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeDisabled();
  });

  it("keeps Open discussion disabled while repo options are still loading, even with every other field filled", () => {
    mockUseGetProductRepoMapping.mockReturnValue({
      data: undefined,
      isLoading: true,
      isError: false,
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
    } as any);
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        showRepoField
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    // No repo can be selected yet — the select itself is disabled — so
    // submitting now would silently omit repoOverride for a cloud case.
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeDisabled();
  });

  it("keeps Open discussion disabled when the repo options fetch has failed", () => {
    mockUseGetProductRepoMapping.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: true,
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
    } as any);
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        showRepoField
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeDisabled();
  });

  it("keeps Open discussion disabled when the lookup finds no mapping", () => {
    mockUseGetProductRepoMapping.mockReturnValue({
      data: null,
      isLoading: false,
      isError: false,
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
    } as any);
    render(
      <CreateGithubIssueDialog
        open
        productName="Totally Unknown Product"
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    expect(screen.getByText(/no github repository is mapped/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeDisabled();
  });

  it("shows the repository the lookup returned", () => {
    mockUseGetProductRepoMapping.mockReturnValue({
      data: {
        productName: "Beta",
        owner: "example-org",
        repository: "other-repo",
        githubLabel: "Beta",
      },
      isLoading: false,
      isError: false,
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
    } as any);
    render(
      <CreateGithubIssueDialog
        open
        productName="Beta"
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    expect(
      screen.getByText(/example-org\/other-repo \(Beta\)/),
    ).toBeInTheDocument();
  });

  it("keeps Open discussion disabled while a linked project's status is still loading", () => {
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        projectStatusPending
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    expect(screen.getByText(/waiting for this case's project status/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeDisabled();
  });

  it("keeps Open discussion disabled when the project lookup failed, until retry", () => {
    const onRetryProjectStatus = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        projectStatusFailed
        onRetryProjectStatus={onRetryProjectStatus}
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    expect(screen.getByText(/could not load this case's project status/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: /try again/i }));
    expect(onRetryProjectStatus).toHaveBeenCalledOnce();
  });
});

describe("CreateGithubIssueDialog — confirm step before filing a real issue", () => {
  // Filing an issue is a real write to an external repo with no delete on
  // either side, so it must never fire on the first click.
  it("does not call onSubmit on the first click — opens a confirm step instead", () => {
    const onSubmit = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={onSubmit}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    expect(onSubmit).not.toHaveBeenCalled();
    expect(
      screen.getByRole("heading", { name: /open this product discussion/i }),
    ).toBeInTheDocument();
  });

  it("calls onSubmit with the built payload only after confirming", () => {
    const onSubmit = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={onSubmit}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^open discussion$/i }));
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        reason: "default",
        title: "Token issuance is slow",
        description: "Latency spiked after the last deploy.",
        issueTypeLabel: "Type/Discussion",
        priorityLevel: "Priority/High(P1)",
        repoOverride: { owner: "example-org", repo: "example-repo" },
      }),
    );
  });

  it("backing out of the confirm step does not submit", async () => {
    const onSubmit = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={onSubmit}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^back$/i }));
    expect(onSubmit).not.toHaveBeenCalled();
    // MUI's Dialog exit is animated, so the node lingers briefly after Back
    // is clicked — wait for the unmount rather than asserting synchronously.
    await waitFor(() =>
      expect(
        screen.queryByRole("heading", { name: /open this product discussion/i }),
      ).not.toBeInTheDocument(),
    );
    // The form itself is still open/usable, not reset or closed.
    expect(screen.getByRole("button", { name: /^open discussion…$/i })).toBeEnabled();
  });

  it("surfaces the error inside the confirm step, not just the form behind it", () => {
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error="Something went wrong filing the issue."
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    const confirmDialog = screen.getByRole("dialog", {
      name: /open this product discussion/i,
    });
    expect(
      within(confirmDialog).getByText("Something went wrong filing the issue."),
    ).toBeInTheDocument();
  });

  it("disables Back and Open discussion while a submit is in flight", () => {
    const onSubmit = vi.fn();
    const { rerender } = render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        onClose={() => {}}
        onSubmit={onSubmit}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));

    rerender(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting
        error={null}
        onClose={() => {}}
        onSubmit={onSubmit}
      />,
    );
    const confirmDialog = screen.getByRole("dialog", {
      name: /open this product discussion/i,
    });
    expect(within(confirmDialog).getByRole("button", { name: /^back$/i })).toBeDisabled();
    expect(within(confirmDialog).getByRole("button", { name: /^open discussion$/i })).toBeDisabled();
  });
});

describe("CreateGithubIssueDialog — confirm step", () => {
  it("says it opens a GitHub issue and lists the case details with the update level sent", () => {
    renderDialog({
      confirmDetails: { account: "Acme Corp", product: "WSO2 Identity Server", productVersion: "7.0.0" },
      defaultUpdateLevel: "42",
    });
    fillRequiredFields();
    fireEvent.click(createButton());
    const dlg = screen.getByRole("dialog", { name: /open this product discussion/i });
    expect(within(dlg).getByText(/This opens a GitHub issue with the details below\. Make sure no sensitive information is included\./)).toBeInTheDocument();
    expect(within(dlg).queryByText(/real GitHub issue/)).toBeNull();
    for (const [label, value] of [
      ["Account", "Acme Corp"],
      ["Product", "WSO2 Identity Server"],
      ["Product version", "7.0.0"],
      ["Update level", "42"],
    ]) {
      expect(within(dlg).getByText(label)).toBeInTheDocument();
      expect(within(dlg).getByText(value)).toBeInTheDocument();
    }
    expect(within(dlg).getByText("Repo")).toBeInTheDocument();
    expect(within(dlg).getByText("Check these details before you open the discussion.")).toBeInTheDocument();
  });

  it("shows a dash for details that are missing", () => {
    renderDialog({ defaultUpdateLevel: "" });
    fillRequiredFields();
    fireEvent.click(createButton());
    const dlg = screen.getByRole("dialog", { name: /open this product discussion/i });
    expect(within(dlg).getAllByText("—").length).toBeGreaterThanOrEqual(3);
  });
});

describe("CreateGithubIssueDialog — success view", () => {
  it("links to the in-app product discussion when a work item came back, and closes on click", () => {
    const onClose = vi.fn();
    render(
      <MemoryRouter>
        <CreateGithubIssueDialog
          open
          productName="Alpha"
          submitting={false}
          error={null}
          createdIssue={{
            message: "Issue created.",
            issue: { url: "https://github.com/example-org/example/issues/42", number: 42, repo: "example" },
            workItem: { id: "wi 1", number: "PD-7" },
          }}
          onClose={onClose}
          onSubmit={() => {}}
        />
      </MemoryRouter>,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    const link = screen.getByRole("link", { name: "PD-7" });
    expect(link).toHaveAttribute("href", "/product-discussions/wi%201");
    fireEvent.click(link);
    expect(onClose).toHaveBeenCalled();
  });

  it("shows a clickable link to the created issue instead of closing", () => {
    const onClose = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        createdIssue={{
          message: "Issue created.",
          issue: { url: "https://github.com/example-org/example/issues/42", number: 42, repo: "example" },
        }}
        onClose={onClose}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));

    const link = screen.getByRole("link", { name: /example#42/i });
    expect(link).toHaveAttribute(
      "href",
      "https://github.com/example-org/example/issues/42",
    );
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: /^done$/i }));
    expect(onClose).toHaveBeenCalled();
  });

  it("falls back to the response message when no issue URL is present", () => {
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        createdIssue={{ message: "Filed, awaiting SN sync." }}
        onClose={() => {}}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    expect(screen.getByText("Filed, awaiting SN sync.")).toBeInTheDocument();
  });

  it("closes the whole dialog when the raised view is dismissed with Escape", () => {
    const onClose = vi.fn();
    render(
      <CreateGithubIssueDialog
        open
        productName="Alpha"
        submitting={false}
        error={null}
        createdIssue={{ message: "Issue created." }}
        onClose={onClose}
        onSubmit={() => {}}
      />,
    );
    fillRequiredFields();
    fireEvent.click(screen.getByRole("button", { name: /^open discussion…$/i }));
    fireEvent.keyDown(screen.getByText("Issue created."), { key: "Escape", code: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("goes back to the form when the confirm step is dismissed with Escape", () => {
    const onClose = vi.fn();
    renderDialog({ onClose });
    fillRequiredFields();
    fireEvent.click(createButton());
    fireEvent.keyDown(screen.getByText(/open this product discussion\?/i), { key: "Escape", code: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByLabelText(/subject/i)).toHaveValue("Token issuance is slow");
  });
});

describe("CreateGithubIssueDialog — Related Internal Issue(s) search", () => {
  const OPEN_ONE = discussion({ issueNumber: 12, title: "Login fails", htmlUrl: "https://github.com/wso2/product-is/issues/12" });
  const CLOSED_ONE = discussion({ issueNumber: 7, title: "Old token bug", state: "CLOSED", htmlUrl: "https://github.com/wso2/product-is/issues/7" });
  const NO_URL = discussion({ owner: "acme", repository: "svc", issueNumber: 3, title: "No url here" });

  function withResults(...items: ReturnType<typeof discussion>[]): void {
    mockSearch.mockReturnValue({
      data: items,
      isFetching: false,
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
    } as any);
  }

  function raise(onSubmit: ReturnType<typeof vi.fn>): Record<string, unknown> {
    fillRequiredFields();
    submit();
    return onSubmit.mock.calls[0][0] as Record<string, unknown>;
  }

  it("sends one line per chip in order, a closed discussion staying selectable", () => {
    withResults(OPEN_ONE, CLOSED_ONE);
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    pickDiscussion(/#12/);
    pickDiscussion(/#7/);
    // Text that matches nothing, so Enter commits it rather than a highlighted result.
    withResults();
    addFreeEntry("see also PD-99");
    expect(raise(onSubmit).relatedInternalIssues).toBe(
      [
        "https://github.com/wso2/product-is/issues/12",
        "https://github.com/wso2/product-is/issues/7",
        "see also PD-99",
      ].join("\n"),
    );
  });

  it("adds the same typed entry only once", () => {
    withResults();
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    addFreeEntry("see also PD-99");
    addFreeEntry("see also PD-99");
    expect(screen.getAllByRole("button", { name: "see also PD-99" })).toHaveLength(1);
    expect(raise(onSubmit).relatedInternalIssues).toBe("see also PD-99");
  });

  it("lists the related internal issues on the confirm step, typed text included", () => {
    withResults(OPEN_ONE);
    renderDialog();
    pickDiscussion(/#12/);
    withResults();
    fireEvent.change(relatedInput(), { target: { value: "auth" } });
    fillRequiredFields();
    fireEvent.click(createButton());
    const confirm = screen.getByRole("dialog", { name: /open this product discussion/i });
    expect(within(confirm).getByText("Related internal issue(s)")).toBeInTheDocument();
    expect(
      within(confirm).getByText(/https:\/\/github\.com\/wso2\/product-is\/issues\/12\s+auth/),
    ).toBeInTheDocument();
  });

  it("builds the github.com URL for a discussion without htmlUrl", () => {
    withResults(NO_URL);
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    pickDiscussion(/#3/);
    expect(raise(onSubmit).relatedInternalIssues).toBe("https://github.com/acme/svc/issues/3");
  });

  it("omits the field when nothing is chosen", () => {
    const onSubmit = vi.fn();
    renderDialog({ onSubmit });
    expect(raise(onSubmit)).not.toHaveProperty("relatedInternalIssues");
  });

  it("starts from initialValues, and the pre-selected discussion reaches the payload", () => {
    const onSubmit = vi.fn();
    renderDialog(
      {
        onSubmit,
        initialValues: {
          issueTypeLabel: "Type/Discussion",
          title: "Follow-up: login fails",
          priorityLevel: "Priority/Low(P3)",
          relatedInternalIssues: [{ owner: "wso2", repository: "product-is", issueNumber: 12, title: "Login fails" }],
        },
      },
      null,
    );
    expect(screen.getByLabelText(/subject/i)).toHaveValue("Follow-up: login fails");
    expect(screen.getByText("wso2/product-is#12 — Login fails")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/^description/i), { target: { value: "More detail." } });
    submit();
    expect(onSubmit).toHaveBeenCalledWith({
      reason: "default",
      title: "Follow-up: login fails",
      description: "More detail.",
      issueTypeLabel: "Type/Discussion",
      priorityLevel: "Priority/Low(P3)",
      relatedInternalIssues: "https://github.com/wso2/product-is/issues/12",
      repoOverride: { owner: "example-org", repo: "example-repo" },
    });
  });

  it("ignores a priority that is not an option", () => {
    renderDialog({ initialValues: { issueTypeLabel: "Type/Discussion", priorityLevel: "Priority/Bogus" } }, null);
    expect(screen.getByRole("combobox", { name: /^priority$/i })).toHaveTextContent("-- Select --");
  });
});

describe("CreateGithubIssueDialog with git internals off", () => {
  beforeEach(() => {
    gitInternalsEnabledMock.mockReturnValue(false);
    mockSearch.mockClear();
  });
  afterEach(() => {
    gitInternalsEnabledMock.mockReturnValue(true);
  });

  it("reads as before product discussions: title, button, plain Related Internal Issue(s), no discussion search", () => {
    renderDialog();
    expect(screen.getByText("Raise internal Git issue")).toBeInTheDocument();
    expect(screen.queryByText("Open product discussion")).toBeNull();
    expect(screen.getByRole("button", { name: "Raise issue…" })).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: /related internal issue/i })).toBeNull();
    expect(screen.getByPlaceholderText("Links or numbers of related internal issues")).toBeInTheDocument();
    // The discussion search is never enabled (third argument).
    expect(mockSearch).toHaveBeenCalled();
    expect(mockSearch.mock.calls.every((c) => c[2] === false)).toBe(true);
  });
});

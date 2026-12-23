
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import type { JSX } from "react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import CsmToolsPage from "@features/csm-tools/pages/CsmToolsPage";
import { TOOL_GROUPS, TOOLS } from "@features/csm-tools/toolRegistry";

function Where(): JSX.Element {
  const location = useLocation();
  return <output data-testid="where">{location.pathname + location.search + location.hash}</output>;
}

function renderAt(path: string): void {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Where />
      <Routes>
        <Route path="/tools/:toolId?" element={<CsmToolsPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("CsmToolsPage", () => {
  it("lists every tool under its group, in the four groups, inside a tool", async () => {
    renderAt("/tools/uuid");
    await screen.findByRole("heading", { name: "UUID Generator" });
    const nav = screen.getByRole("navigation", { name: "Tools" });
    for (const group of TOOL_GROUPS) {
      expect(within(nav).getByRole("heading", { name: group.label })).toBeInTheDocument();
    }
    expect(TOOL_GROUPS.map((g) => g.label)).toEqual(["Encode / Decode", "Format", "Generate", "Utilities"]);
    for (const tool of TOOLS) {
      expect(within(nav).getByRole("link", { name: tool.label })).toHaveAttribute("href", `/tools/${tool.id}`);
    }
  });

  it("registers each tool once, in a known group, with a unique id", () => {
    expect(new Set(TOOLS.map((t) => t.id)).size).toBe(TOOLS.length);
    const groups = new Set(TOOL_GROUPS.map((g) => g.id));
    for (const tool of TOOLS) expect(groups.has(tool.group)).toBe(true);
  });

  it("offers the Image Editor and Chart Designer under Utilities", async () => {
    renderAt("/tools/uuid");
    await screen.findByRole("heading", { name: "UUID Generator" });
    const nav = screen.getByRole("navigation", { name: "Tools" });
    expect(within(nav).getByRole("link", { name: "Image Editor" })).toHaveAttribute("href", "/tools/image-editor");
    expect(within(nav).getByRole("link", { name: "Chart Designer" })).toHaveAttribute("href", "/tools/chart-designer");
    expect(TOOLS.filter((t) => t.group === "utilities").map((t) => t.id)).toEqual(
      expect.arrayContaining(["image-editor", "chart-designer"]),
    );
  });

  it("opens the Image Editor from the path", async () => {
    renderAt("/tools/image-editor");
    expect(await screen.findByRole("heading", { name: "Image Editor" })).toBeInTheDocument();
  });

  it("opens no tool when no tool is in the path", () => {
    renderAt("/tools");
    expect(screen.queryByRole("navigation", { name: "Tools" })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Base64" })).not.toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools$/);
  });

  it("opens the tool named in the path", async () => {
    renderAt("/tools/uuid");
    expect(await screen.findByRole("heading", { name: "UUID Generator" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "UUID" })).toHaveAttribute("aria-current", "page");
  });

  it("sends an unknown tool back to the tile home at /tools", async () => {
    renderAt("/tools/no-such-tool");
    expect(await screen.findByRole("searchbox", { name: "Search tools" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools$/);
    expect(screen.queryByRole("heading", { name: "Base64" })).not.toBeInTheDocument();
  });

  it("has four merged encode and decode tools plus JWT and SAML in the group", () => {
    const ids = TOOLS.filter((t) => t.group === "encode-decode").map((t) => t.id);
    expect(ids).toEqual(["base64", "url", "html", "base64url", "jwt-decode", "saml-decode"]);
    expect(TOOLS.filter((t) => t.group === "encode-decode").map((t) => t.label)).toEqual([
      "Base64", "URL", "HTML", "Base64URL", "JWT Decode", "SAML Decode",
    ]);
  });

  it.each([
    ["base64-encode", "base64", "Base64", "Encode"],
    ["base64-decode", "base64", "Base64", "Decode"],
    ["url-encode", "url", "URL", "Encode"],
    ["url-decode", "url", "URL", "Decode"],
    ["html-encode", "html", "HTML", "Encode"],
    ["html-decode", "html", "HTML", "Decode"],
    ["base64url-encode", "base64url", "Base64URL", "Encode"],
    ["base64url-decode", "base64url", "Base64URL", "Decode"],
  ])("redirects the old id %s to /tools/%s with %s mode preselected", async (oldId, newId, title, mode) => {
    renderAt(`/tools/${oldId}`);
    expect(await screen.findByRole("heading", { name: title })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(new RegExp(`^/tools/${newId}$`));
    for (const m of ["Encode", "Decode"]) {
      expect(screen.getByRole("button", { name: m })).toHaveAttribute("aria-pressed", String(m === mode));
    }
  });

  it("opens a merged tool in Encode mode when there is no redirect state", async () => {
    renderAt("/tools/url");
    await screen.findByRole("heading", { name: "URL" });
    expect(screen.getByRole("button", { name: "Encode" })).toHaveAttribute("aria-pressed", "true");
  });

  it("does not treat object prototype names as old ids", async () => {
    renderAt("/tools/constructor");
    expect(await screen.findByRole("searchbox", { name: "Search tools" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools$/);
  });

  it("goes back to the tile home from the All tools link", async () => {
    renderAt("/tools/uuid");
    await screen.findByRole("heading", { name: "UUID Generator" });
    const link = screen.getByRole("link", { name: "All tools" });
    expect(link).toHaveAttribute("href", "/tools");
    fireEvent.click(link);
    expect(await screen.findByRole("searchbox", { name: "Search tools" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools$/);
  });

  it("switches tools from the list and starts the next one empty", async () => {
    renderAt("/tools/base64");
    const input = await screen.findByLabelText("Input (plain text)");
    fireEvent.change(input, { target: { value: "Jane Doe" } });
    expect(screen.getByLabelText("Output (Base64)")).toHaveValue("SmFuZSBEb2U=");

    fireEvent.click(screen.getByRole("link", { name: "Base64URL" }));
    expect(await screen.findByRole("heading", { name: "Base64URL" })).toBeInTheDocument();
    expect(screen.getByLabelText("Input (plain text)")).toHaveValue("");
    // Only the tool id is in the address; nothing typed is.
    expect(screen.getByTestId("where")).toHaveTextContent("/tools/base64url");
  });
});

describe("Tools tile home", () => {
  it("shows a tile for every tool under the four group headings, each linking to its tool", () => {
    renderAt("/tools");
    expect(screen.getByRole("heading", { level: 1, name: "Tools" })).toBeInTheDocument();
    const headings = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
    expect(headings).toEqual(["Encode / Decode", "Format", "Generate", "Utilities"]);
    for (const tool of TOOLS) {
      const link = screen.getByRole("link", { name: tool.label });
      expect(link).toHaveAttribute("href", `/tools/${tool.id}`);
      expect(link).toHaveAccessibleDescription(tool.description);
      expect(link.querySelector("svg")).not.toBeNull();
    }
  });

  it("puts each tile under its own group", () => {
    renderAt("/tools");
    for (const group of TOOL_GROUPS) {
      const section = screen.getByRole("heading", { name: group.label }).closest("section") as HTMLElement;
      const ids = within(section)
        .getAllByRole("link")
        .map((a) => a.getAttribute("href"));
      expect(ids).toEqual(TOOLS.filter((t) => t.group === group.id).map((t) => `/tools/${t.id}`));
    }
  });

  it("filters by label or description, ignoring case, and hides groups with no match", () => {
    renderAt("/tools");
    const box = screen.getByRole("searchbox", { name: "Search tools" });
    fireEvent.change(box, { target: { value: "  UUID " } });
    expect(screen.getByRole("link", { name: "UUID" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Base64" })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Format" })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Generate" })).toBeInTheDocument();

    // A word that is only in a description.
    fireEvent.change(box, { target: { value: "redact" } });
    expect(screen.getByRole("link", { name: "Image Editor" })).toBeInTheDocument();
    expect(screen.getAllByRole("link")).toHaveLength(1);

    fireEvent.change(box, { target: { value: "" } });
    expect(screen.getAllByRole("link")).toHaveLength(TOOLS.length);
  });

  it("says so when nothing matches", () => {
    renderAt("/tools");
    fireEvent.change(screen.getByRole("searchbox", { name: "Search tools" }), { target: { value: "zzzzqqq" } });
    expect(screen.getByText("No tools match your search.")).toBeInTheDocument();
    expect(screen.queryAllByRole("link")).toHaveLength(0);
    expect(screen.queryAllByRole("heading", { level: 2 })).toHaveLength(0);
  });

  it("keeps the search text out of the address and out of storage", () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    renderAt("/tools");
    fireEvent.change(screen.getByRole("searchbox", { name: "Search tools" }), { target: { value: "jwt" } });
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools$/);
    expect(window.location.search).toBe("");
    expect(setItem).not.toHaveBeenCalled();
    setItem.mockRestore();
  });

  it("opens the tool from its tile", async () => {
    renderAt("/tools");
    fireEvent.click(screen.getByRole("link", { name: "UUID" }));
    expect(await screen.findByRole("heading", { name: "UUID Generator" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools\/uuid$/);
  });
});

describe("tool registry", () => {
  it("gives every tool a description and an icon", () => {
    for (const tool of TOOLS) {
      expect(tool.description.trim().length, tool.id).toBeGreaterThan(0);
      expect(tool.icon, tool.id).toBeTruthy();
    }
  });
});


import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import type { JSX } from "react";
import { describe, expect, it } from "vitest";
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
  it("lists every tool under its group, in the four groups", () => {
    renderAt("/tools");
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

  it("offers the Image Editor and Chart Designer under Utilities", () => {
    renderAt("/tools");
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

  it("opens the first tool when no tool is in the path", async () => {
    renderAt("/tools");
    expect(await screen.findByRole("heading", { name: "Base64 Encode" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Base64 Encode" })).toHaveAttribute("aria-current", "page");
  });

  it("opens the tool named in the path", async () => {
    renderAt("/tools/uuid");
    expect(await screen.findByRole("heading", { name: "UUID Generator" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "UUID" })).toHaveAttribute("aria-current", "page");
  });

  it("sends an unknown tool back to /tools", async () => {
    renderAt("/tools/no-such-tool");
    expect(await screen.findByRole("heading", { name: "Base64 Encode" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tools$/);
  });

  it("switches tools from the list and starts the next one empty", async () => {
    renderAt("/tools/base64-encode");
    const input = await screen.findByLabelText("Input (plain text)");
    fireEvent.change(input, { target: { value: "Jane Doe" } });
    expect(screen.getByLabelText("Output (Base64)")).toHaveValue("SmFuZSBEb2U=");

    fireEvent.click(screen.getByRole("link", { name: "Base64URL Encode" }));
    expect(await screen.findByRole("heading", { name: "Base64URL Encode" })).toBeInTheDocument();
    expect(screen.getByLabelText("Input (plain text)")).toHaveValue("");
    // Only the tool id is in the address; nothing typed is.
    expect(screen.getByTestId("where")).toHaveTextContent("/tools/base64url-encode");
  });
});

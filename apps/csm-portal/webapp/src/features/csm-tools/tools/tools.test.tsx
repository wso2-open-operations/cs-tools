
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { toBase64 } from "@features/csm-tools/utils/base64";
import Base64DecodeTool from "./Base64DecodeTool";
import CorsBuilderTool from "./CorsBuilderTool";
import DiffViewerTool from "./DiffViewerTool";
import HashTool from "./HashTool";
import HtmlDecodeTool from "./HtmlDecodeTool";
import HttpStatusTool from "./HttpStatusTool";
import JsonBeautifyTool from "./JsonBeautifyTool";
import JwtDecodeTool from "./JwtDecodeTool";
import PasswordTool from "./PasswordTool";
import RegexTesterTool from "./RegexTesterTool";
import SamlDecodeTool from "./SamlDecodeTool";
import TimestampTool from "./TimestampTool";
import UuidTool from "./UuidTool";
import XmlBeautifyTool from "./XmlBeautifyTool";

// Nothing a tool is given may leave the page, be stored or be logged. The spies
// are made fresh for every test: restoring them after one test would leave the
// next test checking spies that no longer record anything.
const fetchSpy = vi.fn();
const beaconSpy = vi.fn();
let setItemSpy: ReturnType<typeof vi.spyOn>;
let consoleSpies: Array<ReturnType<typeof vi.spyOn>>;
let xhrOpen: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  vi.stubGlobal("fetch", fetchSpy);
  Object.defineProperty(navigator, "sendBeacon", { value: beaconSpy, configurable: true });
  xhrOpen = vi.spyOn(XMLHttpRequest.prototype, "open");
  setItemSpy = vi.spyOn(Storage.prototype, "setItem");
  consoleSpies = (["log", "info", "warn", "error", "debug"] as const).map((m) => vi.spyOn(console, m));
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  fetchSpy.mockClear();
  beaconSpy.mockClear();
});

function expectNothingLeft(): void {
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(beaconSpy).not.toHaveBeenCalled();
  expect(xhrOpen).not.toHaveBeenCalled();
  expect(setItemSpy).not.toHaveBeenCalled();
  expect(window.location.search).toBe("");
  expect(window.location.hash).toBe("");
  for (const spy of consoleSpies) expect(spy).not.toHaveBeenCalled();
}

function type(label: string | RegExp, value: string): void {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

function segment(value: unknown): string {
  return toBase64(JSON.stringify(value)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

describe("converter tools", () => {
  it("decodes as you type, shows an error for bad input, and clears", () => {
    render(<Base64DecodeTool />);
    type("Input (Base64)", "SmFuZSBEb2U=");
    expect(screen.getByLabelText("Output (plain text)")).toHaveValue("Jane Doe");
    type("Input (Base64)", "***");
    expect(screen.getByRole("alert")).toHaveTextContent("Invalid Base64 string. Please check your input.");
    expect(screen.getByLabelText("Output (plain text)")).toHaveValue("");
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.getByLabelText("Input (Base64)")).toHaveValue("");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expectNothingLeft();
  });

  it("copies the output", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    render(<Base64DecodeTool />);
    expect(screen.getByRole("button", { name: "Copy output" })).toBeDisabled();
    type("Input (Base64)", "SmFuZSBEb2U=");
    fireEvent.click(screen.getByRole("button", { name: "Copy output" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("Jane Doe"));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  it("shows decoded HTML as text, never as markup", () => {
    const { container } = render(<HtmlDecodeTool />);
    type("Input (HTML-encoded)", "&lt;img src=x onerror=alert(1)&gt; &amp; done");
    expect(screen.getByLabelText("Output (plain text)")).toHaveValue("<img src=x onerror=alert(1)> & done");
    expect(container.querySelector("img")).toBeNull();
    expectNothingLeft();
  });

  it("formats JSON, switches to minify and changes the indent", () => {
    render(<JsonBeautifyTool />);
    type("Input (JSON)", '{"a":[1,2]}');
    expect(screen.getByLabelText("Output (formatted)")).toHaveValue('{\n  "a": [\n    1,\n    2\n  ]\n}');
    fireEvent.click(screen.getByRole("button", { name: "Minify" }));
    expect(screen.getByLabelText("Output (minified)")).toHaveValue('{"a":[1,2]}');
    expect(screen.queryByLabelText("Indent")).not.toBeInTheDocument();
    expectNothingLeft();
  });

  it("formats XML and reports malformed XML", () => {
    render(<XmlBeautifyTool />);
    type("Input (XML)", "<a><b>x</b></a>");
    expect(screen.getByLabelText("Output (formatted)")).toHaveValue("<a>\n  <b>x</b>\n</a>");
    type("Input (XML)", "<a><b></a>");
    expect(screen.getByRole("alert")).toHaveTextContent(/^Invalid XML: /);
    expectNothingLeft();
  });

  it("decodes a SAML message", async () => {
    render(<SamlDecodeTool />);
    expect(screen.getByText("Decoded locally in your browser")).toBeInTheDocument();
    type("Input (encoded SAML)", toBase64("<a><b>x</b></a>"));
    await waitFor(() => expect(screen.getByLabelText("Output (XML)")).toHaveValue("<a>\n  <b>x</b>\n</a>"));
    expectNothingLeft();
  });
});

describe("JWT decode", () => {
  const token = (payload: unknown): string => `${segment({ alg: "none", typ: "JWT" })}.${segment(payload)}.c2ln`;

  it("shows header, payload, signature and an expired notice, with the local-only note", () => {
    render(<JwtDecodeTool />);
    expect(screen.getByText("Decoded locally in your browser")).toBeInTheDocument();
    type("JWT token", token({ sub: "jane.doe@example.com", exp: 1000000000 }));
    expect(screen.getByText(/^Expired: the exp claim is/)).toBeInTheDocument();
    expect(screen.getByLabelText("Header")).toHaveTextContent('"alg": "none"');
    expect(screen.getByLabelText("Payload")).toHaveTextContent('"sub": "jane.doe@example.com"');
    expect(screen.getByLabelText("Signature (not verified)")).toHaveTextContent("c2ln");
    expectNothingLeft();
  });

  it("says not expired (not valid) for a future exp, and never claims the signature is good", () => {
    render(<JwtDecodeTool />);
    type("JWT token", token({ exp: 4102444800 }));
    expect(screen.getByText(/^Not expired: the exp claim is/)).toBeInTheDocument();
    expect(screen.queryByText(/valid/i, { selector: "[role=alert], .MuiAlert-message" })).not.toBeInTheDocument();
    expect(screen.getByText(/signature is not verified/i)).toBeInTheDocument();
  });

  it("reports no exp and a malformed token", () => {
    render(<JwtDecodeTool />);
    type("JWT token", token({ sub: "x" }));
    expect(screen.getByText("No expiry (exp) claim found in the payload.")).toBeInTheDocument();
    type("JWT token", "a.b");
    expect(screen.getByRole("alert")).toHaveTextContent("Invalid JWT: expected 3 parts separated by dots.");
    expect(screen.queryByLabelText("Header")).not.toBeInTheDocument();
  });
});

describe("generators", () => {
  it("hashes the input with all four algorithms", async () => {
    render(<HashTool />);
    type("Input", "abc");
    const list = await screen.findByLabelText("Hashes");
    await waitFor(() => expect(within(list).getAllByRole("button", { name: /^Copy / })).toHaveLength(4));
    expect(within(list).getByText("900150983cd24fb0d6963f7d28e17f72")).toBeInTheDocument();
    expect(
      within(list).getByText("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"),
    ).toBeInTheDocument();
    expectNothingLeft();
  });

  it("makes several UUIDs and offers Copy all", () => {
    render(<UuidTool />);
    fireEvent.change(screen.getByLabelText("Count"), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(within(screen.getByLabelText("Generated UUIDs")).getAllByText(/^[0-9a-f-]{36}$/)).toHaveLength(3);
    expect(screen.getByRole("button", { name: "Copy all" })).toBeInTheDocument();
    expectNothingLeft();
  });

  it("generates a password of the chosen length and strength, and refuses an empty selection", () => {
    render(<PasswordTool />);
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    const password = (screen.getByLabelText("Password") as HTMLInputElement).value;
    expect(password).toMatch(/^[A-Za-z0-9]{16}$/);
    expect(screen.getByRole("progressbar", { name: "Password strength" })).toHaveAttribute("aria-valuetext", "Very Strong");

    for (const name of [/Uppercase/, /Lowercase/, /Numbers/]) fireEvent.click(screen.getByRole("checkbox", { name }));
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Select at least one character type.");
    expect(screen.getByLabelText("Password")).toHaveValue("");
    expectNothingLeft();
  });
});

describe("utilities", () => {
  it("converts a timestamp", () => {
    render(<TimestampTool />);
    type(/Unix seconds\/ms or date string/, "1700000000");
    const rows = screen.getByLabelText("Converted values");
    expect(within(rows).getByText("2023-11-14T22:13:20.000Z")).toBeInTheDocument();
    type(/Unix seconds\/ms or date string/, "nonsense");
    expect(screen.getByRole("alert")).toHaveTextContent("Invalid timestamp or date string.");
    fireEvent.click(screen.getByRole("button", { name: "Now" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expectNothingLeft();
  });

  it("filters the HTTP status list and reports no match", () => {
    render(<HttpStatusTool />);
    expect(screen.getByRole("heading", { name: "4xx Client Error" })).toBeInTheDocument();
    type(/Search by code/, "teapot");
    expect(screen.getByText("I'm a Teapot")).toBeInTheDocument();
    expect(screen.queryByText("Not Found")).not.toBeInTheDocument();
    type(/Search by code/, "zzzz");
    expect(screen.getByText("No matching status codes.")).toBeInTheDocument();
  });

  it("builds CORS headers live and warns about a wildcard with credentials", () => {
    render(<CorsBuilderTool />);
    expect(screen.getByLabelText("Response headers")).toHaveValue(
      [
        "Access-Control-Allow-Origin: *",
        "Access-Control-Allow-Methods: GET, POST, OPTIONS",
        "Access-Control-Allow-Headers: Content-Type, Authorization",
        "Access-Control-Max-Age: 86400",
      ].join("\n"),
    );
    fireEvent.click(screen.getByRole("checkbox", { name: "Access-Control-Allow-Credentials: true" }));
    expect(screen.getByText(/refuse a wildcard origin/)).toBeInTheDocument();
    type("Access-Control-Allow-Origin", "https://app.example.com");
    expect(screen.queryByText(/refuse a wildcard origin/)).not.toBeInTheDocument();
    expect((screen.getByLabelText("Response headers") as HTMLTextAreaElement).value).toContain(
      "Access-Control-Allow-Credentials: true",
    );
  });

  it("highlights regex matches with elements, not markup", () => {
    const { container } = render(<RegexTesterTool />);
    type("Pattern", "<b>|\\d+");
    type("Test string", "x <b>bold</b> 42");
    expect(screen.getByRole("status")).toHaveTextContent("2 matches found");
    const marks = Array.from(container.querySelectorAll("mark")).map((m) => m.textContent);
    expect(marks).toEqual(["<b>", "42"]);
    // The pasted "<b>" is text: no <b> element exists in the output.
    expect(container.querySelector("b")).toBeNull();
    type("Pattern", "(");
    expect(screen.getByRole("alert")).toHaveTextContent(/^Invalid regex: /);
    expectNothingLeft();
  });

  it("shows a line diff with its counts", () => {
    const { container } = render(<DiffViewerTool />);
    type("Original", "one\ntwo");
    type("Modified", "one\n<i>2</i>");
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    expect(screen.getByRole("status")).toHaveTextContent("+1 added -1 removed");
    const diff = screen.getByLabelText("Differences");
    expect(diff).toHaveTextContent("- two");
    expect(diff).toHaveTextContent("+ <i>2</i>");
    expect(container.querySelector("i")).toBeNull();
    type("Original", "");
    type("Modified", "");
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Please enter text in both panels.");
    expectNothingLeft();
  });
});

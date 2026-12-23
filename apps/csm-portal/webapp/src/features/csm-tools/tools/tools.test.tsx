
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { toBase64 } from "@features/csm-tools/utils/base64";
import { runRegex, type RegexRequest } from "@features/csm-tools/utils/regex";
import Base64Tool from "./Base64Tool";
import Base64UrlTool from "./Base64UrlTool";
import ChartDesignerTool from "./ChartDesignerTool";
import CorsBuilderTool from "./CorsBuilderTool";
import DiffViewerTool from "./DiffViewerTool";
import HashTool from "./HashTool";
import HtmlTool from "./HtmlTool";
import HttpStatusTool from "./HttpStatusTool";
import ImageEditorTool from "./ImageEditorTool";
import JsonBeautifyTool from "./JsonBeautifyTool";
import JwtDecodeTool from "./JwtDecodeTool";
import PasswordTool from "./PasswordTool";
import RegexTesterTool from "./RegexTesterTool";
import SamlDecodeTool from "./SamlDecodeTool";
import TimestampTool from "./TimestampTool";
import UrlTool from "./UrlTool";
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

/**
 * jsdom has no Worker. This stands in for the regex worker: it runs the same
 * pure function on a microtask, or never answers when `hang` is set. It is
 * local, like the real one: it makes no network call.
 */
const workers: Array<{ terminated: boolean }> = [];
let hangWorkers = false;
class FakeRegexWorker {
  terminated = false;
  onmessage: ((e: { data: unknown }) => void) | null = null;
  onerror: (() => void) | null = null;
  constructor() {
    workers.push(this);
  }
  postMessage(req: RegexRequest): void {
    if (hangWorkers) return;
    queueMicrotask(() => {
      if (!this.terminated) this.onmessage?.({ data: { id: req.id, result: runRegex(req.pattern, req.flags, req.text) } });
    });
  }
  terminate(): void {
    this.terminated = true;
  }
}

beforeEach(() => {
  workers.length = 0;
  hangWorkers = false;
  vi.stubGlobal("Worker", FakeRegexWorker);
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

const CODECS = [
  { name: "Base64", Tool: Base64Tool, plain: "Jane Doe \u00e9", encoded: "SmFuZSBEb2Ugw6k=" },
  { name: "URL", Tool: UrlTool, plain: "a b&c=d/\u00e9", encoded: "a%20b%26c%3Dd%2F%C3%A9" },
  { name: "HTML", Tool: HtmlTool, plain: "<b>Tom & \"Jerry\"</b>", encoded: null },
  { name: "Base64URL", Tool: Base64UrlTool, plain: "???>>>", encoded: "Pz8_Pj4-" },
] as const;

describe("encode / decode tools", () => {
  it.each(CODECS)("$name: defaults to Encode and shows the toggle state", ({ Tool }) => {
    render(<Tool />);
    const group = screen.getByRole("group", { name: "Direction" });
    expect(within(group).getByRole("button", { name: "Encode" })).toHaveAttribute("aria-pressed", "true");
    expect(within(group).getByRole("button", { name: "Decode" })).toHaveAttribute("aria-pressed", "false");
  });

  it.each(CODECS)("$name: switches direction and round-trips the output through the input", ({ Tool, plain, encoded }) => {
    render(<Tool />);
    type(/^Input/, plain);
    const encodedOutput = (screen.getByLabelText(/^Output/) as HTMLTextAreaElement).value;
    expect(encodedOutput).not.toBe("");
    if (encoded) expect(encodedOutput).toBe(encoded);

    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    expect(screen.getByRole("button", { name: "Decode" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByLabelText(/^Input/)).toHaveValue(encodedOutput);
    expect(screen.getByLabelText(/^Output/)).toHaveValue(plain);

    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue(plain);
    expect(screen.getByLabelText(/^Output/)).toHaveValue(encodedOutput);
    expectNothingLeft();
  });

  it("clears the input on a switch when the output is empty or an error", () => {
    render(<Base64Tool initialMode="decode" />);
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    expect(screen.getByLabelText("Input (plain text)")).toHaveValue("");

    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    type("Input (Base64)", "***");
    expect(screen.getByRole("alert")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    expect(screen.getByLabelText("Input (plain text)")).toHaveValue("");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expectNothingLeft();
  });

  it("restores an input that could not be converted when switching straight back", () => {
    render(<UrlTool initialMode="decode" />);
    type(/^Input/, "%");
    expect(screen.getByRole("alert")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue("");
    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue("%");
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expectNothingLeft();
  });

  it("discards the stashed input once the input is edited", () => {
    render(<UrlTool initialMode="decode" />);
    type(/^Input/, "%");
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    type(/^Input/, "a b");
    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue("a%20b");
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue("a b");

    // Editing right after the switch also drops the stash.
    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    type(/^Input/, "%");
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    type(/^Input/, "x");
    type(/^Input/, "");
    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue("");
    expectNothingLeft();
  });

  it("keeps boundary whitespace through the HTML encode, decode, encode round trip", () => {
    render(<HtmlTool />);
    type(/^Input/, " x ");
    fireEvent.click(screen.getByRole("button", { name: "Decode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue(" x ");
    expect(screen.getByLabelText(/^Output/)).toHaveValue(" x ");
    fireEvent.click(screen.getByRole("button", { name: "Encode" }));
    expect(screen.getByLabelText(/^Input/)).toHaveValue(" x ");
    expectNothingLeft();
  });

  it("starts in the requested mode and uses that direction's labels", () => {
    render(<UrlTool initialMode="decode" />);
    expect(screen.getByRole("button", { name: "Decode" })).toHaveAttribute("aria-pressed", "true");
    type("Input (encoded)", "a%20b");
    expect(screen.getByLabelText("Output (plain text)")).toHaveValue("a b");
  });

  it("toggles from the keyboard-reachable buttons without touching the address or storage", () => {
    render(<Base64UrlTool />);
    const decode = screen.getByRole("button", { name: "Decode" });
    expect(decode.tagName).toBe("BUTTON");
    fireEvent.click(decode);
    expectNothingLeft();
  });
});

describe("converter tools", () => {
  it("decodes as you type, shows an error for bad input, and clears", () => {
    render(<Base64Tool initialMode="decode" />);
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
    render(<Base64Tool initialMode="decode" />);
    expect(screen.getByRole("button", { name: "Copy output" })).toBeDisabled();
    type("Input (Base64)", "SmFuZSBEb2U=");
    fireEvent.click(screen.getByRole("button", { name: "Copy output" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("Jane Doe"));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  it("shows decoded HTML as text, never as markup", () => {
    const { container } = render(<HtmlTool initialMode="decode" />);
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

  it("turns the notice to Expired by itself when exp passes, and shows big numbers unchanged", () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date("2030-01-01T00:00:00Z"));
      render(<JwtDecodeTool />);
      const exp = Math.floor(Date.now() / 1000) + 60;
      const raw = `${segment({ alg: "none" })}.${toBase64(`{"id":9007199254740993,"exp":${exp}}`).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")}.c2ln`;
      type("JWT token", raw);
      expect(screen.getByText(/^Not expired:/)).toBeInTheDocument();
      expect(screen.getByLabelText("Payload")).toHaveTextContent('"id": 9007199254740993');
      act(() => {
        vi.advanceTimersByTime(59_000);
      });
      expect(screen.getByText(/^Not expired:/)).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(2_000);
      });
      expect(screen.getByText(/^Expired:/)).toBeInTheDocument();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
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

  it("hashes whitespace-only input, and Clear resets", async () => {
    render(<HashTool />);
    type("Input", " ");
    const list = await screen.findByLabelText("Hashes");
    // MD5 of a single space.
    await waitFor(() => expect(within(list).getByText("7215ee9c7d9dc229d2921a40e899ec5f")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.queryByLabelText("Hashes")).not.toBeInTheDocument();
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

  it("shows the Max-Age error for incomplete numeric input and leaves the header out", () => {
    render(<CorsBuilderTool />);
    type("Access-Control-Max-Age (seconds)", "1e");
    expect(screen.getByText(/Use a whole number of seconds/)).toBeInTheDocument();
    expect((screen.getByLabelText("Response headers") as HTMLTextAreaElement).value).not.toContain("Max-Age");
    type("Access-Control-Max-Age (seconds)", "");
    expect(screen.queryByText(/Use a whole number of seconds/)).not.toBeInTheDocument();
    type("Access-Control-Max-Age (seconds)", "600");
    expect((screen.getByLabelText("Response headers") as HTMLTextAreaElement).value).toContain("Max-Age: 600");
  });

  it("highlights regex matches with elements, not markup", async () => {
    const { container } = render(<RegexTesterTool />);
    type("Pattern", "<b>|\\d+");
    type("Test string", "x <b>bold</b> 42");
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("2 matches found"));
    const marks = Array.from(container.querySelectorAll("mark")).map((m) => m.textContent);
    expect(marks).toEqual(["<b>", "42"]);
    // The pasted "<b>" is text: no <b> element exists in the output.
    expect(container.querySelector("b")).toBeNull();
    type("Pattern", "(");
    expect(await screen.findByRole("alert")).toHaveTextContent(/^Invalid regex: /);
    expectNothingLeft();
  });

  it("stops a regex that does not finish, shows a timeout, and recovers on new input", async () => {
    vi.useFakeTimers();
    try {
      hangWorkers = true;
      render(<RegexTesterTool />);
      type("Pattern", "^(a+)+$");
      type("Test string", "aaaaaaaaaaaaaaaaaaaaaaaaaaaa!");
      expect(screen.getByRole("status")).toHaveTextContent("Testing...");
      await act(async () => {
        await vi.advanceTimersByTimeAsync(2000);
      });
      expect(screen.getByRole("alert")).toHaveTextContent(/took longer than 2 seconds/);
      expect(workers[workers.length - 1].terminated).toBe(true);
      // The page is still usable: a new input starts a fresh run.
      hangWorkers = false;
      type("Pattern", "a+");
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(screen.queryByText(/took longer/)).not.toBeInTheDocument();
      expect(screen.getByRole("status")).toHaveTextContent("1 match found");
      expectNothingLeft();
    } finally {
      vi.useRealTimers();
    }
  });

  it("drops the worker of an earlier input so its result cannot show", async () => {
    hangWorkers = true;
    render(<RegexTesterTool />);
    type("Pattern", "a");
    type("Test string", "aaa");
    const first = workers[workers.length - 1];
    hangWorkers = false;
    type("Test string", "bbb");
    expect(first.terminated).toBe(true);
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("0 matches found"));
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

describe("Chart Designer", () => {
  it("asks for data, reports a parse error, and draws a chart from valid data without leaving the page", () => {
    const { container } = render(<ChartDesignerTool />);
    fireEvent.click(screen.getByRole("button", { name: "Generate chart" }));
    expect(screen.getByRole("alert")).toHaveTextContent('Please enter data or select "Load example" first.');

    type("Data (comma-separated)", "Labels, A");
    fireEvent.click(screen.getByRole("button", { name: "Generate chart" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/^Parse error: Need at least 2 rows/);

    fireEvent.click(screen.getByRole("button", { name: "Load example" }));
    type("Title", "<b>Sales</b>");
    fireEvent.click(screen.getByRole("button", { name: "Generate chart" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    const chart = screen.getByRole("img", { name: "Bar chart: <b>Sales</b>. 4 categories, 3 series." });
    expect(chart.querySelectorAll(".recharts-bar").length).toBe(3);
    const legend = screen.getByLabelText("Legend");
    expect(within(legend).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Products", "Services", "Support"]);
    // The title is text, never markup.
    expect(container.querySelector("b")).toBeNull();
    expect(screen.getByRole("heading", { name: "<b>Sales</b>" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Download PNG" })).toBeEnabled();
    expectNothingLeft();
  });

  it("rejects a huge pie with an input error before any colour work, and Clear still works", () => {
    render(<ChartDesignerTool />);
    fireEvent.click(screen.getByRole("button", { name: "Pie" }));
    const rows = Array.from({ length: 2000 }, (_, i) => `s${i},1`).join("\n");
    type("Data (comma-separated)", rows);
    const started = performance.now();
    fireEvent.click(screen.getByRole("button", { name: "Generate chart" }));
    expect(performance.now() - started).toBeLessThan(2000);
    expect(screen.getByRole("alert")).toHaveTextContent("Parse error: Too many slices: 2000. A chart can show at most 200.");
    expect(screen.queryByRole("img", { name: /^Pie chart/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.getByLabelText("Data (comma-separated)")).toHaveValue("");
    expectNothingLeft();
  });

  it("switches type, shows the pie hint and hides axis options for a single-series chart", () => {
    render(<ChartDesignerTool />);
    expect(screen.getByLabelText("Y min")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Doughnut" }));
    expect(screen.getByText("Single series: two columns, Category and Value.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Y min")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load example" }));
    fireEvent.click(screen.getByRole("button", { name: "Generate chart" }));
    expect(screen.getByRole("img", { name: /^Doughnut chart\. 3 slices\.$/ })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.queryByRole("img", { name: /Doughnut chart/ })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Data (comma-separated)")).toHaveValue("");
    expectNothingLeft();
  });
});

describe("Image Editor", () => {
  const created: string[] = [];
  const revoked: string[] = [];
  let anchorClick: ReturnType<typeof vi.spyOn>;

  /** A canvas context that records nothing and fails nothing; jsdom has no canvas. */
  function fakeContext(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
    return new Proxy({ canvas } as unknown as CanvasRenderingContext2D, {
      get(target, prop) {
        if (prop in target) return (target as never)[prop];
        if (prop === "getImageData") {
          return (_x: number, _y: number, w: number, h: number) => ({ data: new Uint8ClampedArray(w * h * 4), width: w, height: h });
        }
        return () => undefined;
      },
      set: () => true,
    });
  }

  beforeEach(() => {
    created.length = 0;
    revoked.length = 0;
    let n = 0;
    Object.defineProperty(URL, "createObjectURL", {
      value: vi.fn(() => {
        const url = `blob:test/${++n}`;
        created.push(url);
        return url;
      }),
      configurable: true,
    });
    Object.defineProperty(URL, "revokeObjectURL", { value: vi.fn((u: string) => revoked.push(u)), configurable: true });
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(function (this: HTMLCanvasElement) {
      return fakeContext(this);
    } as never);
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation((cb: BlobCallback) => cb(new Blob(["x".repeat(2048)])));
    anchorClick = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    vi.stubGlobal(
      "Image",
      class {
        naturalWidth = 200;
        naturalHeight = 100;
        onload: (() => void) | null = null;
        onerror: (() => void) | null = null;
        set src(_value: string) {
          queueMicrotask(() => this.onload?.());
        }
      },
    );
    vi.stubGlobal("ImageData", class { constructor(public data: Uint8ClampedArray, public width: number, public height: number) {} });
  });

  function open(type = "image/png"): void {
    const input = screen.getByLabelText("Choose image file");
    fireEvent.change(input, { target: { files: [new File(["x"], "shot.png", { type })] } });
  }

  it("starts with a drop zone, refuses a file that is not an image, and loads an image", async () => {
    render(<ImageEditorTool />);
    expect(screen.getByRole("button", { name: "Choose image" })).toBeInTheDocument();
    open("text/plain");
    expect(screen.getByRole("alert")).toHaveTextContent("That is not an image file.");
    expect(created).toHaveLength(0);

    open();
    expect(await screen.findByRole("img", { name: /^Image being edited/ })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByText("Current size: 200 by 100")).toBeInTheDocument();
    expect(screen.getByText("Estimated file size: 2.0 KB")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();
    // The temporary address used to decode the file is released.
    expect(revoked).toEqual(created);
    expectNothingLeft();
  });

  it("resizes with a locked ratio, crops from the number boxes, and undoes and redoes", async () => {
    render(<ImageEditorTool />);
    open();
    await screen.findByRole("img", { name: /^Image being edited/ });

    type("Width", "100");
    expect(screen.getByLabelText("Height")).toHaveValue(50);
    fireEvent.click(screen.getByRole("button", { name: "Resize" }));
    expect(screen.getByText("Current size: 100 by 50")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled();

    type("Width", "9000");
    fireEvent.click(screen.getByRole("button", { name: "Resize" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Max dimension is 8000px.");

    fireEvent.click(screen.getByRole("button", { name: "Crop" }));
    expect(screen.getByRole("button", { name: "Apply crop" })).toBeDisabled();
    type("Crop width", "40");
    type("Crop height", "20");
    fireEvent.click(screen.getByRole("button", { name: "Apply crop" }));
    expect(screen.getByText("Current size: 40 by 20")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(screen.getByText("Current size: 100 by 50")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "y", ctrlKey: true });
    expect(screen.getByText("Current size: 40 by 20")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(screen.getByText("Current size: 100 by 50")).toBeInTheDocument();
    expectNothingLeft();
  });

  it("downloads in the chosen format, releases the file address, and clears", async () => {
    render(<ImageEditorTool />);
    open();
    await screen.findByRole("img", { name: /^Image being edited/ });
    const before = created.length;
    expect(screen.queryByText(/^Quality:/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Download" }));
    expect(created).toHaveLength(before + 1);
    expect(anchorClick).toHaveBeenCalledTimes(1);
    expect((anchorClick.mock.contexts[0] as HTMLAnchorElement).download).toBe("edited.png");
    await waitFor(() => expect(revoked).toContain(created[before]));

    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.getByRole("button", { name: "Choose image" })).toBeInTheDocument();
    expect(screen.queryByRole("img", { name: /^Image being edited/ })).not.toBeInTheDocument();
    expectNothingLeft();
  });

  it("draws a redaction with the pointer and records an undo step", async () => {
    render(<ImageEditorTool />);
    open();
    const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
    fireEvent.pointerDown(canvas, { clientX: 10, clientY: 10, pointerId: 1, isPrimary: true, button: 0 });
    fireEvent.pointerUp(canvas, { clientX: 60, clientY: 40, pointerId: 1, isPrimary: true, button: 0 });
    expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled();
    expectNothingLeft();
  });

  it("does not bring the editor back when an older load ends after Clear", async () => {
    const pending: Array<{ onload: (() => void) | null; onerror: (() => void) | null }> = [];
    render(<ImageEditorTool />);
    open();
    await screen.findByRole("img", { name: /^Image being edited/ });
    vi.stubGlobal(
      "Image",
      class {
        naturalWidth = 200;
        naturalHeight = 100;
        onload: (() => void) | null = null;
        onerror: (() => void) | null = null;
        constructor() {
          pending.push(this);
        }
        set src(_value: string) {
          // Settled by the test, later.
        }
      },
    );
    open();
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.getByRole("button", { name: "Choose image" })).toBeInTheDocument();
    act(() => pending[0].onload?.());
    expect(screen.queryByRole("img", { name: /^Image being edited/ })).not.toBeInTheDocument();
    act(() => pending[0].onerror?.());
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(revoked).toEqual(expect.arrayContaining(created));
  });

  it("resizes by the whole typed number, and refuses a partial one", async () => {
    render(<ImageEditorTool />);
    open();
    await screen.findByRole("img", { name: /^Image being edited/ });
    fireEvent.click(screen.getByLabelText("Lock ratio"));
    type("Width", "1e3");
    type("Height", "20");
    fireEvent.click(screen.getByRole("button", { name: "Resize" }));
    expect(screen.getByText("Current size: 1000 by 20")).toBeInTheDocument();
    type("Width", "12abc");
    fireEvent.click(screen.getByRole("button", { name: "Resize" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Enter a valid width and height.");
  });

  it("lets only the pointer that started a drag move, end or cancel it", async () => {
    render(<ImageEditorTool />);
    open();
    const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
    const first = { pointerId: 1, isPrimary: true, button: 0 };
    fireEvent.pointerDown(canvas, { ...first, clientX: 10, clientY: 10 });
    // A second finger touches and lifts: the first drag stays active and uncommitted.
    fireEvent.pointerDown(canvas, { pointerId: 2, isPrimary: false, button: 0, clientX: 50, clientY: 50 });
    fireEvent.pointerUp(canvas, { pointerId: 2, isPrimary: false, button: 0, clientX: 50, clientY: 50 });
    fireEvent.pointerCancel(canvas, { pointerId: 2 });
    fireEvent.lostPointerCapture(canvas, { pointerId: 2 });
    expect(screen.getByRole("button", { name: "Download" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();
    fireEvent.pointerUp(canvas, { ...first, clientX: 60, clientY: 40 });
    expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled();
  });

  it("does not let a second primary pointer of another type replace an active drag", async () => {
    render(<ImageEditorTool />);
    open();
    const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
    const mouse = { pointerId: 1, pointerType: "mouse", isPrimary: true, button: 0 };
    const touch = { pointerId: 2, pointerType: "touch", isPrimary: true, button: 0 };
    fireEvent.pointerDown(canvas, { ...mouse, clientX: 10, clientY: 10 });
    // A touch contact is also primary: its press must be ignored while the mouse drag is active.
    fireEvent.pointerDown(canvas, { ...touch, clientX: 80, clientY: 80 });
    fireEvent.pointerUp(canvas, { ...touch, clientX: 90, clientY: 90 });
    expect(screen.getByRole("button", { name: "Download" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();
    fireEvent.pointerUp(canvas, { ...mouse, clientX: 60, clientY: 40 });
    expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled();
  });

  describe("a drag that is not committed", () => {
    const press = { clientX: 10, clientY: 10, pointerId: 1, isPrimary: true, button: 0 };

    it("is abandoned on pointer cancel and on lost capture: no preview stays and nothing is added", async () => {
      const drawImage = vi.fn();
      vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(function (this: HTMLCanvasElement) {
        return new Proxy(fakeContext(this), {
          get: (t, prop) => (prop === "drawImage" ? drawImage : (t as never)[prop]),
        });
      } as never);
      render(<ImageEditorTool />);
      open();
      const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
      for (const end of [fireEvent.pointerCancel, fireEvent.lostPointerCapture]) {
        fireEvent.pointerDown(canvas, press);
        fireEvent.pointerMove(canvas, { ...press, clientX: 60, clientY: 40 });
        expect(screen.getByRole("button", { name: "Download" })).toBeDisabled();
        const before = drawImage.mock.calls.length;
        end(canvas, press);
        // The display was repainted from the committed picture, and export is back.
        expect(drawImage.mock.calls.length).toBeGreaterThan(before);
        expect(screen.getByRole("button", { name: "Download" })).toBeEnabled();
        expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();
        // A late pointer up has no drag to commit.
        fireEvent.pointerUp(canvas, { ...press, clientX: 60, clientY: 40 });
        expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();
      }
    });

    it("ignores a non-primary pointer or a non-primary button", async () => {
      render(<ImageEditorTool />);
      open();
      const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
      fireEvent.pointerDown(canvas, { ...press, isPrimary: false });
      expect(screen.getByRole("button", { name: "Download" })).toBeEnabled();
      fireEvent.pointerUp(canvas, { ...press, clientX: 60, clientY: 40, isPrimary: false });
      fireEvent.pointerDown(canvas, { ...press, button: 2 });
      expect(screen.getByRole("button", { name: "Download" })).toBeEnabled();
      fireEvent.pointerUp(canvas, { ...press, clientX: 60, clientY: 40, button: 2 });
      expect(screen.getByRole("button", { name: "Undo" })).toBeDisabled();
    });

    it("cannot export while a drag is active, and exports again once it ends", async () => {
      render(<ImageEditorTool />);
      open();
      const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
      fireEvent.pointerDown(canvas, press);
      expect(screen.getByRole("button", { name: "Download" })).toBeDisabled();
      expect(screen.getByRole("button", { name: "Copy" })).toBeDisabled();
      fireEvent.click(screen.getByRole("button", { name: "Download" }));
      expect(anchorClick).not.toHaveBeenCalled();
      fireEvent.pointerUp(canvas, { ...press, clientX: 60, clientY: 40 });
      expect(screen.getByRole("button", { name: "Download" })).toBeEnabled();
      expect(screen.getByRole("button", { name: "Copy" })).toBeEnabled();
      expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled();
    });

    it("exports the committed canvas, never the display canvas that holds the preview", async () => {
      const exported: HTMLCanvasElement[] = [];
      vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(function (this: HTMLCanvasElement, cb: BlobCallback) {
        exported.push(this);
        cb(new Blob(["x"]));
      } as never);
      render(<ImageEditorTool />);
      open();
      const display = await screen.findByRole("img", { name: /^Image being edited/ });
      fireEvent.click(screen.getByRole("button", { name: "Download" }));
      expect(exported.length).toBeGreaterThan(0);
      expect(exported).not.toContain(display);
    });
  });

  it("adds a text label through a dialog, not a browser prompt", async () => {
    const prompt = vi.spyOn(window, "prompt");
    render(<ImageEditorTool />);
    open();
    const canvas = await screen.findByRole("img", { name: /^Image being edited/ });
    fireEvent.click(screen.getByRole("button", { name: "Text" }));
    fireEvent.pointerDown(canvas, { clientX: 5, clientY: 5, pointerId: 1, isPrimary: true, button: 0 });
    type("Label text", "Jane Doe");
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Undo" })).toBeEnabled());
    expect(prompt).not.toHaveBeenCalled();
  });
});

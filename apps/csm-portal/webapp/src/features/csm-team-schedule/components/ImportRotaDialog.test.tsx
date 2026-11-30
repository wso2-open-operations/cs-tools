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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const postMock = vi.fn();
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ post: postMock }) }));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import ImportRotaDialog from "./ImportRotaDialog";
import {
  alignRotaImportWeekends,
  buildRotaImportTemplate,
  skippedByFileEntry,
  toFileIndices,
  parseRotaImportFile,
  rotaImportOffered,
  rotaImportTurns,
  ROTA_IMPORT_TEMPLATE,
} from "../utils/rotaImport";
import type { ScheduleCatalogue } from "../types";
import type { ImportRotaResult } from "../api/useImportRota";

function fileText(over: Record<string, unknown> = {}): string {
  return JSON.stringify({ ...ROTA_IMPORT_TEMPLATE, ...over });
}

function result(over: Partial<ImportRotaResult> = {}): ImportRotaResult {
  return {
    rotaCode: "SRE_SAAS",
    from: "2026-11-01",
    to: "2026-11-30",
    mode: "replace",
    dryRun: true,
    cleared: 3,
    applied: 17,
    skipped: 2,
    skippedDays: [{ index: 0, dates: ["2026-11-07", "2026-11-08"] }],
    absencesCreated: 1,
    absencesRemoved: 0,
    absencesTrimmed: 0,
    ...over,
  };
}

function renderDialog(rotaCode = "SRE_SAAS", onClose = vi.fn(), catalogue?: ScheduleCatalogue) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <ImportRotaDialog open onClose={onClose} rotaCode={rotaCode} catalogue={catalogue} />
    </QueryClientProvider>,
  );
  return { onClose };
}

function chooseFile(text: string, name = "rota.json") {
  fireEvent.change(screen.getByLabelText("Rota file"), {
    target: { files: [new File([text], name, { type: "application/json" })] },
  });
}

describe("parseRotaImportFile", () => {
  it("accepts the template for its own rota, whatever the case of the code", () => {
    expect(parseRotaImportFile(fileText(), "sre_saas").file?.rotaCode).toBe("SRE_SAAS");
  });


  it.each([
    ["not JSON", "{", "The file is not valid JSON."],
    ["a list", "[]", "The file must hold one JSON object."],
    ["another schema version", fileText({ schemaVersion: 2 }), "schemaVersion must be 1."],
    ["no rota", fileText({ rotaCode: "" }), "rotaCode is missing."],
    ["another rota", fileText({ rotaCode: "SRE_IAAS" }), "This file is for SRE_IAAS, but the roster shows SRE_SAAS."],
    ["no period", fileText({ period: { from: "2026-11-01" } }), "period must have from and to dates"],
    ["an unknown mode", fileText({ mode: "upsert" }), 'mode must be "replace" or "merge".'],
    ["no mode", fileText({ mode: undefined }), 'mode must be "replace" or "merge".'],
    ["assignments not a list", fileText({ assignments: {} }), "assignments must be a list."],
    ["nothing to import", fileText({ assignments: [], absences: [] }), "The file has no assignments and no absences."],
  ])("refuses %s", (_name, text, want) => {
    expect(parseRotaImportFile(text, "SRE_SAAS").error).toContain(want);
  });
});

describe("rotaImportTurns", () => {
  const file = (assignments: unknown[]) =>
    JSON.parse(fileText({ period: { from: "2026-11-01", to: "2026-11-30" }, assignments })) as Parameters<typeof rotaImportTurns>[0];

  it("gives a turn per day of each entry, inside the period, less the days the preview skipped", () => {
    const turns = rotaImportTurns(
      file([
        { email: "a@x.com", teamKey: "apollo", shiftCode: "SRE_TZ3", tier: "L1", from: "2026-10-30", to: "2026-11-03" },
        { email: "b@x.com", teamKey: "apollo", shiftCode: "SRE_WE_DAY", tier: "L2", from: "2026-11-29", to: "2026-12-02" },
      ]),
      undefined,
      [{ index: 0, dates: ["2026-11-01"] }],
    );
    expect(turns.map((t) => `${t.userId} ${t.rotaDate} ${t.tier}`)).toEqual([
      "a@x.com 2026-11-02 L1",
      "a@x.com 2026-11-03 L1",
      "b@x.com 2026-11-29 L2",
      "b@x.com 2026-11-30 L2",
    ]);
  });

  it("takes the tier from the window when the entry names none, and skips an entry it cannot read", () => {
    const catalogue = { shifts: [{ code: "SRE_TZ1_L1", tier: "L1" }], teams: [] } as unknown as ScheduleCatalogue;
    const turns = rotaImportTurns(
      file([
        { email: "a@x.com", teamKey: "apollo", shiftCode: "SRE_TZ1_L1", from: "2026-11-02", to: "2026-11-02" },
        { email: "b@x.com", teamKey: "apollo", from: "2026-11-02", to: "2026-11-02" },
        null,
      ]),
      catalogue,
    );
    expect(turns).toEqual([
      { userId: "a@x.com", name: "a@x.com", teamKey: "apollo", shiftCode: "SRE_TZ1_L1", tier: "L1", rotaDate: "2026-11-02" },
    ]);
  });
});

/** A catalogue serving the given weekend windows (plus the weekday ones), as the server does: active windows only. */
function servingCatalogue(...weekend: string[]): ScheduleCatalogue {
  return {
    zones: [],
    absenceKinds: [],
    teams: [{ key: "apollo", name: "Apollo", members: [] }],
    shifts: ["SRE_TZ1_L1", "SRE_TZ1", "SRE_TZ3", ...weekend].map((code) => ({ code })),
  } as unknown as ScheduleCatalogue;
}
const DAY_NIGHT = servingCatalogue("SRE_WE_DAY", "SRE_WE_NIGHT");
const TZ_WEEKEND = servingCatalogue("SRE_WE_TZ1");

describe("alignRotaImportWeekends", () => {
  const file = (assignments: unknown[]) =>
    JSON.parse(fileText({ assignments })) as Parameters<typeof alignRotaImportWeekends>[0];
  const codes = (a: ReturnType<typeof alignRotaImportWeekends>) =>
    (a.file.assignments as { shiftCode: string; from: string; to: string }[]).map((x) => `${x.shiftCode} ${x.from}..${x.to}`);

  it("puts an old-shape weekend on Day/Night once the roster serves it, splitting TZ3 at the weekend", () => {
    const a = alignRotaImportWeekends(
      file([
        { email: "a@x.com", teamKey: "apollo", shiftCode: "SRE_WE_TZ1", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
        { email: "b@x.com", teamKey: "apollo", shiftCode: "SRE_WE_TZ2", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
        { email: "c@x.com", teamKey: "apollo", shiftCode: "SRE_TZ3", tier: "L2", from: "2026-11-02", to: "2026-11-08" },
        { email: "d@x.com", teamKey: "apollo", shiftCode: "SRE_TZ1_L1", from: "2026-11-02", to: "2026-11-06" },
      ]),
      DAY_NIGHT,
    );
    expect(codes(a)).toEqual([
      "SRE_WE_DAY 2026-11-07..2026-11-08",
      "SRE_WE_NIGHT 2026-11-07..2026-11-08",
      "SRE_TZ3 2026-11-02..2026-11-06",
      "SRE_WE_NIGHT 2026-11-07..2026-11-08",
      "SRE_TZ1_L1 2026-11-02..2026-11-06",
    ]);
    expect(a.origin).toEqual([0, 1, 2, 2, 3]);
    expect(a.rewrites.map((r) => `${r.index} ${r.shiftCode}>${r.sentAs}`)).toEqual([
      "0 SRE_WE_TZ1>SRE_WE_DAY",
      "1 SRE_WE_TZ2>SRE_WE_NIGHT",
      "2 SRE_TZ3>SRE_WE_NIGHT",
    ]);
    expect((a.file.assignments as { tier?: string }[])[3].tier).toBe("L2");
  });

  it("puts a Day/Night weekend on TZ1+2 / TZ3 while the roster still serves those", () => {
    const a = alignRotaImportWeekends(
      file([
        { email: "a@x.com", teamKey: "apollo", shiftCode: "SRE_WE_DAY", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
        { email: "b@x.com", teamKey: "apollo", shiftCode: "SRE_WE_NIGHT", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
        { email: "c@x.com", teamKey: "apollo", shiftCode: "SRE_WE_TZ2", tier: "L1", from: "2026-11-14", to: "2026-11-15" },
        { email: "e@x.com", teamKey: "apollo", shiftCode: "SRE_TZ3", tier: "L1", from: "2026-11-02", to: "2026-11-08" },
      ]),
      TZ_WEEKEND,
    );
    expect(codes(a)).toEqual([
      "SRE_WE_TZ1 2026-11-07..2026-11-08",
      "SRE_TZ3 2026-11-07..2026-11-08",
      "SRE_TZ3 2026-11-14..2026-11-15",
      "SRE_TZ3 2026-11-02..2026-11-08",
    ]);
    expect(a.origin).toEqual([0, 1, 2, 3]);
    expect(a.rewrites).toHaveLength(3);
  });

  it("sends the file as it is when nothing needs moving, or the catalogue serves no SaaS weekend", () => {
    const f = file([
      { email: "a@x.com", teamKey: "apollo", shiftCode: "SRE_WE_DAY", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
    ]);
    expect(alignRotaImportWeekends(f, DAY_NIGHT).file).toBe(f);
    expect(alignRotaImportWeekends(f, undefined).file).toBe(f);
    expect(alignRotaImportWeekends(f, servingCatalogue()).file).toBe(f);
  });

  it("names the file's own entries in the server's messages and skipped days", () => {
    const origin = [0, 1, 2, 2, 3];
    expect(toFileIndices("assignments[4]: nobody has the email x; assignments[3]: clash", origin)).toBe(
      "assignments[3]: nobody has the email x; assignments[2]: clash",
    );
    expect(
      skippedByFileEntry([{ index: 3, dates: ["2026-11-08"] }, { index: 2, dates: ["2026-11-02"] }], origin),
    ).toEqual([{ index: 2, dates: ["2026-11-02", "2026-11-08"] }]);
  });
});

describe("rotaImportOffered", () => {
  const rotas = [
    { code: "SRE_SAAS", family: "SRE" },
    { code: "SME_MOESIF", family: "SME" },
  ];
  const teams = [
    { key: "apollo", rotaCode: "SRE_SAAS" },
    { key: "moesif", rotaCode: "SME_MOESIF" },
    { key: "castor", rotaCode: null },
  ];

  it("offers it on an SRE rota to a reader who may edit one of its teams", () => {
    expect(rotaImportOffered("SRE_SAAS", rotas, teams, ["Apollo"])).toBe(true);
  });

  it.each([
    ["no rota in scope", undefined, ["apollo"]],
    ["a reader who edits none of its teams", "SRE_SAAS", ["castor"]],
    ["a rota of another family", "SME_MOESIF", ["moesif"]],
    ["a rota the catalogue does not know", "SRE_PAAS", ["apollo"]],
  ])("does not offer it for %s", (_name, rota, editable) => {
    expect(rotaImportOffered(rota, rotas, teams, editable)).toBe(false);
  });
});

describe("ImportRotaDialog", () => {
  beforeEach(() => {
    postMock.mockReset();
  });

  it("previews the chosen file straight away, and writes it only on Save", async () => {
    let answerPreview: (r: ImportRotaResult) => void = () => {};
    postMock
      .mockReturnValueOnce(new Promise<ImportRotaResult>((res) => (answerPreview = res)))
      .mockResolvedValueOnce(result({ dryRun: false }));
    renderDialog();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Preview" })).not.toBeInTheDocument();

    chooseFile(fileText({ mode: "replace" }));
    expect(await screen.findByText(/4 assignments and 1 absence/)).toBeInTheDocument();
    expect(screen.getByText(/Replace removes every assignment/)).toBeInTheDocument();
    // The dry run went out on its own; Save waits for its answer.
    await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
    expect(postMock).toHaveBeenLastCalledWith("/team-schedule/rotas/SRE_SAAS/import?dryRun=true", expect.anything());
    expect(screen.getByText(/Previewing the file/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    answerPreview(result());
    expect(await screen.findByText(/Preview: 17 days on the rota/)).toBeInTheDocument();
    expect(screen.getByText(/Nothing has been written yet/)).toBeInTheDocument();
    expect(screen.getByText(/3 earlier assignments replaced, 1 absence/)).toBeInTheDocument();
    expect(screen.getByText("assignments[0]: 2026-11-07, 2026-11-08")).toBeInTheDocument();
    expect(postMock).toHaveBeenLastCalledWith(
      "/team-schedule/rotas/SRE_SAAS/import?dryRun=true",
      expect.objectContaining({ rotaCode: "SRE_SAAS", mode: "replace" }),
    );

    expect(postMock).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/SRE_SAAS imported: 17 days on the rota/)).toBeInTheDocument();
    expect(postMock).toHaveBeenLastCalledWith("/team-schedule/rotas/SRE_SAAS/import?dryRun=false", expect.anything());
    expect(screen.getByRole("button", { name: "Done" })).toBeInTheDocument();
  });

  it("says a merge keeps the roster, the template's own mode", async () => {
    expect(ROTA_IMPORT_TEMPLATE.mode).toBe("merge");
    renderDialog();
    chooseFile(fileText());
    expect(await screen.findByText(/Merge keeps what is on the roster/)).toBeInTheDocument();
  });

  it("counts the leave a replace cuts", async () => {
    postMock.mockResolvedValueOnce(result({ leaveWrittenOver: 2 }));
    renderDialog();
    chooseFile(fileText({ mode: "replace" }));
    await screen.findByText(/4 assignments/);
    expect(await screen.findByText(/2 earlier leave spans cut/)).toBeInTheDocument();
  });

  it("names whose leave a replace would cut, before anything is written", async () => {
    postMock.mockResolvedValueOnce(
      result({
        leaveWrittenOver: 2,
        leaveCuts: [
          { index: 0, name: "Ann Perera", email: "ann@example.com", teamKey: "apollo", kindCode: "ANNUAL_LEAVE",
            kindLabel: "Annual/Casual leave", startsOn: "2026-11-02", endsOn: "2026-11-13", cutFrom: "2026-11-02",
            cutTo: "2026-11-06", action: "shortened" },
          { index: 1, name: "Ben Silva", email: "ben@example.com", teamKey: "artemis", kindCode: "LIEU_LEAVE",
            kindLabel: "Lieu leave", startsOn: "2026-11-04", endsOn: "2026-11-04", cutFrom: "2026-11-04",
            cutTo: "2026-11-04", action: "removed" },
        ],
      }),
    );
    renderDialog();
    chooseFile(fileText({ mode: "replace" }));
    await screen.findByText(/4 assignments/);
    expect(await screen.findByText(/Time away this would cut: these people are on the rota on those days/)).toBeInTheDocument();
    expect(screen.queryByText(/paged/)).not.toBeInTheDocument();
    expect(
      screen.getByText("Ann Perera (apollo): Annual/Casual leave 2026-11-02 to 2026-11-13 shortened by 2026-11-02 to 2026-11-06"),
    ).toBeInTheDocument();
    expect(screen.getByText("Ben Silva (artemis): Lieu leave 2026-11-04 removed")).toBeInTheDocument();
    expect(screen.getByText(/Nothing has been written yet/)).toBeInTheDocument();
  });

  it("lets every leave cut be reviewed before importing", async () => {
    const cuts = Array.from({ length: 25 }, (_, i) => ({
      index: i, name: `Person ${i}`, email: `p${i}@example.com`, teamKey: "apollo", kindCode: "ANNUAL_LEAVE",
      kindLabel: "Annual/Casual leave", startsOn: "2026-11-02", endsOn: "2026-11-02", cutFrom: "2026-11-02",
      cutTo: "2026-11-02", action: "removed" as const,
    }));
    postMock.mockResolvedValueOnce(result({ leaveWrittenOver: 25, leaveCuts: cuts }));
    renderDialog();
    chooseFile(fileText({ mode: "replace" }));
    await screen.findByText(/4 assignments/);
    await screen.findByText(/Person 0 \(apollo\)/);
    expect(screen.queryByText(/Person 24 \(apollo\)/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show all 25" }));
    expect(screen.getByText(/Person 24 \(apollo\)/)).toBeInTheDocument();
  });

  it("shows the server's refusal, which names the entry at fault", async () => {
    postMock.mockRejectedValueOnce(
      new Error("the rota file has problems: assignments[0]: nobody on the team schedule has the email user1@example.com"),
    );
    renderDialog();
    chooseFile(fileText());
    await screen.findByText(/4 assignments/);
    expect(await screen.findByText(/assignments\[0\]: nobody on the team schedule/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    postMock.mockResolvedValueOnce(result());
    fireEvent.click(screen.getByRole("button", { name: "Preview again" }));
    expect(await screen.findByText(/Preview: 17 days/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    expect(postMock).toHaveBeenLastCalledWith("/team-schedule/rotas/SRE_SAAS/import?dryRun=true", expect.anything());
  });

  it("refuses a file for another rota before anything is sent", async () => {
    renderDialog("SRE_IAAS");
    chooseFile(fileText());
    expect(await screen.findByText(/This file is for SRE_SAAS, but the roster shows SRE_IAAS/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(postMock).not.toHaveBeenCalled();
  });

  it("starts over when another file is chosen, and previews that one", async () => {
    postMock.mockResolvedValueOnce(result()).mockResolvedValueOnce(result({ applied: 9 }));
    renderDialog();
    chooseFile(fileText());
    await screen.findByText(/Preview: 17 days/);

    chooseFile(fileText({ period: { from: "2026-11-01", to: "2026-11-15" } }), "other.json");
    expect(await screen.findByText(/Preview: 9 days/)).toBeInTheDocument();
    expect(screen.queryByText(/Preview: 17 days/)).not.toBeInTheDocument();
    expect(screen.getByText("other.json")).toBeInTheDocument();
    expect(postMock).toHaveBeenCalledTimes(2);
    expect(postMock.mock.calls.every(([url]) => String(url).endsWith("dryRun=true"))).toBe(true);
  });

  it("drops a slow read of an earlier file once another file is chosen", async () => {
    const texts: Record<string, string> = {
      "first.json": fileText({ mode: "replace" }),
      "second.json": fileText({ mode: "merge" }),
    };
    const reads: { reader: { result: unknown; onload: null | (() => void) }; text: string }[] = [];
    class SlowReader {
      result: unknown = null;
      onload: null | (() => void) = null;
      onerror: null | (() => void) = null;
      readAsText(f: File) {
        reads.push({ reader: this, text: texts[f.name] });
      }
    }
    vi.stubGlobal("FileReader", SlowReader);
    try {
      postMock.mockResolvedValue(result({ applied: 9 }));
      renderDialog();
      chooseFile(texts["first.json"], "first.json");
      chooseFile(texts["second.json"], "second.json");
      await waitFor(() => expect(reads).toHaveLength(2));
      const finish = (i: number) => {
        reads[i].reader.result = reads[i].text;
        reads[i].reader.onload?.();
      };
      finish(1);
      expect(await screen.findByText(/Preview: 9 days/)).toBeInTheDocument();
      finish(0); // the first file's read lands last
      await new Promise((r) => setTimeout(r, 0));

      expect(screen.getByText("second.json")).toBeInTheDocument();
      expect(screen.queryByText(/Replace removes every assignment/)).not.toBeInTheDocument();
      expect(postMock).toHaveBeenCalledTimes(1);
      fireEvent.click(screen.getByRole("button", { name: "Save" }));
      await waitFor(() => expect(postMock).toHaveBeenCalledTimes(2));
      expect(postMock).toHaveBeenLastCalledWith(
        "/team-schedule/rotas/SRE_SAAS/import?dryRun=false",
        expect.objectContaining({ mode: "merge" }),
      );
    } finally {
      vi.unstubAllGlobals();
      postMock.mockReset();
    }
  });

  it("sends an old-shape weekend on Day/Night once the roster serves it, says so, and saves the same", async () => {
    postMock.mockResolvedValueOnce(result({ skippedDays: [] })).mockResolvedValueOnce(result({ dryRun: false }));
    renderDialog("SRE_SAAS", vi.fn(), DAY_NIGHT);
    chooseFile(
      fileText({
        assignments: [
          { email: "ben@example.com", teamKey: "apollo", shiftCode: "SRE_WE_TZ1", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
          { email: "cal@example.com", teamKey: "apollo", shiftCode: "SRE_WE_TZ2", tier: "L1", from: "2026-11-07", to: "2026-11-08" },
        ],
      }),
    );
    expect(await screen.findByText(/2 weekend spans put on the weekend windows the roster uses now/)).toBeInTheDocument();
    expect(screen.getByText("assignments[0]: SRE_WE_TZ1 as SRE_WE_DAY, 2026-11-07 to 2026-11-08")).toBeInTheDocument();
    const table = await screen.findByRole("table", { name: "Who works when" });
    expect(table).toHaveTextContent("Day: L1 ben@example.com");
    expect(table).toHaveTextContent("Night: L1 cal@example.com");

    const sentCodes = () =>
      (postMock.mock.lastCall?.[1] as { assignments: { shiftCode: string }[] }).assignments.map((a) => a.shiftCode);
    expect(sentCodes()).toEqual(["SRE_WE_DAY", "SRE_WE_NIGHT"]);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText(/SRE_SAAS imported/);
    expect(postMock).toHaveBeenLastCalledWith("/team-schedule/rotas/SRE_SAAS/import?dryRun=false", expect.anything());
    expect(sentCodes()).toEqual(["SRE_WE_DAY", "SRE_WE_NIGHT"]);
  });

  it("names the file's own entry when the server refuses a split one", async () => {
    postMock.mockRejectedValueOnce(new Error("the rota file has problems: assignments[1]: tier L2 of TZ3 is taken"));
    renderDialog("SRE_SAAS", vi.fn(), DAY_NIGHT);
    chooseFile(
      fileText({
        assignments: [
          { email: "c@example.com", teamKey: "apollo", shiftCode: "SRE_TZ3", tier: "L2", from: "2026-11-02", to: "2026-11-08" },
        ],
      }),
    );
    expect(await screen.findByText(/assignments\[0\]: tier L2 of TZ3 is taken/)).toBeInTheDocument();
  });

  it("shows an IaaS rota's Day and Night turns too", async () => {
    postMock.mockResolvedValueOnce(result({ rotaCode: "SRE_IAAS", skippedDays: [] }));
    renderDialog("SRE_IAAS");
    chooseFile(
      fileText({
        rotaCode: "SRE_IAAS",
        assignments: [
          { email: "dee@example.com", teamKey: "iaas", shiftCode: "SRE_IAAS_DAY", tier: "L1", from: "2026-11-03", to: "2026-11-03" },
          { email: "eve@example.com", teamKey: "iaas", shiftCode: "SRE_IAAS_NIGHT", tier: "L1", from: "2026-11-03", to: "2026-11-03" },
        ],
      }),
    );
    const table = await screen.findByRole("table", { name: "Who works when" });
    expect(table).toHaveTextContent("Day: L1 dee@example.com");
    expect(table).toHaveTextContent("Night: L1 eve@example.com");
  });

  it("shows who works each day before Save, a Day/Night weekend by its windows", async () => {
    const catalogue = {
      zones: [],
      shifts: [{ code: "SRE_TZ1_L1", tier: "L1" }],
      absenceKinds: [],
      teams: [{ key: "apollo", name: "Apollo", members: [{ email: "Ann@example.com", name: "Ann Perera" }] }],
    } as unknown as ScheduleCatalogue;
    postMock.mockResolvedValueOnce(result({ skippedDays: [] }));
    renderDialog("SRE_SAAS", vi.fn(), catalogue);
    chooseFile(
      fileText({
        assignments: [
          { email: "ann@example.com", teamKey: "apollo", shiftCode: "SRE_TZ1_L1", from: "2026-11-02", to: "2026-11-02" },
          { email: "ben@example.com", teamKey: "apollo", shiftCode: "SRE_WE_DAY", tier: "L1", from: "2026-11-07", to: "2026-11-07" },
          { email: "cal@example.com", teamKey: "apollo", shiftCode: "SRE_WE_NIGHT", tier: "L1", from: "2026-11-07", to: "2026-11-07" },
        ],
      }),
    );
    const table = await screen.findByRole("table", { name: "Who works when" });
    expect(table).toHaveTextContent("Apollo");
    expect(table).toHaveTextContent("L1 Ann Perera");
    expect(table).toHaveTextContent("Day: L1 ben@example.com");
    expect(table).toHaveTextContent("Night: L1 cal@example.com");
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
  });

  it("closes on Cancel", () => {
    const { onClose } = renderDialog();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalled();
  });
});

describe("buildRotaImportTemplate", () => {
  const shift = (code: string, zoneCode: string, over: Record<string, unknown> = {}) => ({
    id: code, code, shortCode: code, label: code, family: "SRE", zoneCode, dayScope: "WEEKDAY", startMinute: 360,
    endMinute: 810, authoringTimeZone: "Asia/Colombo", isOnCall: false, isEscalation: false, isRotation: false,
    crossesMidnight: false, colourToken: "L1", sortOrder: 0, ...over,
  });
  const kind = (code: string, over: Record<string, unknown> = {}) => ({
    id: code, code, shortCode: code, label: code, bucket: "LEAVE", colourToken: "AL", sortOrder: 0, ...over,
  });
  const catalogue = {
    zones: [{ id: "z1", code: "TZ1", label: "TZ1", sortOrder: 1, rotaCode: "SRE_SAAS" }, { id: "z9", code: "IAAS_D", label: "IaaS", sortOrder: 9, rotaCode: "SRE_IAAS" }],
    rotas: [{ code: "SRE_SAAS", label: "SaaS", family: "SRE", rotates: "IRREGULAR", sortOrder: 1 }],
    teams: [{ key: "apollo", name: "Apollo", family: "SRE", sortOrder: 1, rotaCode: "SRE_SAAS" }, { key: "saas-night-cover", name: "NC", family: "SRE", sortOrder: 2, rotaCode: "SRE_SAAS" }],
    shifts: [
      shift("SRE_TZ1_REGULAR", "TZ1", { sortOrder: 1 }),
      shift("SRE_TZ1_L1", "TZ1", { isEscalation: true, isRotation: true, tier: "L1", sortOrder: 2 }),
      shift("SRE_TZ1", "TZ1", { isEscalation: true, isRotation: true, sortOrder: 3 }),
      shift("SRE_WE_TZ1", "TZ1", { isEscalation: true, isRotation: true, dayScope: "WEEKEND", sortOrder: 4 }),
      shift("SRE_IAAS_DAY", "IAAS_D", { isEscalation: true, isRotation: true }),
      shift("CRE_REGULAR", "TZ1", { family: "CRE" }),
    ],
    absenceKinds: [
      kind("ANNUAL_LEAVE", { sortOrder: 1 }),
      kind("CUSTOMER_ONSITE", { bucket: "ALLOCATION", family: "SRE", sortOrder: 2 }),
      kind("SRE_NIGHT_COVER", { bucket: "ALLOCATION", family: "SRE", movesToTeamKey: "saas-night-cover", sortOrder: 3 }),
      kind("MIGRATION", { bucket: "ALLOCATION", family: "CRE" }),
      kind("SICK_LEAVE", { retired: true }),
    ],
  } as unknown as ScheduleCatalogue;

  type Template = {
    mode: string;
    period: { from: string; to: string };
    assignments: { shiftCode: string; tier?: string; teamKey: string; from: string; to: string }[];
    absences: { kindCode: string; teamKey: string; allocatedTo?: string }[];
  };
  const template = buildRotaImportTemplate("SRE_SAAS", catalogue, new Date(Date.UTC(2026, 9, 23))) as Template;

  it("covers next month, in merge mode", () => {
    expect(template.period).toEqual({ from: "2026-11-01", to: "2026-11-30" });
    expect(template.mode).toBe("merge");
  });

  it("puts assignments on the rota's own teams, never a team a move sends people to", () => {
    expect(template.assignments.every((a) => a.teamKey === "apollo")).toBe(true);
  });

  it("names every window of the rota's zones, each open tier separately, and no other rota's or family's", () => {
    expect(template.assignments.map((a) => `${a.shiftCode}${a.tier ? ":" + a.tier : ""}`)).toEqual([
      "SRE_TZ1_REGULAR", "SRE_TZ1_L1", "SRE_TZ1:L1", "SRE_TZ1:L2", "SRE_TZ1:L3",
      "SRE_WE_TZ1:L1", "SRE_WE_TZ1:L2", "SRE_WE_TZ1:L3",
    ]);
  });

  it("never gives one tier of a zone to two entries on a day, a weekend window on a weekend", () => {
    const slot = (a: Template["assignments"][number]) =>
      a.shiftCode === "SRE_TZ1_L1" ? "TZ1:L1" : a.tier ? `TZ1:${a.tier}` : `${a.shiftCode}:${a.from}`;
    const held = template.assignments.map((a) => `${slot(a)}@${a.from}`);
    expect(new Set(held).size).toBe(held.length);
    for (const a of template.assignments.filter((x) => x.shiftCode === "SRE_WE_TZ1")) {
      expect([0, 6]).toContain(new Date(a.from + "T00:00:00Z").getUTCDay());
    }
  });

  it("names every kind of time away offered on the family, and none retired or of another family", () => {
    expect(template.absences.map((a) => a.kindCode)).toEqual(["ANNUAL_LEAVE", "CUSTOMER_ONSITE", "SRE_NIGHT_COVER"]);
    expect(template.absences.find((a) => a.kindCode === "CUSTOMER_ONSITE")?.allocatedTo).toBe("Example Customer");
    expect(template.absences.every((a) => a.teamKey === "apollo")).toBe(true);
  });

  it("parses as a file for its rota", () => {
    expect(parseRotaImportFile(JSON.stringify(template), "SRE_SAAS").error).toBeUndefined();
  });

  it("falls back to the fixed example without a catalogue", () => {
    expect(buildRotaImportTemplate("SRE_SAAS", undefined)).toBe(ROTA_IMPORT_TEMPLATE);
  });

  it("keeps tier slots apart on a rota with more windows than days", () => {
    const many = {
      ...catalogue,
      shifts: Array.from({ length: 12 }, (_, i) =>
        shift(`SRE_TZ1_X${i}`, "TZ1", { isEscalation: true, isRotation: true, dayScope: "ANY", sortOrder: i }),
      ),
    } as unknown as ScheduleCatalogue;
    const t = buildRotaImportTemplate("SRE_SAAS", many, new Date(Date.UTC(2026, 9, 23))) as Template;
    expect(t.assignments).toHaveLength(36);
    const held = t.assignments.map((a) => `${a.tier}@${a.from}`);
    expect(new Set(held).size).toBe(held.length);
  });

  it("keeps a weekend window on a weekend once the month's weekends are taken for its slot", () => {
    const weekends = {
      ...catalogue,
      shifts: Array.from({ length: 4 }, (_, i) =>
        shift(`SRE_WE_X${i}`, "TZ1", { isEscalation: true, isRotation: true, dayScope: "WEEKEND", sortOrder: i }),
      ),
    } as unknown as ScheduleCatalogue;
    // February 2027 has eight weekend days; four windows at three tiers ask for twelve.
    const t = buildRotaImportTemplate("SRE_SAAS", weekends, new Date(Date.UTC(2027, 0, 15))) as Template;
    expect(t.assignments).toHaveLength(12);
    for (const a of t.assignments) {
      expect([0, 6]).toContain(new Date(a.from + "T00:00:00Z").getUTCDay());
    }
  });
});

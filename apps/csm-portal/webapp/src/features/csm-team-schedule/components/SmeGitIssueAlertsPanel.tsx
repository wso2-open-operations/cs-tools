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

import { useId, useMemo, useState, type ChangeEvent, type JSX } from "react";
import type { UseMutationResult } from "@tanstack/react-query";
import { useSearchInternalUsersByName } from "@api/useSearchUsersByName";
import {
  useDeleteSmeLead,
  useGetSmeGitIssueAlerts,
  usePutSmeLead,
  usePutSmeSettings,
  type SmeSettingsChange,
} from "../api/useSmeGitIssueAlerts";
import {
  callTimes,
  leadsFor,
  type SmeGitIssueChannel,
  type SmeGitIssueSettings,
  type SmeGitIssueTeam,
} from "../utils/smeGitIssueAlerts";
import ScheduleSkeleton from "./ScheduleSkeleton";

type View = "chain" | "settings";

/** The five editable settings; the saved row's audit fields are not part of a draft. */
type SettingsDraft = Pick<
  SmeGitIssueSettings,
  "enabled" | "channel" | "initialWaitMinutes" | "intervalMinutes" | "rounds"
>;

/**
 * Unsaved Settings edits. `base` is the saved `updatedOn` the edits started
 * from: the save sends it back so a save made by someone else in between is
 * refused instead of overwritten. Kept in the panel so the edits survive a
 * switch to "Who gets alerts" and back.
 */
interface SettingsEdit {
  values: SettingsDraft;
  base: string | undefined;
}

function sameDraft(a: SettingsDraft, b: SettingsDraft): boolean {
  return (
    a.enabled === b.enabled &&
    a.channel === b.channel &&
    a.initialWaitMinutes === b.initialWaitMinutes &&
    a.intervalMinutes === b.intervalMinutes &&
    a.rounds === b.rounds
  );
}

function isConflict(err: unknown): boolean {
  return (err as { status?: number } | null)?.status === 409;
}

/**
 * The Alert Settings SME tab: who is called when a P0 Git issue is opened in a
 * product team's repository, from a case or directly on GitHub (each team's
 * SME leads), and the settings of
 * those calls. Only P0 calls, and what stops the calls, are fixed rules, not
 * settings. The entity service decides who may change what.
 */
export default function SmeGitIssueAlertsPanel(): JSX.Element {
  const [view, setView] = useState<View>("chain");
  const q = useGetSmeGitIssueAlerts();
  // Held here, not in the Settings view, so a save in flight is still known
  // after switching to "Who gets alerts" and back.
  const put = usePutSmeSettings();
  const [edit, setEdit] = useState<SettingsEdit | null>(null);
  // A Reload in flight, kept here (like the save) so a view switch can't lose
  // it: the settings form stays locked until it ends.
  const [reloading, setReloading] = useState(false);
  const reload = async (): Promise<boolean> => {
    setReloading(true);
    try {
      return (await q.refetch()).isSuccess;
    } finally {
      setReloading(false);
    }
  };
  // Once the saved settings equal the edits (a save landed), the edits are no
  // longer edits: the draft follows the saved row again, with a fresh base.
  if (edit && q.data && sameDraft(edit.values, q.data.settings)) setEdit(null);

  return (
    <>
      <div className="cp-tabs sme-subtabs">
        <div className="cp-subtabs" role="tablist" aria-label="Show">
          {(
            [
              ["chain", "Who gets alerts"],
              ["settings", "Settings"],
            ] as const
          ).map(([v, label]) => (
            <button
              key={v}
              type="button"
              role="tab"
              aria-selected={view === v}
              className={view === v ? "on" : undefined}
              onClick={() => setView(v)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      {q.isLoading ? (
        <ScheduleSkeleton variant="list" label="Loading the SME alert chain…" rows={3} />
      ) : !q.data ? (
        <div className="offnone">Could not load the SME alert chain. {q.error?.message}</div>
      ) : (
        <>
          {q.isError && !q.isFetching ? (
            <div className="sme-err" role="alert">
              Could not refresh the SME alert chain; what is shown may be out of date. {q.error?.message}{" "}
              <button type="button" className="btn ghost sm" onClick={() => void q.refetch()}>
                Try again
              </button>
            </div>
          ) : null}
          {view === "chain" ? (
            <WhoGetsAlerts teams={q.data.teams} settings={q.data.settings} canEdit={q.data.canEdit} />
          ) : (
            <SmeSettings
              settings={q.data.settings}
              canEdit={q.data.canEdit}
              edit={edit}
              onEdit={setEdit}
              put={put}
              reloading={reloading}
              onReload={reload}
            />
          )}
        </>
      )}
    </>
  );
}

function timesLabel(times: number[]): string {
  if (times.length === 0) return "never";
  if (times.length === 1) return `${times[0]} min`;
  return `${times.slice(0, -1).join(", ")} and ${times[times.length - 1]} min`;
}

interface Gap {
  severity: "error" | "warning";
  message: string;
}

function gapsOf(teams: SmeGitIssueTeam[]): Gap[] {
  const out: Gap[] = [];
  for (const t of teams) {
    const uncovered = t.products.filter((p) => leadsFor(t, p).how === "none");
    if (t.products.length === 0) {
      out.push({ severity: "warning", message: `${t.name}: no product is mapped to ${t.repository}.` });
    } else if (uncovered.length > 0) {
      out.push({ severity: "error", message: `${t.name}: no SME lead for ${uncovered.join(", ")}.` });
    }
    for (const l of t.leads.filter((x) => !x.hasPhone)) {
      out.push({ severity: "warning", message: `${t.name} lead ${l.name} has no phone number to call.` });
    }
  }
  return out;
}

function WhoGetsAlerts({
  teams,
  settings,
  canEdit,
}: {
  teams: SmeGitIssueTeam[];
  settings: SmeGitIssueSettings;
  canEdit: boolean;
}): JSX.Element {
  const [teamKey, setTeamKey] = useState("");
  const shown = teamKey ? teams.filter((t) => t.key === teamKey) : teams;
  const gaps = useMemo(() => gapsOf(teams), [teams]);
  const filterId = useId();

  return (
    <section className="cp-chain" aria-labelledby="sme-h-p0">
      <h2 id="sme-h-p0">SME P0 Git issue alert chain</h2>
      <div className="sme-callout">
        <p>
          <b>When it calls:</b> a <b>P0</b> Git issue is filed from a case, or opened on GitHub with the P0 label (or
          given it later) in a team&apos;s repository. The issue&apos;s repository picks the team; the product of an
          issue filed from a case picks the lead.
        </p>
        <p>
          <b>Who is called:</b> the leads set for that product; else the team&apos;s “All products” leads; else
          nobody.
        </p>
        <p>
          <b>When:</b> at {timesLabel(callTimes(settings))} after the issue is filed or labelled P0, then it ends. Calls stop once
          the issue has an assignee and a comment from someone other than the issue&apos;s author, or the issue is
          closed. This needs the service&apos;s GitHub check to be set up; without it, every round is called.
        </p>
        {!settings.enabled ? (
          <p className="sme-off">Calls for P0 Git issues are switched off in Settings.</p>
        ) : null}
      </div>

      <section className={`cp-ready ${gaps.length === 0 ? "ok" : "gap"}`} aria-label="SME P0 alert readiness">
        <p className="cp-ready-head">
          <b>SME P0 chain</b> — {gaps.length === 0 ? "✓ every product has a lead" : `⚠ ${gaps.length} gap${gaps.length === 1 ? "" : "s"}`}
        </p>
        {gaps.length > 0 ? (
          <ul className="cp-gaps" aria-label="SME P0 gaps">
            {gaps.map((g, i) => (
              <li key={i} className={`cp-gap ${g.severity}`}>
                <span className="cp-sev">{g.severity === "error" ? "Error" : "Warning"}</span>
                <span className="cp-msg">{g.message}</span>
                <span className="cp-fix" />
              </li>
            ))}
          </ul>
        ) : null}
      </section>

      {teams.length === 0 ? (
        <div className="offnone">No SME teams are set up for Git issue alerts yet.</div>
      ) : (
        <>
          <div className="sme-toolbar">
            <label htmlFor={filterId}>
              Team{" "}
              <select id={filterId} value={teamKey} onChange={(e) => setTeamKey(e.target.value)}>
                <option value="">All SME teams</option>
                {teams.map((t) => (
                  <option key={t.key} value={t.key}>
                    {t.name}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div className="cp-mx-wrap">
            <table className="cp-mx sme-mx">
              <caption className="cp-vh">SME P0 Git issue alert chain by team</caption>
              <thead>
                <tr>
                  <th scope="col" className="cp-corner">
                    Team
                  </th>
                  {shown.map((t) => {
                    const missing = t.products.filter((p) => leadsFor(t, p).how === "none").length;
                    return (
                      <th key={t.key} scope="col">
                        <span className="cp-tn">{t.name}</span>
                        <span className={`sme-colnote ${missing ? "bad" : "ok"}`}>
                          {missing ? `⚠ ${missing} product${missing === 1 ? "" : "s"} with no lead` : "✓ every product has a lead"}
                        </span>
                      </th>
                    );
                  })}
                </tr>
              </thead>
              <tbody>
                <tr>
                  <th scope="row">
                    SME leads
                    <small>All products, or named products</small>
                  </th>
                  {shown.map((t) => (
                    <td key={t.key}>
                      <LeadsCell team={t} canEdit={canEdit} />
                    </td>
                  ))}
                </tr>
                <tr>
                  <th scope="row">
                    Who is called
                    <small>Per product</small>
                  </th>
                  {shown.map((t) => (
                    <td key={t.key}>
                      <ul className="sme-who">
                        {t.products.map((p) => {
                          const r = leadsFor(t, p);
                          return (
                            <li key={p}>
                              <span className="sme-prod">{p} →</span>{" "}
                              {r.leads.length ? (
                                <>
                                  <b>{r.leads.map((l) => l.name).join(", ")}</b>{" "}
                                  <span className="cp-note">({r.how === "product" ? "product lead" : "all products"})</span>
                                </>
                              ) : (
                                <span className="sme-none">nobody: no lead</span>
                              )}
                            </li>
                          );
                        })}
                      </ul>
                    </td>
                  ))}
                </tr>
                <tr>
                  <th scope="row">
                    Repository and products
                    <small>A Git issue in this repository calls this team</small>
                  </th>
                  {shown.map((t) => (
                    <td key={t.key}>
                      <div className="sme-repo">{t.repository}</div>
                      <div className="sme-chips">
                        {t.products.map((p) => (
                          <span key={p} className="sme-chip">
                            {p}
                          </span>
                        ))}
                      </div>
                    </td>
                  ))}
                </tr>
              </tbody>
            </table>
          </div>
          <p className="cp-from">
            SME leads are set here, as CRE Team leads are on the CRE tab. Their phone numbers come from their profiles.
          </p>
        </>
      )}
    </section>
  );
}

function LeadsCell({ team, canEdit }: { team: SmeGitIssueTeam; canEdit: boolean }): JSX.Element {
  const [adding, setAdding] = useState(false);
  const remove = useDeleteSmeLead();

  return (
    <div className="sme-leads">
      {team.leads.length === 0 ? <div className="cp-note">No SME leads yet</div> : null}
      <ul aria-label={`${team.name} SME leads`}>
        {team.leads.map((l) => (
          <li key={l.userId}>
            <span className={`sme-dot ${l.hasPhone ? "ok" : "no"}`} title={l.hasPhone ? "Has a phone number" : "No phone number"} />
            <span className="cp-lname">{l.name || l.email}</span>
            {l.products.length === 0 ? (
              <span className="sme-scope all">All products</span>
            ) : (
              l.products.map((p) => (
                <span key={p} className="sme-scope">
                  {p}
                </span>
              ))
            )}
            {canEdit ? (
              <button
                type="button"
                className="cp-x"
                aria-label={`Remove ${l.name || l.email} as an SME lead`}
                disabled={remove.isPending}
                onClick={() => remove.mutate({ teamKey: team.key, userId: l.userId })}
              >
                ×
              </button>
            ) : null}
          </li>
        ))}
      </ul>
      {remove.error ? <div className="sme-err" role="alert">{remove.error.message}</div> : null}
      {canEdit ? (
        adding ? (
          <AddLeadForm team={team} onDone={() => setAdding(false)} />
        ) : (
          <button type="button" className="btn sm sme-add" onClick={() => setAdding(true)}>
            + Add SME lead
          </button>
        )
      ) : null}
    </div>
  );
}

function AddLeadForm({ team, onDone }: { team: SmeGitIssueTeam; onDone: () => void }): JSX.Element {
  const [query, setQuery] = useState("");
  const [picked, setPicked] = useState<{ id: string; name: string } | null>(null);
  const [allProducts, setAllProducts] = useState(true);
  const [products, setProducts] = useState<string[]>([]);
  const search = useSearchInternalUsersByName(query, !picked && query.trim().length >= 2);
  const put = usePutSmeLead();
  const base = useId();
  const taken = new Set(team.leads.map((l) => l.userId));
  const needsProduct = !allProducts && products.length === 0;
  const found = (search.data ?? []).filter((u) => u.id && !taken.has(u.id)).slice(0, 8);

  const save = () => {
    if (!picked || needsProduct) return;
    put.mutate(
      { teamKey: team.key, userId: picked.id, products: allProducts ? [] : products },
      { onSuccess: onDone },
    );
  };

  return (
    <div className="sme-addform" role="group" aria-label={`Add a ${team.name} SME lead`}>
      {picked ? (
        <div className="sme-picked">
          <b>{picked.name}</b>{" "}
          <button type="button" className="btn ghost sm" onClick={() => setPicked(null)}>
            Change
          </button>
        </div>
      ) : (
        <>
          <label htmlFor={`${base}-q`}>Person</label>
          <input
            id={`${base}-q`}
            type="search"
            placeholder="Search by name or email"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            autoComplete="off"
          />
          {query.trim().length >= 2 ? (
            <ul className="sme-results" aria-label="People found">
              {search.isLoading ? <li className="cp-note">Searching…</li> : null}
              {search.isError && !search.isFetching ? (
                <li className="sme-err" role="alert">
                  Could not search for people. {search.error?.message}{" "}
                  <button type="button" className="btn ghost sm" onClick={() => void search.refetch()}>
                    Retry
                  </button>
                </li>
              ) : null}
              {found.map((u) => {
                  const name = [u.firstName, u.lastName].filter(Boolean).join(" ") || u.email || "";
                  return (
                    <li key={u.id}>
                      <button type="button" className="sme-result" onClick={() => setPicked({ id: u.id as string, name })}>
                        <span>{name}</span>
                        <span className="cp-note">{u.email}</span>
                      </button>
                    </li>
                  );
                })}
              {search.data && found.length === 0 ? (
                <li className="cp-note">
                  {search.data.length === 0 ? "Nobody found" : "Nobody found who is not already a lead"}
                </li>
              ) : null}
            </ul>
          ) : null}
        </>
      )}
      <fieldset className="sme-scopefield">
        <legend>Called for</legend>
        <label>
          <input type="radio" name={`${base}-scope`} checked={allProducts} onChange={() => setAllProducts(true)} /> All
          products
        </label>
        <label>
          <input type="radio" name={`${base}-scope`} checked={!allProducts} onChange={() => setAllProducts(false)} /> Only
          these products:
        </label>
        <div className="sme-prodpick">
          {team.products.map((p) => (
            <label key={p}>
              <input
                type="checkbox"
                disabled={allProducts}
                checked={!allProducts && products.includes(p)}
                onChange={(e) =>
                  setProducts((cur) => (e.target.checked ? [...cur, p] : cur.filter((x) => x !== p)))
                }
              />{" "}
              {p}
            </label>
          ))}
        </div>
      </fieldset>
      {put.error ? <div className="sme-err" role="alert">{put.error.message}</div> : null}
      <div className="sme-acts">
        <button type="button" className="btn sm primary" disabled={!picked || needsProduct || put.isPending} onClick={save}>
          {put.isPending ? "Adding…" : "Add lead"}
        </button>
        <button type="button" className="btn sm" onClick={onDone}>
          Cancel
        </button>
      </div>
    </div>
  );
}

const CHANNELS: { value: SmeGitIssueChannel; label: string }[] = [
  // "both" places the calls; csm-notification-service sends no Chat card yet.
  { value: "both", label: "Call (Chat card not sent yet)" },
  { value: "call", label: "Call only" },
  { value: "log", label: "Log only (calls nobody)" },
];

function SmeSettings({
  settings,
  canEdit,
  edit,
  onEdit,
  put,
  reloading,
  onReload,
}: {
  settings: SmeGitIssueSettings;
  canEdit: boolean;
  edit: SettingsEdit | null;
  onEdit: (e: SettingsEdit | null) => void;
  put: UseMutationResult<SmeGitIssueSettings, Error, SmeSettingsChange>;
  /** A Reload is in flight: the form is locked until it ends. */
  reloading: boolean;
  /** Resolves true when the refetch succeeded. */
  onReload: () => Promise<boolean>;
}): JSX.Element {
  // No edits: the draft is the saved row, so it follows every refresh. Edits
  // are kept (never replaced) when the saved row changes underneath them.
  const draft: SettingsDraft = edit?.values ?? settings;
  const base = useId();
  // Locked while a save or a Reload is in flight: an edit made then would be
  // dropped when it finishes.
  const saving = put.isPending || reloading;
  const conflict = isConflict(put.error);
  const dirty = !sameDraft(draft, settings);
  const invalid =
    !(Number.isInteger(draft.initialWaitMinutes) && draft.initialWaitMinutes >= 0 && draft.initialWaitMinutes <= 60) ? "The first call must be a whole number of minutes, 0 to 60, after the issue is created."
    : !(Number.isInteger(draft.intervalMinutes) && draft.intervalMinutes >= 1 && draft.intervalMinutes <= 30) ? "The gap between calls must be a whole number of minutes, 1 to 30."
    : !(Number.isInteger(draft.rounds) && draft.rounds >= 1 && draft.rounds <= 10) ? "The number of calls must be 1 to 10."
    : "";
  const times = invalid ? [] : callTimes(draft);
  // The saved row the draft is based on. Edits keep their own, even when the
  // row has since changed (that is what the server's 409 is for).
  const basedOn = edit ? edit.base : settings.updatedOn;
  const change = (patch: Partial<SettingsDraft>) => {
    // A refused save's message goes away once the user edits; a conflict stays
    // until Reload, since the edits are still based on the old row.
    if (put.error && !conflict) put.reset();
    onEdit({ values: { ...draft, ...patch }, base: basedOn });
  };
  const num = (k: "initialWaitMinutes" | "intervalMinutes" | "rounds") => (e: ChangeEvent<HTMLInputElement>) =>
    change({ [k]: e.target.value === "" ? Number.NaN : Number(e.target.value) });
  // The draft and the conflict stay until the refreshed row has arrived.
  const reload = async () => {
    if (!(await onReload())) return;
    put.reset();
    onEdit(null);
  };

  return (
    <section className="cp-chain sme-settings" aria-label="SME Git issue alert settings">
      {!canEdit ? (
        <p className="cp-from">Only an SME rota admin, the CS head or a portal admin can change these.</p>
      ) : null}
      <div className="sme-row">
        <div className="sme-k">
          Which Git issues call<small>Fixed rule</small>
        </div>
        <div>
          <div>
            <b>P0</b> Immediate → call the SME leads <span className="sme-lock">Fixed</span>
          </div>
          <div className="cp-note">
            Filed from a case, or opened on GitHub with the P0 label (or given it later) in the team&apos;s repository. P1, P2
            and P3 call nobody; an issue filed from a case is still recorded on the case.
          </div>
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">
          Timing<small>Counted from when the issue is created</small>
        </div>
        <div>
          <div className="sme-timing">
            <label htmlFor={`${base}-first`}>
              First call after
              <span>
                <input id={`${base}-first`} type="number" min={0} max={60} disabled={!canEdit || saving} value={Number.isNaN(draft.initialWaitMinutes) ? "" : draft.initialWaitMinutes} onChange={num("initialWaitMinutes")} /> min
              </span>
              <small>0 to 60</small>
            </label>
            <label htmlFor={`${base}-gap`}>
              Call again every
              <span>
                <input id={`${base}-gap`} type="number" min={1} max={30} disabled={!canEdit || saving} value={Number.isNaN(draft.intervalMinutes) ? "" : draft.intervalMinutes} onChange={num("intervalMinutes")} /> min
              </span>
              <small>1 to 30</small>
            </label>
            <label htmlFor={`${base}-rounds`}>
              Number of calls
              <span>
                <input id={`${base}-rounds`} type="number" min={1} max={10} disabled={!canEdit || saving} value={Number.isNaN(draft.rounds) ? "" : draft.rounds} onChange={num("rounds")} />
              </span>
              <small>1 to 10</small>
            </label>
          </div>
          {invalid ? (
            <div className="sme-err" role="alert">
              {invalid}
            </div>
          ) : (
            <ol className="sme-timeline" aria-label="Call timeline">
              <li>T=0 · issue created</li>
              {times.map((m, i) => (
                <li key={i} className="call">
                  T={m} min · call {i + 1}
                </li>
              ))}
              <li>then it ends</li>
            </ol>
          )}
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">How people are told</div>
        <div className="sme-radios">
          {CHANNELS.map((c) => (
            <label key={c.value}>
              <input
                type="radio"
                name={`${base}-ch`}
                disabled={!canEdit || saving}
                checked={draft.channel === c.value}
                onChange={() => change({ channel: c.value })}
              />{" "}
              {c.label}
            </label>
          ))}
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">
          What stops the calls<small>Fixed rule</small>
        </div>
        <div>
          The issue has an assignee <b>and</b> a comment from someone other than the issue&apos;s author (bots never
          count), or the issue is closed. GitHub is checked every minute. This needs the service&apos;s GitHub check to be set
          up; without it, every round is called.
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">On the case</div>
        <div>
          A work note when calls are scheduled, and a summary when they end: who was called each time, and who took the
          issue or that nobody did. Internal only. An issue opened on GitHub with no case is recorded in the service log
          only.
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">Calls for P0 Git issues</div>
        <div className="sme-radios">
          <label>
            <input type="radio" name={`${base}-en`} disabled={!canEdit || saving} checked={draft.enabled} onChange={() => change({ enabled: true })} /> On
          </label>
          <label>
            <input type="radio" name={`${base}-en`} disabled={!canEdit || saving} checked={!draft.enabled} onChange={() => change({ enabled: false })} /> Off
          </label>
        </div>
      </div>
      {canEdit ? (
        <div className="sme-submit">
          <p>
            {put.error ? (
              <span className="sme-err" role="alert">
                {put.error.message}
                {conflict ? (
                  <>
                    {" "}
                    <button type="button" className="btn ghost sm" disabled={saving} onClick={() => void reload()}>
                      {reloading ? "Reloading…" : "Reload"}
                    </button>
                  </>
                ) : null}
              </span>
            ) : put.isSuccess && !dirty ? (
              "Saved."
            ) : dirty ? (
              "You have changes that are not saved yet."
            ) : settings.updatedBy ? (
              `Last changed by ${settings.updatedBy}.`
            ) : null}
          </p>
          <button type="button" className="btn sm" disabled={!dirty || saving} onClick={() => { put.reset(); onEdit(null); }}>
            Discard
          </button>
          <button
            type="button"
            className="btn sm primary"
            disabled={!dirty || !!invalid || saving}
            onClick={() =>
              put.mutate({
                enabled: draft.enabled,
                channel: draft.channel,
                initialWaitMinutes: draft.initialWaitMinutes,
                intervalMinutes: draft.intervalMinutes,
                rounds: draft.rounds,
                ...(basedOn ? { expectedUpdatedOn: basedOn } : {}),
              })
            }
          >
            {put.isPending ? "Saving…" : "Save"}
          </button>
        </div>
      ) : null}
    </section>
  );
}

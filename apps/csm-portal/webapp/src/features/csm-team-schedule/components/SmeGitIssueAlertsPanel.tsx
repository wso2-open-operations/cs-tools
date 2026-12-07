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

import { useId, useState, type ChangeEvent, type JSX } from "react";
import type { UseMutationResult } from "@tanstack/react-query";
import { useGetSmeGitIssueAlerts, usePutSmeSettings, type SmeSettingsChange } from "../api/useSmeGitIssueAlerts";
import {
  levelTimes,
  offPrioritiesText,
  OPTIONAL_SME_PRIORITIES,
  smePriorities,
  type SmeGitIssueChannel,
  type SmeGitIssuePriority,
  type SmeGitIssueSettings,
} from "../utils/smeGitIssueAlerts";
import ScheduleSkeleton from "./ScheduleSkeleton";
import SmeGitIssueChatRooms from "./SmeGitIssueChatRooms";

/** The editable settings; the saved row's audit fields and the fixed `rounds` are not part of a draft. */
type SettingsDraft = Pick<SmeGitIssueSettings, "enabled" | "channel" | "initialWaitMinutes" | "intervalMinutes" | "priorities">;

/**
 * Unsaved Settings edits. `base` is the saved `updatedOn` the edits started
 * from: the save sends it back so a save made by someone else in between is
 * refused instead of overwritten. Kept above the family switch so the edits
 * survive a switch to CRE or SRE and back.
 */
export interface SettingsEdit {
  values: SettingsDraft;
  base: string | undefined;
}

function sameDraft(a: SettingsDraft, b: SettingsDraft): boolean {
  return (
    a.enabled === b.enabled &&
    a.channel === b.channel &&
    a.initialWaitMinutes === b.initialWaitMinutes &&
    a.intervalMinutes === b.intervalMinutes &&
    smePriorities(a.priorities).join() === smePriorities(b.priorities).join()
  );
}

function isConflict(err: unknown): boolean {
  return (err as { status?: number } | null)?.status === 409;
}

/** The SME settings draft with its save and Reload in flight. */
export interface SmeSettingsState {
  put: UseMutationResult<SmeGitIssueSettings, Error, SmeSettingsChange>;
  edit: SettingsEdit | null;
  setEdit: (e: SettingsEdit | null) => void;
  reloading: boolean;
  reload: () => Promise<boolean>;
}

/**
 * The SME settings draft, the settings save and a Reload in flight. Call it
 * ABOVE whatever mounts the panel conditionally (the family tabs), and pass
 * the result as the panel's `settingsState`, so an unsaved edit and a pending
 * save survive a switch to CRE or SRE and back.
 */
// A hook, not a component: it must be shared with CasePagingTab, which holds it above the family switch.
// eslint-disable-next-line react-refresh/only-export-components
export function useSmeSettingsState(enabled = true): SmeSettingsState {
  const q = useGetSmeGitIssueAlerts(enabled);
  const put = usePutSmeSettings();
  const [edit, setEdit] = useState<SettingsEdit | null>(null);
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
  return { put, edit, setEdit, reloading, reload };
}

/**
 * The Alert Settings SME tab: the settings of the calls made when a P0 Git
 * issue is opened in an SME team's repository, from a case or directly on
 * GitHub. Who is called comes from each team's SME roster (L1-L3, the Roster
 * tab) and its leads; the teams and their people are kept on the Rota Settings
 * tab. Each team's Chat room for the "both" channel is saved here too.
 * P0 always calls and P1-P3 only when switched on here; the three
 * levels and what stops the calls are fixed rules, not settings. The entity service decides who may change what.
 */
export default function SmeGitIssueAlertsPanel({
  settingsState,
}: {
  /** The draft and save kept above the family switch; kept here when absent. */
  settingsState?: SmeSettingsState;
}): JSX.Element {
  const q = useGetSmeGitIssueAlerts();
  const own = useSmeSettingsState();
  const { put, edit, setEdit, reloading, reload } = settingsState ?? own;

  if (q.isLoading) return <ScheduleSkeleton variant="list" label="Loading the SME alert settings…" rows={3} />;
  if (!q.data) return <div className="offnone">Could not load the SME alert settings. {q.error?.message}</div>;
  return (
    <>
      {q.isError && !q.isFetching ? (
        <div className="sme-err" role="alert">
          Could not refresh the SME alert settings; what is shown may be out of date. {q.error?.message}{" "}
          <button type="button" className="btn ghost sm" onClick={() => void q.refetch()}>
            Try again
          </button>
        </div>
      ) : null}
      <SmeSettings
        settings={q.data.settings}
        canEdit={q.data.canEdit}
        edit={edit}
        onEdit={setEdit}
        put={put}
        reloading={reloading}
        onReload={reload}
      />
      <SmeGitIssueChatRooms teams={q.data.teams} channel={q.data.settings.channel} />
    </>
  );
}

// "both" places the calls and posts a card at each level in the team's Chat room, saved below (SmeGitIssueChatRooms).
const CHANNELS: { value: SmeGitIssueChannel; label: string }[] = [
  { value: "call", label: "Call" },
  { value: "both", label: "Call and Chat card" },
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
    : "";
  const times = invalid ? [] : levelTimes(draft);
  // The saved row the draft is based on. Edits keep their own, even when the
  // row has since changed (that is what the server's 409 is for).
  const basedOn = edit ? edit.base : settings.updatedOn;
  const change = (patch: Partial<SettingsDraft>) => {
    // A refused save's message goes away once the user edits; a conflict stays
    // until Reload, since the edits are still based on the old row.
    if (put.error && !conflict) put.reset();
    onEdit({ values: { ...draft, ...patch }, base: basedOn });
  };
  const priorities = smePriorities(draft.priorities);
  const offText = offPrioritiesText(priorities);
  const togglePriority = (p: SmeGitIssuePriority, on: boolean) =>
    change({ priorities: smePriorities(on ? [...priorities, p] : priorities.filter((x) => x !== p)) });
  const num = (k: "initialWaitMinutes" | "intervalMinutes") => (e: ChangeEvent<HTMLInputElement>) =>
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
        <div className="sme-k" id={`${base}-en-h`}>Calls for Git issues</div>
        <div>
          <div
            className="sme-radios"
            role="radiogroup"
            aria-labelledby={`${base}-en-h`}
            aria-describedby={`${base}-en-note`}
          >
          <label>
            <input type="radio" name={`${base}-en`} disabled={!canEdit || saving} checked={draft.enabled} onChange={() => change({ enabled: true })} /> On
          </label>
          <label>
            <input type="radio" name={`${base}-en`} disabled={!canEdit || saving} checked={!draft.enabled} onChange={() => change({ enabled: false })} /> Off
          </label>
          </div>
          {/* Log only places no call, so "On" alone must not say the roster is called. */}
          <div className="cp-note" id={`${base}-en-note`} aria-live="polite">
            {!draft.enabled
              ? "Off: new Git issues call nobody. Calls already running go on until they end."
              : draft.channel === "log"
                ? "On, Log only: nobody is called. Each round is only recorded on the case."
                : draft.channel === "both"
                  ? "On: Git issues call the team's SME roster and post a Chat card at each level in the team's Chat room (below)."
                  : "On: Git issues call the team's SME roster."}
          </div>
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">
          Which Git issues call<small>P0 always; the others when switched on</small>
        </div>
        <div>
          <div>
            <b>P0</b> Immediate → call the team&apos;s SME roster <span className="sme-lock">Fixed</span>
          </div>
          <div className="sme-prios" role="group" aria-label="Also call for">
            Also call for:
            {OPTIONAL_SME_PRIORITIES.map((o) => (
              <label key={o.value}>
                <input
                  type="checkbox"
                  disabled={!canEdit || saving}
                  checked={priorities.includes(o.value)}
                  onChange={(e) => togglePriority(o.value, e.target.checked)}
                />{" "}
                {o.value} {o.label}
              </label>
            ))}
          </div>
          <div className="cp-note">
            Filed from a case, or opened on GitHub with its priority label (or given it later) in the team&apos;s repository.
            A priority switched on is called like P0: same timing, roster and stop rule.{" "}
            {offText ? `${offText}; an issue filed from a case is still recorded on the case.` : "An issue filed from a case is always recorded on the case."}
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
                  T={m} min · L{i + 1}
                </li>
              ))}
              <li>then it ends</li>
            </ol>
          )}
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k" id={`${base}-ch-h`}>How people are told</div>
        <div className="sme-radios" role="radiogroup" aria-labelledby={`${base}-ch-h`}>
          {CHANNELS.map((c) => (
            <label key={c.value}>
              <input
                type="radio"
                name={`${base}-ch`}
                disabled={!canEdit || saving}
                checked={draft.channel === c.value}
                onChange={() => {
                  if (draft.channel !== c.value) change({ channel: c.value });
                }}
              />{" "}
              {c.label}
            </label>
          ))}
        </div>
      </div>
      <details className="sme-how">
        <summary>How the calls work</summary>
      <div className="sme-row">
        <div className="sme-k">
          Who is called<small>Fixed rule</small>
        </div>
        <div>
          Whoever holds each level (L1, then L2, then L3) on the team&apos;s SME roster at that time. An empty L1 or L2 is
          skipped. The team&apos;s leads are called instead if nobody is rostered, nobody holds L3, or the roster
          can&apos;t be read. Teams and leads are set on the Rota Settings tab.
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">
          What stops the calls<small>Fixed rule</small>
        </div>
        <div>
          The issue is closed, or it is assigned and set to In Progress on its project board. The case is closed or a
          solution is proposed on it. Checked every minute. Board changes need the organization&apos;s Projects v2
          webhook; without it, close the issue to stop the calls.
        </div>
      </div>
      <div className="sme-row">
        <div className="sme-k">On the case</div>
        <div>
          A work note when the calls start and a summary when they end. Internal only. An issue with no case is only
          logged.
        </div>
      </div>
      </details>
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
                priorities,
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

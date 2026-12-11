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

import { useEffect, useId, useRef, useState, type FormEvent, type JSX, type RefObject } from "react";
import RequiredMark from "@components/RequiredMark";
import { useABTAlertRules, useTestABTAlertRule, type ABTAlertRuleInput } from "../api/useABTAlertRules";
import type {
  ABTAlertKind,
  ABTAlertOption,
  ABTAlertRule,
  ABTAlertSeverity,
  ABTAlertSLALevel,
  ABTAlertTeam,
} from "../types";
import {
  ALL_ABT_TEAMS,
  CASE_KINDS,
  DEFAULT_SLA_LEVELS,
  MAX_SLA_LEVELS,
  MAX_SLA_LEVELS_WORD,
  NO_ABT,
  SECURITY_REPORT_KINDS,
  SEVERITIES,
  SEVERITY_NAMES,
  SLA_LEVEL_CHOICES,
  isSLAKind,
  isSLALevel,
  optionGroups,
  spaceFor,
  spaceRank,
  spaceTeamName,
  takesSeverities,
  theSpace,
  type ABTAlertKindInfo,
} from "../utils/abtAlertRules";
import {
  isABTChange,
  isGoneABTRemoval,
  submitOrder,
  useCaseAlertDrafts,
  type ABTSpaceEdit,
  type DraftChange,
} from "../utils/caseAlertDrafts";
import CaseAlertModal from "./CaseAlertModal";
import CaseAlertSection from "./CaseAlertSection";

const WEBHOOK_PREFIX = "https://chat.googleapis.com/";

/** The ABT picker's value before a new space's ABT is chosen. */
const CHOOSE_ABT = "\u0000choose";

/** The ABT picker's value for "No ABT assigned": cases with no ABT team. */
const NO_ABT_VALUE = "\u0000noabt";

type SpaceDraft = Extract<DraftChange, { kind: "abtSpace" }>;

/** A row of the table: a saved space, with any change waiting for Submit, or
 *  a new space waiting for Submit. */
interface Row {
  key: string;
  team: ABTAlertTeam | null;
  /** The space of cases with no ABT (team null). */
  noAbt: boolean;
  options: ABTAlertOption[];
  saved?: ABTAlertRule;
  draft?: SpaceDraft;
  removing?: DraftChange;
  /** A pending edit of a space that was removed elsewhere since. */
  orphan?: boolean;
  /** A pending edit of a space that was changed elsewhere since: Submit would
   *  be refused (409), so Edit starts again from the space as it is now. */
  stale?: boolean;
  /** Opened from the saved space in place of a stale pending edit. */
  restarted?: boolean;
}

interface Props {
  /** Announces a change just added to the pending changes. */
  onSaved?: (what: string) => void;
  /** Shown on its own, with its own Submit, for an ABT's Team lead who has no
   *  CRE settings view. */
  standalone?: boolean;
}

/**
 * CRE settings' "ABT case alerts": extra Google Chat spaces for one ABT's cases
 * or every ABT's. Edits wait for Submit with CRE's other changes; Send test is
 * immediate. Hidden from anyone entity-service refuses (403), and while it
 * has no such route yet (404).
 */
export default function ABTCaseAlertSpaces({ onSaved: announce, standalone = false }: Props): JSX.Element | null {
  const spaces = useABTAlertRules();
  const drafts = useCaseAlertDrafts();
  const test = useTestABTAlertRule();
  // The button that opened the dialog, so closing it puts focus back there.
  const opener = useRef<HTMLElement | null>(null);
  const [editing, setEditing] = useState<Row | "new" | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const onSaved = (what: string) =>
    announce ? announce(what) : setNotice(`Added to the changes: ${what}. Submit to save them.`);
  // The row whose Remove is being confirmed. When the question closes, focus
  // goes to the row's Undo after a removal, or back to its Remove after Cancel.
  // A row's Undo sends it to the row's Edit (or Remove), or to Add when the
  // row is gone, rather than losing it to the page.
  const [confirming, setConfirming] = useState<string | null>(null);
  const confirmRef = useRef<HTMLButtonElement>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  // Selectors tried in order after the next render; the first enabled one wins.
  const focusAfter = useRef<string[] | null>(null);
  useEffect(() => {
    if (confirming) confirmRef.current?.focus();
  }, [confirming]);
  useEffect(() => {
    if (confirming || !focusAfter.current) return;
    const target = focusAfter.current
      .map((sel) => rootRef.current?.querySelector<HTMLButtonElement>(sel))
      .find((el) => el && !el.disabled);
    focusAfter.current = null;
    target?.focus();
  });

  if (spaces.data === null) return null;
  // On the CRE tab the section is only for whoever may manage the spaces: it
  // shows nothing until the list has loaded (nor after it failed), so other
  // readers never see a loading line, an error or a Submit bar.
  if (standalone && !spaces.data) return null;
  const data = spaces.data;
  const busy = drafts.submitting === "CRE";

  // A space's ABT by key. One a sync has since taken off the ABT list keeps
  // its key: falling back to none would read, and save, as "All ABT teams".
  const teamOf = (key: string, known?: ABTAlertTeam | null): ABTAlertTeam | null =>
    key === ""
      ? null
      : (data?.abtTeams.find((t) => t.key === key) ?? (known?.key === key ? known : { key, name: key }));

  const rows: Row[] = [];
  for (const rule of data?.rules ?? []) {
    const draft = drafts.changes.find((c): c is SpaceDraft => c.kind === "abtSpace" && c.ruleId === rule.id);
    const removing = drafts.changes.find((c) => c.kind === "deleteABTSpace" && c.ruleId === rule.id);
    // A pending change of scope holds noAbt or a teamKey; without either the
    // space keeps the scope it was saved with.
    const noAbt = draft?.input.noAbt ?? (draft?.input.teamKey === undefined && !!rule.noAbt);
    const teamKey = draft?.input.teamKey ?? rule.team?.key ?? "";
    rows.push({
      key: rule.id,
      team: noAbt ? null : teamOf(teamKey, rule.team),
      noAbt,
      options: draft?.input.options ?? rule.options,
      saved: rule,
      draft,
      removing,
      stale: !!draft?.input.expectedUpdatedOn && draft.input.expectedUpdatedOn !== rule.updatedOn,
    });
  }
  // A pending edit of a space someone else removed since: shown, so it can be
  // undone, rather than failing the Submit out of sight.
  for (const c of drafts.changes) {
    if (c.kind !== "abtSpace" || !c.ruleId || !data || data.rules.some((r) => r.id === c.ruleId)) continue;
    // A change holds only the fields changed, so the row shows the space as it
    // was left in the dialog.
    rows.push({
      key: `orphan-${c.id}`,
      team: c.shown ? c.shown.team : c.input.noAbt ? null : teamOf(c.input.teamKey ?? ""),
      noAbt: c.shown ? !!c.shown.noAbt : !!c.input.noAbt,
      options: c.shown?.options ?? c.input.options ?? [],
      draft: c,
      orphan: true,
    });
  }
  for (const c of drafts.changes) {
    if (c.kind !== "abtSpace" || c.ruleId) continue;
    rows.push({
      key: c.draftKey,
      team: c.input.noAbt ? null : teamOf(c.input.teamKey ?? ""),
      noAbt: !!c.input.noAbt,
      options: c.input.options ?? [],
      draft: c,
    });
  }
  // Every ABT's spaces first, then No ABT's, then by ABT, so an ABT's spaces
  // sit together.
  rows.sort(
    (a, b) =>
      spaceRank(a.team, a.noAbt) - spaceRank(b.team, b.noAbt) ||
      (a.team?.name ?? "").localeCompare(b.team?.name ?? ""),
  );

  const sendTest = (rule: ABTAlertRule) => {
    setError(null);
    setNotice(null);
    const space = theSpace(rule.team, !!rule.noAbt);
    test.mutate(rule.id, {
      onSuccess: (r) =>
        r.lastTestStatus === "delivered"
          ? setNotice(`Test card sent to ${space}.`)
          : setError(`Google Chat did not take the test card for ${space}. Check its webhook URL.`),
      onError: (e) => setError(e.message || "Could not send the test card. Try again in a few minutes."),
    });
  };

  const remove = (row: Row) => {
    setConfirming(null);
    if (!row.saved) return;
    // A removed space needs no pending edit: sent first, it could fail and stop
    // the removal. The removal carries it instead, so Undo brings it back.
    let restores: ABTSpaceEdit | undefined;
    if (row.draft) {
      const { family, what, input, ruleId, draftKey, shown } = row.draft;
      restores = { family, what, kind: "abtSpace", input, ruleId, draftKey, shown };
      drafts.drop(row.draft.id);
    }
    const what = `ABT space for ${spaceFor(row.saved.team, !!row.saved.noAbt)} removed`;
    drafts.add({ family: "CRE", what, kind: "deleteABTSpace", ruleId: row.saved.id, restores });
    onSaved(what);
  };

  // Counted in the summary, so a collapsed section still says something waits
  // for Submit. A removal of a space already gone elsewhere is not counted: it
  // has no row, and Submit takes it as done.
  const waiting = drafts.changes.filter(
    (c) => c.family === "CRE" && isABTChange(c) && !isGoneABTRemoval(c, data?.rules),
  ).length;
  const spaceCount = data ? `${data.rules.length} ${data.rules.length === 1 ? "space" : "spaces"}` : "";
  const summary = data
    ? `ABT case alerts · ${spaceCount}${waiting ? ` · ${waiting} not submitted` : ""}`
    : "ABT case alerts";

  return (
    <CaseAlertSection id="CRE.abt" label="ABT case alerts" summary={summary} defaultOpen>
      <div ref={rootRef} className="abt-alerts">
        <div className="abt-head">
          <p className="cas-sub">Extra Google Chat spaces for an ABT&apos;s cases.</p>
          {data && (data.canManageEveryAbt || data.abtTeams.length > 0) ? (
            <button
              type="button"
              className="btn sm primary"
              disabled={busy}
              aria-label="Add chat space for an ABT"
              data-add
              onClick={(e) => {
                opener.current = e.currentTarget;
                setEditing("new");
              }}
            >
              + Add chat space
            </button>
          ) : null}
        </div>
        {spaces.isLoading ? <p className="cas-sub">Loading the ABT case alert spaces…</p> : null}
        {spaces.isError ? (
          <p className="ra-err" role="alert">
            Could not load the ABT case alert spaces. Reload the page to try again.
          </p>
        ) : null}
        {notice ? (
          <Message className="cas-status ok" role="status" text={notice} onClose={() => setNotice(null)} />
        ) : null}
        {error ? <Message className="ra-err" role="alert" text={error} onClose={() => setError(null)} /> : null}
        {data && rows.length === 0 ? (
          <p className="cas-sub cas-empty">
            No spaces yet. Add one to post an ABT&apos;s cases to a Google Chat space.
          </p>
        ) : null}
        {data && rows.length > 0 ? (
          <div className="abt-tbl-wrap">
            <table className="ra-tbl abt-rules" aria-label="ABT case alert spaces">
              <thead>
                <tr>
                  <th>ABT</th>
                  <th>Alerts</th>
                  <th>Google Chat space</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.key} className={row.removing ? "abt-removing" : undefined}>
                    <td className="abt-name">{spaceTeamName(row.team, row.noAbt)}</td>
                    <td className="abt-opts">
                      {optionGroups(row.options).map((g) => (
                        <span key={g}>{g}</span>
                      ))}
                    </td>
                    <td className="abt-space">
                      {row.saved?.hasWebhook ? <code className="cas-hint">{row.saved.webhookHint}</code> : null}
                      {row.saved?.lastTestStatus ? (
                        <div className="cas-sub">
                          Last test:{" "}
                          <span className={`cas-test ${row.saved.lastTestStatus}`}>{row.saved.lastTestStatus}</span>
                          {row.saved.lastTestAt ? ` · ${new Date(row.saved.lastTestAt).toLocaleString()}` : ""}
                        </div>
                      ) : null}
                      {row.draft || row.removing ? (
                        <span className="abt-pending">
                          <span className="cas-chip">
                            {row.orphan
                              ? "This space was removed elsewhere"
                              : row.removing
                                ? "Removed when you Submit"
                                : row.stale
                                  ? "Changed by someone else since; Edit to make your change again"
                                  : row.saved
                                    ? "Change waits for Submit"
                                    : "New, waits for Submit"}
                          </span>
                          <button
                            type="button"
                            className="cas-link"
                            data-undo={row.key}
                            aria-label={`Undo ${(row.removing ?? row.draft)?.what ?? ""}`.trim()}
                            // Not while Submit runs: the change may already be on its way.
                            disabled={busy}
                            onClick={() => {
                              focusAfter.current = [`[data-edit="${row.key}"]`, `[data-remove="${row.key}"]`, "[data-add]"];
                              // drop brings back an edit the removal set aside.
                              if (row.removing) drafts.drop(row.removing.id);
                              if (row.draft) drafts.drop(row.draft.id);
                            }}
                          >
                            Undo
                          </button>
                        </span>
                      ) : null}
                    </td>
                    <td>
                      <div className="abt-acts">
                        {/* A space removed elsewhere has only its Undo. canEdit is true for
                            every space today; the branch keeps a read-only one from showing Edit. */}
                        {row.orphan ? null : row.saved && !row.saved.canEdit ? (
                          <span className="cas-sub">Set by the CRE rota admins</span>
                        ) : confirming === row.key && row.saved ? (
                          <>
                            <span className="cas-sub">Remove? Its alerts stop when you Submit.</span>
                            <button
                              ref={confirmRef}
                              type="button"
                              className="btn sm danger"
                              disabled={busy}
                              onClick={() => {
                                focusAfter.current = [`[data-undo="${row.key}"]`];
                                remove(row);
                              }}
                            >
                              Remove
                            </button>
                            <button
                              type="button"
                              className="btn sm"
                              onClick={() => {
                                focusAfter.current = [`[data-remove="${row.key}"]`];
                                setConfirming(null);
                              }}
                            >
                              Cancel
                            </button>
                          </>
                        ) : (
                          <>
                            <button
                              type="button"
                              className="btn sm"
                              disabled={busy || !!row.removing}
                              aria-label={`Edit ${theSpace(row.team, row.noAbt)}`}
                              data-edit={row.key}
                              onClick={(e) => {
                                opener.current = e.currentTarget;
                                setEditing(row.stale && row.saved ? asSaved(row, row.saved, teamOf) : row);
                              }}
                            >
                              Edit
                            </button>
                            {row.saved ? (
                              <>
                                {/* Visible, not only a tooltip on a disabled button, which
                                    keyboard, screen-reader and touch users never get. */}
                                {row.draft?.input.webhookUrl ? (
                                  <span className="cas-sub" id={`abt-test-hint-${row.key}`}>
                                    Submit the new webhook URL first
                                  </span>
                                ) : null}
                                <button
                                  type="button"
                                  className="btn sm"
                                  disabled={!row.saved.hasWebhook || !!row.draft?.input.webhookUrl || test.isPending}
                                  aria-describedby={row.draft?.input.webhookUrl ? `abt-test-hint-${row.key}` : undefined}
                                  // The name starts with the visible text (WCAG 2.5.3).
                                  aria-label={`${test.isPending && test.variables === row.saved.id ? "Sending test" : "Send test"} to ${theSpace(row.saved.team, !!row.saved.noAbt)}`}
                                  onClick={() => row.saved && sendTest(row.saved)}
                                >
                                  {test.isPending && test.variables === row.saved.id ? "Sending…" : "Send test"}
                                </button>
                                <button
                                  type="button"
                                  className="btn sm"
                                  disabled={busy || !!row.removing}
                                  aria-label={`Remove ${theSpace(row.saved.team, !!row.saved.noAbt)}`}
                                  data-remove={row.key}
                                  onClick={() => setConfirming(row.key)}
                                >
                                  Remove
                                </button>
                              </>
                            ) : null}
                          </>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
        {editing && data ? (
          <SpaceDialog
            row={editing === "new" ? undefined : editing}
            notice={
              editing !== "new" && editing.restarted
                ? "Someone else changed this space after you made your change, so this shows it as it is now. Make your change again."
                : undefined
            }
            abtTeams={data.abtTeams}
            canManageEveryAbt={data.canManageEveryAbt}
            returnFocus={opener}
            onClose={() => setEditing(null)}
            onDone={(input) => {
              const row = editing === "new" ? undefined : editing;
              // A change sends only what differs from the space as it was when
              // the dialog opened (the dialog starts from any pending change, so
              // that is kept), and so never undoes another lead's change to a
              // field left alone. Saving the dialog as the space already is adds
              // no change (and drops a pending one), so it never stamps who
              // changed it.
              const change = row?.saved ? changedFields(input, row.saved) : input;
              // A restarted edit (row.draft cleared) still replaces, or drops,
              // the change it was restarted from.
              const pending = row?.saved
                ? drafts.changes.find((c) => c.kind === "abtSpace" && c.ruleId === row.saved?.id)
                : undefined;
              if (row?.saved && Object.keys(change).length === 0) {
                if (pending) drafts.drop(pending.id);
                return;
              }
              // The space as the edit began: entity-service refuses the change
              // (409) if it was changed since, rather than revert the other
              // lead's change with options sent whole. A change made on top of a
              // pending one keeps that one's baseline.
              if (row?.saved) change.expectedUpdatedOn = row.draft?.input.expectedUpdatedOn ?? row.saved.updatedOn;
              // The row's own team covers one that is no longer an ABT.
              const noAbt = !!input.noAbt;
              const team = noAbt
                ? null
                : (data.abtTeams.find((t) => t.key === input.teamKey) ??
                  (row?.team?.key === input.teamKey ? (row?.team ?? null) : null));
              const name = spaceFor(team, noAbt);
              const what = row?.saved ? `ABT space for ${name} changed` : `ABT space for ${name} added`;
              const draftKey = row?.draft?.draftKey ?? row?.saved?.id ?? nextNewKey(drafts.changes);
              drafts.add({
                family: "CRE",
                what,
                kind: "abtSpace",
                input: change,
                ruleId: row?.saved?.id,
                draftKey,
                shown: { team, noAbt, options: input.options ?? [] },
              });
              setNotice(null);
              setError(null);
              onSaved(what);
            }}
          />
        ) : null}
        {standalone ? (
          <StandaloneSubmit
            rules={data?.rules}
            onResult={(saved, failed) => {
              setNotice(
                saved > 0
                  ? `Saved ${saved} ${saved === 1 ? "change" : "changes"}. ` +
                      "Spaces apply at the alert service's next refresh (every five minutes by default)."
                  : null,
              );
              setError(failed ? `${failed} Nothing after it was saved; it is still in the list.` : null);
            }}
          />
        ) : null}
      </div>
    </CaseAlertSection>
  );
}

/** A standalone section's Submit bar, styled like CRE settings' bar. A Team
 *  lead's only CRE changes are these. */
function StandaloneSubmit({
  rules,
  onResult,
}: {
  rules: readonly ABTAlertRule[] | undefined;
  onResult: (saved: number, error?: string) => void;
}): JSX.Element {
  const drafts = useCaseAlertDrafts();
  // A removal of a space already gone has nothing left to submit: not listed
  // or counted, here or in the section's summary.
  const mine = drafts.changes.filter((c) => c.family === "CRE" && isABTChange(c) && !isGoneABTRemoval(c, rules));
  const submitting = drafts.submitting === "CRE";
  const n = mine.length;
  return (
    <div className="cas-submit" role="region" aria-label="ABT case alert changes to submit">
      {n === 0 ? (
        <p className="cas-sub">No changes to submit.</p>
      ) : (
        <>
          <p className="cas-sub">
            {n} {n === 1 ? "change" : "changes"} not saved yet:
          </p>
          <ul className="cas-pending">
            {mine.map((c) => (
              <li key={c.id}>
                <span>{c.what}</span>
                <button
                  type="button"
                  className="cas-x"
                  aria-label={`Undo: ${c.what}`}
                  disabled={submitting}
                  onClick={() => drafts.drop(c.id)}
                >
                  ×
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
      <div className="cas-submit-acts">
        {n > 0 ? (
          <button type="button" className="btn sm" disabled={submitting} onClick={() => drafts.discard("CRE")}>
            Discard
          </button>
        ) : null}
        <button
          type="button"
          className="btn sm primary"
          disabled={n === 0 || submitting}
          onClick={async () => {
            const all = submitOrder(drafts.changes.filter((c) => c.family === "CRE"));
            const r = await drafts.submit("CRE");
            onResult(all.slice(0, r.saved).filter((c) => !isGoneABTRemoval(c, rules)).length, r.error);
          }}
        >
          {submitting ? "Submitting…" : "Submit ABT changes"}
        </button>
      </div>
    </div>
  );
}

/** The fields of input that differ from saved: the scope (noAbt, or a teamKey,
 *  "" for every ABT; never both), the alerts with their picks (sent whole, as
 *  they replace the saved ones), and a new webhook URL. Empty when input leaves
 *  saved as it is. */
function changedFields(input: ABTAlertRuleInput, saved: ABTAlertRule): ABTAlertRuleInput {
  const change: ABTAlertRuleInput = {};
  if (input.noAbt) {
    if (!saved.noAbt) change.noAbt = true;
  } else if (input.teamKey !== undefined && (saved.noAbt || input.teamKey !== (saved.team?.key ?? ""))) {
    // Any teamKey moves a No ABT space, "" (every ABT) included.
    change.teamKey = input.teamKey;
  }
  if (input.options && !sameOptions(input.options, saved.options)) change.options = input.options;
  if (input.webhookUrl) change.webhookUrl = input.webhookUrl;
  return change;
}

/** Whether two option lists alert the same way. The server reads severities in
 *  any case and order, de-duplicates and sorts SLA levels, and keeps an
 *  explicit list of every severity, which the dialog sends as none (the same
 *  cases): so those forms compare equal, and a saved ["S0"…"S4"] left as it is
 *  is not a change to send. */
function sameOptions(a: ABTAlertOption[], b: ABTAlertOption[]): boolean {
  const key = (o: ABTAlertOption) => {
    const sevs = new Set<string>((o.severities ?? []).map((s) => s.trim().toUpperCase()));
    const severities = SEVERITIES.every((s) => sevs.has(s)) ? "" : [...sevs].sort().join(",");
    const levels = [...new Set(o.slaLevels ?? [])].sort((x, y) => x - y).join(",");
    return `${o.kind}|${severities}|${levels}`;
  };
  const mine = [...new Set(a.map(key))].sort();
  const theirs = [...new Set(b.map(key))].sort();
  return mine.length === theirs.length && mine.every((k, i) => k === theirs[i]);
}

/** A stale row as its space is saved now, with no pending edit: what Edit
 *  opens, so the lead changes the latest space, not their old copy of it. */
function asSaved(
  row: Row,
  saved: ABTAlertRule,
  teamOf: (key: string, known?: ABTAlertTeam | null) => ABTAlertTeam | null,
): Row {
  const noAbt = !!saved.noAbt;
  return {
    ...row,
    team: noAbt ? null : teamOf(saved.team?.key ?? "", saved.team),
    noAbt,
    options: saved.options,
    draft: undefined,
    stale: false,
    restarted: true,
  };
}

/** A key for a new space's draft. Drafts outlive this section (it unmounts when
 *  the SRE tab is open), so the key follows the drafts, not a counter here. */
function nextNewKey(changes: DraftChange[]): string {
  const used = changes.map((c) => (c.kind === "abtSpace" ? /^new-(\d+)$/.exec(c.draftKey)?.[1] : undefined));
  return `new-${Math.max(0, ...used.map(Number).filter(Number.isFinite)) + 1}`;
}

/** A notice or error, shown until dismissed or replaced. */
function Message({
  className,
  role,
  text,
  onClose,
}: {
  className: string;
  role: "status" | "alert";
  text: string;
  onClose: () => void;
}): JSX.Element {
  return (
    <p className={`${className} abt-msg`} role={role}>
      <span>{text}</span>
      <button type="button" className="cas-x" aria-label="Dismiss" onClick={onClose}>
        ×
      </button>
    </p>
  );
}

interface SpaceDialogProps {
  /** The space being edited; none for a new one. */
  row?: Row;
  /** Shown at the top of the dialog. */
  notice?: string;
  abtTeams: ABTAlertTeam[];
  /** Whether "All ABT teams" and "No ABT assigned" are offered. */
  canManageEveryAbt: boolean;
  returnFocus: RefObject<HTMLElement | null>;
  onClose: () => void;
  onDone: (input: ABTAlertRuleInput) => void;
}

/** An alert's picks. They are kept while the alert is off, so switching it
 *  back on restores them. Every severity ticked means every severity. */
interface Picks {
  severities: ABTAlertSeverity[];
  slaLevels: ABTAlertSLALevel[];
}

interface MatrixGroup {
  title: string;
  kinds: ABTAlertKindInfo[];
}

const GROUPS: MatrixGroup[] = [
  { title: "Cases", kinds: CASE_KINDS },
  { title: "Security reports", kinds: SECURITY_REPORT_KINDS },
  { title: "Escalations", kinds: [{ kind: "escalation", label: "Every escalation" }] },
];

const ALL_KINDS: ABTAlertKind[] = GROUPS.flatMap((g) => g.kinds.map((k) => k.kind));

const allPicks = (): Picks => ({ severities: [...SEVERITIES], slaLevels: [...DEFAULT_SLA_LEVELS] });

function initialState(options: ABTAlertOption[] | undefined): {
  on: ABTAlertKind[];
  picks: Record<ABTAlertKind, Picks>;
} {
  const picks = Object.fromEntries(ALL_KINDS.map((k) => [k, allPicks()])) as Record<ABTAlertKind, Picks>;
  if (!options) return { on: ["case_new", "case_wow"], picks };
  for (const o of options) {
    picks[o.kind] = {
      severities: o.severities.length ? o.severities : [...SEVERITIES],
      slaLevels: o.slaLevels.length ? o.slaLevels : [...DEFAULT_SLA_LEVELS],
    };
  }
  return { on: options.map((o) => o.kind), picks };
}

const toggle = <T,>(list: T[], v: T): T[] => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);

/** Adds or edits one space as a pending change. The webhook URL is write-only,
 *  so on a saved space an empty box keeps the saved URL. */
function SpaceDialog({
  row,
  notice,
  abtTeams,
  canManageEveryAbt,
  returnFocus,
  onClose,
  onDone,
}: SpaceDialogProps): JSX.Element {
  const ids = useId();
  const titleId = `${ids}-title`;
  // A new space starts on no ABT: every ABT is a choice, never a default
  // (entity-service refuses a space without one for the same reason).
  const [chosenKey, setTeamKey] = useState<string>(
    row ? (row.noAbt ? NO_ABT_VALUE : (row.team?.key ?? "")) : CHOOSE_ABT,
  );
  // The list can be read again while the dialog is open. A new space's ABT
  // that is no longer offered goes back to "Choose an ABT…": the picker would
  // show another option while Add to changes saved the removed key.
  const offered = (key: string) =>
    key === CHOOSE_ABT ||
    ((key === "" || key === NO_ABT_VALUE) && canManageEveryAbt) ||
    abtTeams.some((t) => t.key === key);
  const teamKey = row || offered(chosenKey) ? chosenKey : CHOOSE_ABT;
  if (teamKey !== chosenKey) setTeamKey(teamKey);
  const [state, setState] = useState(() => initialState(row?.options));
  const [url, setUrl] = useState(row?.draft?.input.webhookUrl ?? "");
  const [error, setError] = useState<string | null>(null);
  // The field an error is about: it is marked invalid and takes focus.
  const [badField, setBadField] = useState<"team" | "url" | ABTAlertKind | null>(null);
  const form = useRef<HTMLFormElement>(null);
  const savedURL = !!row?.saved?.hasWebhook;
  const errorId = `${ids}-error`;

  const fail = (message: string, field: "team" | "url" | ABTAlertKind | null) => {
    setError(message);
    setBadField(field);
    const selector =
      field === "team"
        ? "[data-field=team]"
        : field === "url"
          ? "[data-field=url]"
          : field
            ? `[data-kind="${field}"]`
            : null;
    if (selector) requestAnimationFrame(() => form.current?.querySelector<HTMLElement>(selector)?.focus());
  };
  const invalid = (field: "team" | "url" | ABTAlertKind) =>
    badField === field ? { "aria-invalid": true as const, "aria-errormessage": errorId } : {};
  // The error sits under the field it is about: the ABT picker, the alerts
  // grid or the webhook URL.
  const errorPlace = badField === "team" || badField === "url" ? badField : badField ? "alerts" : "end";
  const errorAt = (place: "team" | "alerts" | "url" | "end") =>
    error && errorPlace === place ? (
      <p className="cp-err" role="alert" id={errorId}>
        {error}
      </p>
    ) : null;

  const switchKind = (kind: ABTAlertKind) => setState((s) => ({ ...s, on: toggle(s.on, kind) }));
  const setPicks = (kind: ABTAlertKind, picks: Picks) =>
    setState((s) => ({ ...s, picks: { ...s.picks, [kind]: picks } }));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    setBadField(null);
    const value = url.trim();
    if (teamKey === CHOOSE_ABT) {
      return fail(`Choose an ABT${canManageEveryAbt ? `, ${ALL_ABT_TEAMS}, or ${NO_ABT}` : ""}.`, "team");
    }
    const options: ABTAlertOption[] = [];
    for (const kind of ALL_KINDS) {
      if (!state.on.includes(kind)) continue;
      const p = state.picks[kind];
      const name = optionName(kind);
      if (takesSeverities(kind) && p.severities.length === 0) {
        return fail(`Pick a severity for ${name}, or switch it off.`, kind);
      }
      if (isSLAKind(kind) && p.slaLevels.length === 0) {
        return fail(`Pick an SLA checkpoint for ${name}, or switch it off.`, kind);
      }
      options.push({
        kind,
        // Every severity is saved as none: the same cases either way (a case
        // of unknown severity passes a filter too), and the summary reads
        // "New" rather than "New S0–S4".
        severities:
          takesSeverities(kind) && p.severities.length < SEVERITIES.length
            ? SEVERITIES.filter((sev) => p.severities.includes(sev))
            : [],
        slaLevels: isSLAKind(kind)
          ? p.slaLevels.filter(isSLALevel).sort((a, b) => a - b)
          : [],
      });
    }
    if (options.length === 0) return fail("Switch on at least one alert.", "case_new");
    if (!savedURL && !value) return fail("Paste the space's Google Chat webhook URL.", "url");
    if (value && !value.startsWith(WEBHOOK_PREFIX)) {
      return fail(
        `That isn't a Google Chat webhook URL. Copy it again from the space: it starts with ${WEBHOOK_PREFIX}`,
        "url",
      );
    }
    // No ABT goes as noAbt alone, never with a teamKey.
    const scope: ABTAlertRuleInput = teamKey === NO_ABT_VALUE ? { noAbt: true } : { teamKey };
    onDone({ ...scope, options, ...(value ? { webhookUrl: value } : {}) });
    onClose();
  };

  return (
    <CaseAlertModal titleId={titleId} returnFocus={returnFocus} onClose={onClose}>
      <form ref={form} className="cas-edit abt-rule-form" noValidate onSubmit={submit}>
        <h3 id={titleId}>{row ? `Edit ${theSpace(row.team, row.noAbt)}` : "Add an ABT chat space"}</h3>
        {notice ? (
          <p className="cas-sub" role="status">
            {notice}
          </p>
        ) : null}
        <label>
          <span>
            ABT
            <RequiredMark />
          </span>
          <span className="abt-select">
            <select data-field="team" {...invalid("team")} value={teamKey} onChange={(e) => setTeamKey(e.target.value)}>
              {row ? null : (
                <option value={CHOOSE_ABT} disabled>
                  Choose an ABT…
                </option>
              )}
              {canManageEveryAbt ? <option value="">{ALL_ABT_TEAMS}</option> : null}
              {/* Kept for a No ABT space even if the reader could not add one. */}
              {canManageEveryAbt || row?.noAbt ? <option value={NO_ABT_VALUE}>{NO_ABT}</option> : null}
              {abtTeams.map((t) => (
                <option key={t.key} value={t.key}>
                  {t.name}
                </option>
              ))}
              {/* A space keeps its team when a sync stops it being an ABT; without
                  this option the picker would show "All ABT teams" instead. */}
              {row?.team && !abtTeams.some((t) => t.key === row.team?.key) && (
                <option value={row.team.key}>{`${row.team.name} (no longer an ABT)`}</option>
              )}
            </select>
          </span>
        </label>
        {errorAt("team")}
        <div className="abt-matrix-wrap">
          <table className="abt-matrix" aria-label="Alerts">
            <thead>
              <tr>
                <th scope="col" rowSpan={2} className="abt-col-alert">
                  Alerts
                  <RequiredMark />
                </th>
                <th scope="colgroup" colSpan={SEVERITIES.length}>
                  Severity
                </th>
              </tr>
              <tr>
                {SEVERITIES.map((sev) => (
                  <th key={sev} scope="col" title={SEVERITY_NAMES[sev]}>
                    {sev}
                  </th>
                ))}
              </tr>
            </thead>
            {GROUPS.map((g) => (
              <tbody key={g.title}>
                <tr className="abt-group">
                  <th scope="colgroup" colSpan={1 + SEVERITIES.length}>
                    {g.title}
                  </th>
                </tr>
                {g.kinds.map((k) => (
                  <MatrixRow
                    key={k.kind}
                    info={k}
                    group={g.title}
                    on={state.on.includes(k.kind)}
                    picks={state.picks[k.kind]}
                    onSwitch={() => switchKind(k.kind)}
                    onPicks={(p) => setPicks(k.kind, p)}
                    ariaInvalid={invalid(k.kind)}
                  />
                ))}
              </tbody>
            ))}
          </table>
        </div>
        {errorAt("alerts")}
        <div className="abt-field">
          <label>
            <span>
              Google Chat webhook URL
              {savedURL ? null : <RequiredMark />}
            </span>
            <input
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={url}
              data-field="url"
              {...invalid("url")}
              aria-describedby={`${ids}-url-help`}
              onChange={(e) => setUrl(e.target.value)}
              placeholder={`${WEBHOOK_PREFIX}v1/spaces/…`}
            />
          </label>
          <p className="cp-help" id={`${ids}-url-help`}>
            {savedURL
              ? `Leave empty to keep the saved URL (${row?.saved?.webhookHint ?? "hidden"}).`
              : "In the space, open Apps & integrations, then Webhooks, and copy the URL. It's hidden once saved."}
          </p>
          {errorAt("url")}
        </div>
        {errorAt("end")}
        <div className="cp-modal-actions">
          <button type="button" className="btn sm" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn sm primary">
            Add to changes
          </button>
        </div>
      </form>
    </CaseAlertModal>
  );
}

/** How an alert is named in a message: "Cases: SLA alerts". */
function optionName(kind: ABTAlertKind): string {
  const g = GROUPS.find((x) => x.kinds.some((k) => k.kind === kind));
  const k = g?.kinds.find((x) => x.kind === kind);
  return g && k && g.title !== "Escalations" ? `${g.title}: ${k.label}` : "Escalations";
}

/** One alert: a switch, then a cell per severity. A cell that does not apply
 *  is blank; an off alert keeps its cells, disabled, so nothing moves when it
 *  is switched. An SLA alert has a second line for its checkpoints
 *  (SLACheckpoints). */
function MatrixRow({
  info,
  group,
  on,
  picks,
  onSwitch,
  onPicks,
  ariaInvalid,
}: {
  info: ABTAlertKindInfo;
  group: string;
  on: boolean;
  picks: Picks;
  onSwitch: () => void;
  onPicks: (p: Picks) => void;
  /** aria-invalid/aria-errormessage when the dialog's error is about this alert. */
  ariaInvalid: { "aria-invalid"?: true; "aria-errormessage"?: string };
}): JSX.Element {
  const name = `${group}: ${info.label}`;
  const blank = (key: string) => <td key={key} aria-hidden="true" />;
  const row = (
    <tr className={on ? undefined : "abt-off"}>
      <td className="abt-col-alert">
        <label className="abt-switch">
          <input
            type="checkbox"
            role="switch"
            aria-label={name}
            data-kind={info.kind}
            {...ariaInvalid}
            checked={on}
            onChange={onSwitch}
          />
          <span>{info.label}</span>
        </label>
      </td>
      {SEVERITIES.map((sev) =>
        takesSeverities(info.kind) ? (
          <td key={sev}>
            <label className="abt-cell" title={SEVERITY_NAMES[sev]}>
              <input
                type="checkbox"
                aria-label={`${name} ${sev}, ${SEVERITY_NAMES[sev]}`}
                disabled={!on}
                checked={picks.severities.includes(sev)}
                onChange={() => onPicks({ ...picks, severities: toggle(picks.severities, sev) })}
              />
            </label>
          </td>
        ) : (
          blank(sev)
        ),
      )}
    </tr>
  );
  if (!isSLAKind(info.kind)) return row;
  return (
    <>
      {row}
      <SLACheckpoints name={name} on={on} picks={picks} onPicks={onPicks} />
    </>
  );
}

/** An SLA alert's checkpoints, one line under it: a chip per level, then a
 *  level picker and an Add button (up to MAX_SLA_LEVELS). Only the button adds
 *  a level, so arrowing through the picker adds nothing; focus stays in the
 *  line as chips come and go. */
function SLACheckpoints({
  name,
  on,
  picks,
  onPicks,
}: {
  name: string;
  on: boolean;
  picks: Picks;
  onPicks: (p: Picks) => void;
}): JSX.Element {
  const line = useRef<HTMLDivElement>(null);
  const [pick, setPick] = useState("");
  const levels = [...picks.slaLevels].sort((a, b) => a - b);
  const full = levels.length >= MAX_SLA_LEVELS;
  const left = SLA_LEVEL_CHOICES.filter((l) => !levels.includes(l));
  // After the chips change, focus the picker, or the last chip's remove
  // button once the picker is gone.
  const focusAfter = () =>
    requestAnimationFrame(() => {
      const box = line.current;
      const chips = box ? Array.from(box.querySelectorAll<HTMLElement>(".abt-chip-x")) : [];
      (box?.querySelector<HTMLElement>(".abt-sla-add select") ?? chips[chips.length - 1])?.focus();
    });
  const add = () => {
    const l = Number(pick);
    if (!isSLALevel(l) || levels.includes(l) || full) return;
    onPicks({ ...picks, slaLevels: [...picks.slaLevels, l] });
    setPick("");
    focusAfter();
  };
  return (
    <tr className={on ? "abt-sla" : "abt-sla abt-off"}>
      <td colSpan={1 + SEVERITIES.length}>
        <div ref={line} className="abt-sla-levels" role="group" aria-label={`${name} checkpoints`}>
          <span className="abt-sla-label">Checkpoints</span>
          {levels.map((l) => (
            <span key={l} className="abt-chip">
              {l === 100 ? "100% (violated)" : `${l}%`}
              <button
                type="button"
                className="abt-chip-x"
                aria-label={`Remove the ${l}% checkpoint from ${name}`}
                disabled={!on}
                onClick={() => {
                  onPicks({ ...picks, slaLevels: picks.slaLevels.filter((x) => x !== l) });
                  focusAfter();
                }}
              >
                ×
              </button>
            </span>
          ))}
          {full ? (
            <span className="abt-sla-max">{MAX_SLA_LEVELS_WORD} max</span>
          ) : (
            <>
              <span className="abt-select abt-sla-add">
                <select
                  aria-label={`New checkpoint for ${name}`}
                  disabled={!on}
                  value={pick}
                  onChange={(e) => setPick(e.target.value)}
                >
                  <option value="">Level…</option>
                  {left.map((l) => (
                    <option key={l} value={l}>
                      {l}%
                    </option>
                  ))}
                </select>
              </span>
              <button
                type="button"
                className="btn sm abt-sla-add-btn"
                aria-label={`Add the checkpoint to ${name}`}
                disabled={!on || !pick}
                onClick={add}
              >
                Add
              </button>
            </>
          )}
        </div>
      </td>
    </tr>
  );
}

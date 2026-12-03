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

import {
  Fragment,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type JSX,
  type KeyboardEvent,
  type MouseEvent,
  type RefObject,
} from "react";
import { useSearchInternalUsersByName } from "@api/useSearchUsersByName";
import {
  useAddSmeMember,
  useDeleteSmeLead,
  useDeleteSmeMember,
  usePatchSmeTeam,
  usePostSmeTeam,
  usePutSmeLead,
} from "../api/useSmeGitIssueAlerts";
import {
  callTimes,
  consequenceText,
  productReach,
  removalConsequences,
  smeGaps,
  smeReadiness,
  suggestTeamKey,
  teamFieldProblem,
  teamGaps,
  type SmeGitIssueLead,
  type SmeGitIssueSettings,
  type SmeGitIssueTeam,
} from "../utils/smeGitIssueAlerts";
import CaseAlertModal from "./CaseAlertModal";

const FIRST_CONTROL = "input:not([disabled]), select:not([disabled]), button:not([disabled])";

/** Moves focus to the first control inside `ref` when the element mounts. */
function useFocusFirst(ref: RefObject<HTMLElement | null>): void {
  useEffect(() => {
    ref.current?.querySelector<HTMLElement>(FIRST_CONTROL)?.focus();
  }, [ref]);
}

function timesLabel(times: number[]): string {
  if (times.length === 0) return "never";
  if (times.length === 1) return `${times[0]} min`;
  return `${times.slice(0, -1).join(", ")} and ${times[times.length - 1]} min`;
}

const plural = (n: number, one: string, many: string): string => `${n} ${n === 1 ? one : many}`;

/**
 * The Alert Settings SME tab's "Who gets alerts" view: the readiness of the
 * P0 Git issue calls, then the teams down the side and the chosen team's
 * repository, who each product calls and its people.
 */
export default function SmeTeamsView({
  teams,
  settings,
  canEdit,
}: {
  teams: SmeGitIssueTeam[];
  settings: SmeGitIssueSettings;
  canEdit: boolean;
}): JSX.Element {
  const [selected, setSelected] = useState<string | null>(null);
  const [addingTeam, setAddingTeam] = useState(false);
  const uid = useId();
  const addRef = useRef<HTMLButtonElement>(null);
  const tabRefs = useRef(new Map<string, HTMLButtonElement>());
  const team = teams.find((t) => t.key === selected) ?? teams[0];
  const gaps = useMemo(() => smeGaps(teams), [teams]);
  const { total, uncallable } = useMemo(() => smeReadiness(teams), [teams]);
  // A lead write that failed after its Add member form was gone (the editor
  // switched teams): reported here, since this view outlives the form.
  const [leadFailed, setLeadFailed] = useState<{ teamKey: string; userId: string; message: string } | null>(null);
  const failedTeam = leadFailed ? teams.find((t) => t.key === leadFailed.teamKey) : undefined;
  const failedPerson = failedTeam?.members.find((m) => m.userId === leadFailed?.userId);

  const onTabKeys = (e: KeyboardEvent<HTMLDivElement>): void => {
    if (!team) return;
    const i = teams.findIndex((t) => t.key === team.key);
    const next =
      e.key === "ArrowDown" || e.key === "ArrowRight"
        ? (i + 1) % teams.length
        : e.key === "ArrowUp" || e.key === "ArrowLeft"
          ? (i - 1 + teams.length) % teams.length
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? teams.length - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    const key = teams[next].key;
    setSelected(key);
    tabRefs.current.get(key)?.focus();
  };

  const addButton = canEdit ? (
    <button ref={addRef} type="button" className="btn sm sme-add" onClick={() => setAddingTeam(true)}>
      + Add SME team
    </button>
  ) : null;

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
        {!settings.enabled ? <p className="sme-off">Calls for P0 Git issues are switched off in Settings.</p> : null}
      </div>

      {team ? (
        <section className={`cp-ready sme-ready ${gaps.length === 0 ? "ok" : "gap"}`} aria-label="SME P0 alert readiness">
          <p className="cp-ready-head">
            <b>SME P0 chain</b> —{" "}
            {total === 0
              ? "No products are mapped to the teams' repositories"
              : uncallable === 0
                ? "✓ every product reaches someone with a phone"
                : `⚠ ${uncallable} of ${total} product${total === 1 ? "" : "s"} would call nobody with a phone`}
          </p>
          {gaps.length > 0 ? (
            <ul className="cp-gaps" aria-label="SME P0 gaps">
              {gaps.map((g) => (
                <li key={g.id} className={`cp-gap ${g.severity}`}>
                  <button type="button" className="sme-gapbtn" onClick={() => setSelected(g.teamKey)}>
                    <span className="cp-sev">{g.severity === "error" ? "Error" : "Warning"}</span>
                    <span className="cp-msg">{g.message}</span>
                  </button>
                </li>
              ))}
            </ul>
          ) : null}
        </section>
      ) : null}

      {leadFailed ? (
        <div className="sme-err" role="alert">
          Added {failedPerson ? failedPerson.name || failedPerson.email : "the person"} to{" "}
          {failedTeam?.name ?? leadFailed.teamKey} as a member, but could not make them a lead. {leadFailed.message}{" "}
          <button type="button" className="btn ghost sm" onClick={() => setLeadFailed(null)}>
            Dismiss
          </button>
        </div>
      ) : null}

      {!team ? (
        <div className="offnone">
          <p>No SME teams yet. A P0 issue in a repository with no team calls nobody.</p>
          {addButton}
        </div>
      ) : (
        <div className="ra-mem">
          <div>
            <div
              className="ra-mem-teams"
              role="tablist"
              aria-label="SME teams"
              aria-orientation="vertical"
              onKeyDown={onTabKeys}
            >
              {teams.map((t) => {
                const n = teamGaps(t).length;
                const on = t.key === team.key;
                return (
                  <button
                    key={t.key}
                    ref={(el) => {
                      if (el) tabRefs.current.set(t.key, el);
                      else tabRefs.current.delete(t.key);
                    }}
                    id={`${uid}-tab-${t.key}`}
                    type="button"
                    role="tab"
                    aria-selected={on}
                    aria-controls={`${uid}-panel`}
                    tabIndex={on ? 0 : -1}
                    className={`sme-tab${on ? " on" : ""}`}
                    onClick={() => setSelected(t.key)}
                  >
                    <span className="ra-mem-tname">{t.name}</span>
                    <span className={`sme-tmeta${n > 0 ? " bad" : ""}`}>
                      {n > 0 ? plural(n, "gap", "gaps") : "OK"} · {plural(t.leads.length, "lead", "leads")}
                    </span>
                  </button>
                );
              })}
            </div>
            {addButton ? <div className="sme-tabadd">{addButton}</div> : null}
          </div>
          <div
            id={`${uid}-panel`}
            className="ra-mem-panel"
            role="tabpanel"
            aria-labelledby={`${uid}-tab-${team.key}`}
          >
            <TeamPanel
              key={team.key}
              team={team}
              canEdit={canEdit}
              onLeadFailedAway={(teamKey, userId, message) => setLeadFailed({ teamKey, userId, message })}
            />
          </div>
        </div>
      )}

      {addingTeam && canEdit ? (
        <AddTeamDialog
          returnFocus={addRef}
          onClose={() => setAddingTeam(false)}
          onCreated={(key) => setSelected(key)}
        />
      ) : null}

      <p className="cp-from">
        Members and leads are set here. A lead is picked from the team&apos;s members; their phone numbers come from
        their profiles.
      </p>
    </section>
  );
}

interface Person {
  userId: string;
  name: string;
  email: string;
  hasPhone: boolean;
  lead: SmeGitIssueLead | undefined;
}

type Inline = { kind: "make" | "edit" | "remove-lead" | "remove-member"; userId: string };

type LeadFailedAway = (teamKey: string, userId: string, message: string) => void;

function TeamPanel({
  team,
  canEdit,
  onLeadFailedAway,
}: {
  team: SmeGitIssueTeam;
  canEdit: boolean;
  onLeadFailedAway: LeadFailedAway;
}): JSX.Element {
  const [inline, setInline] = useState<Inline | null>(null);
  const [adding, setAdding] = useState(false);
  const [editingTeam, setEditingTeam] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const addMemberRef = useRef<HTMLButtonElement>(null);
  const editTeamRef = useRef<HTMLButtonElement>(null);
  const headId = useId();

  const people: Person[] = useMemo(() => {
    const byId = new Map<string, Person>();
    for (const m of team.members) byId.set(m.userId, { ...m, lead: undefined });
    for (const l of team.leads) {
      const p = byId.get(l.userId);
      if (p) p.lead = l;
      else byId.set(l.userId, { userId: l.userId, name: l.name, email: l.email, hasPhone: l.hasPhone, lead: l });
    }
    return [...byId.values()].sort(
      (a, b) => Number(!!b.lead) - Number(!!a.lead) || (a.name || a.email).localeCompare(b.name || b.email),
    );
  }, [team]);

  const open = (kind: Inline["kind"], userId: string, e: MouseEvent<HTMLElement>): void => {
    opener.current = e.currentTarget;
    setInline({ kind, userId });
  };
  const cancelInline = (): void => {
    setInline(null);
    opener.current?.focus();
  };
  const doneInline = (): void => {
    setInline(null);
    headingRef.current?.focus();
  };
  const cols = canEdit ? 5 : 4;
  // Called for an issue whose product is not mapped or not matched.
  const allLeads = team.leads.filter((l) => l.products.length === 0);

  return (
    <>
      <div className="sme-phead">
        <div className="ra-mem-title">
          <h3>{team.name}</h3>
          <span className="sme-repo">{team.repository}</span>
          <div className="sme-chips">
            {team.products.map((p) => (
              <span key={p} className="sme-chip">
                {p}
              </span>
            ))}
          </div>
          <span className="sme-pnote">From the product-to-repository mapping</span>
        </div>
        {canEdit ? (
          <button ref={editTeamRef} type="button" className="btn sm" onClick={() => setEditingTeam(true)}>
            Edit team
          </button>
        ) : null}
      </div>

      <section className="sme-card" aria-labelledby={`${headId}-who`}>
        <h4 id={`${headId}-who`}>Who is called</h4>
        {team.products.length === 0 ? (
          <p className="sme-panelempty">
            No product is mapped to {team.repository}, so a P0 issue there{" "}
            {allLeads.length > 0
              ? `calls the team's all-products leads: ${allLeads.map((l) => l.name || l.email).join(", ")}.`
              : "calls nobody."}
          </p>
        ) : (
          <ul className="sme-wc" aria-label={`Who is called for each ${team.name} product`}>
            {team.products.map((p) => {
              const r = productReach(team, p);
              return (
                <li key={p} className={r.state === "ok" ? undefined : "bad"}>
                  <span className="sme-p">{p}</span>
                  <span aria-hidden="true">→</span>
                  {r.state === "nobody" ? (
                    <span className="sme-bad">Nobody is called</span>
                  ) : (
                    <>
                      {r.state === "nophone" ? <span className="sme-bad">Nobody with a phone is called</span> : null}
                      <span>
                        {r.leads.map((l, i) => (
                          <Fragment key={l.userId}>
                            {i > 0 ? ", " : ""}
                            <b>{l.name || l.email}</b>
                            {!l.hasPhone ? (
                              <>
                                {" "}
                                <span className="sme-ph no">No phone</span>
                              </>
                            ) : null}
                          </Fragment>
                        ))}
                      </span>
                      <span className="sme-src">({r.how === "product" ? "product lead" : "all-products lead"})</span>
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <div className="sme-pbar">
        <h4 id={`${headId}-people`} ref={headingRef} tabIndex={-1} className="sme-people-h">
          People
        </h4>
        {canEdit ? (
          <button
            ref={addMemberRef}
            type="button"
            className="btn sm"
            aria-expanded={adding}
            onClick={() => setAdding((a) => !a)}
          >
            + Add member
          </button>
        ) : null}
      </div>
      {canEdit && adding ? (
        <AddMemberForm
          team={team}
          onLeadFailedAway={onLeadFailedAway}
          onCancel={() => {
            setAdding(false);
            addMemberRef.current?.focus();
          }}
          onDone={() => {
            setAdding(false);
            headingRef.current?.focus();
          }}
        />
      ) : null}

      {people.length === 0 ? (
        <p className="sme-panelempty">No members yet. Add the first member.</p>
      ) : (
        <div className="sme-ptbl-wrap">
          <table className="sme-ptbl" aria-labelledby={`${headId}-people`}>
            <thead>
              <tr>
                <th scope="col" className="sme-who">Person</th>
                <th scope="col">Role</th>
                <th scope="col">Called for</th>
                <th scope="col">Phone</th>
                {canEdit ? <th scope="col">Actions</th> : null}
              </tr>
            </thead>
            <tbody>
              {people.map((m) => {
                const who = m.name || m.email;
                const hintId = `${headId}-hint-${m.userId}`;
                const here = inline?.userId === m.userId ? inline.kind : null;
                return (
                  <Fragment key={m.userId}>
                    <tr>
                      <th scope="row" className="sme-who">
                        {who}
                        {m.name && m.email ? <span className="sme-mail">{m.email}</span> : null}
                      </th>
                      <td>{m.lead ? "Lead" : "Member"}</td>
                      <td>
                        {!m.lead ? (
                          "—"
                        ) : m.lead.products.length === 0 ? (
                          <span className="sme-scope all">All products</span>
                        ) : (
                          <span className="sme-chips">
                            {m.lead.products.map((p) => (
                              <span key={p} className="sme-scope">
                                {p}
                              </span>
                            ))}
                          </span>
                        )}
                      </td>
                      <td>
                        {m.hasPhone ? (
                          <span className="sme-ph ok">
                            <span aria-hidden="true">✓ </span>Phone<span className="cp-vh"> number set</span>
                          </span>
                        ) : (
                          <span className="sme-ph no">No phone</span>
                        )}
                      </td>
                      {canEdit ? (
                        <td>
                          <div className="sme-racts">
                            {m.lead ? (
                              <>
                                <button type="button" className="btn sm ghost" onClick={(e) => open("edit", m.userId, e)}>
                                  Edit products<span className="cp-vh"> for {who}</span>
                                </button>
                                <button
                                  type="button"
                                  className="btn sm ghost"
                                  onClick={(e) => open("remove-lead", m.userId, e)}
                                >
                                  Remove as lead<span className="cp-vh"> {who}</span>
                                </button>
                                <button
                                  type="button"
                                  className="btn sm ghost"
                                  aria-disabled="true"
                                  aria-describedby={hintId}
                                  onClick={(e) => e.preventDefault()}
                                >
                                  Remove from team<span className="cp-vh"> {who}</span>
                                </button>
                                <span id={hintId} className="sme-hint">
                                  Remove as lead first
                                </span>
                              </>
                            ) : (
                              <>
                                <button type="button" className="btn sm ghost" onClick={(e) => open("make", m.userId, e)}>
                                  Make lead<span className="cp-vh"> {who}</span>
                                </button>
                                <button
                                  type="button"
                                  className="btn sm ghost"
                                  onClick={(e) => open("remove-member", m.userId, e)}
                                >
                                  Remove from team<span className="cp-vh"> {who}</span>
                                </button>
                              </>
                            )}
                          </div>
                        </td>
                      ) : null}
                    </tr>
                    {canEdit && (here === "make" || here === "edit") ? (
                      <tr className="sme-sub">
                        <td colSpan={cols}>
                          <LeadEditor
                            team={team}
                            person={m}
                            onCancel={cancelInline}
                            onDone={doneInline}
                          />
                        </td>
                      </tr>
                    ) : null}
                    {canEdit && (here === "remove-lead" || here === "remove-member") ? (
                      <tr className="sme-ask">
                        <td colSpan={cols}>
                          <RemoveConfirm
                            team={team}
                            person={m}
                            asLead={here === "remove-lead"}
                            onCancel={cancelInline}
                            onDone={doneInline}
                          />
                        </td>
                      </tr>
                    ) : null}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {editingTeam && canEdit ? (
        <EditTeamDialog team={team} returnFocus={editTeamRef} onClose={() => setEditingTeam(false)} />
      ) : null}
    </>
  );
}

/** Confirm, on the row, before a removal; says which products would then call nobody. */
function RemoveConfirm({
  team,
  person,
  asLead,
  onCancel,
  onDone,
}: {
  team: SmeGitIssueTeam;
  person: Person;
  asLead: boolean;
  onCancel: () => void;
  onDone: () => void;
}): JSX.Element {
  const ref = useRef<HTMLDivElement>(null);
  useFocusFirst(ref);
  const delLead = useDeleteSmeLead();
  const delMember = useDeleteSmeMember();
  const who = person.name || person.email;
  const err = asLead ? delLead.error : delMember.error;
  const pending = asLead ? delLead.isPending : delMember.isPending;
  const consequence = asLead ? consequenceText(removalConsequences(team, person.userId)) : "";

  const confirm = (): void => {
    const v = { teamKey: team.key, userId: person.userId };
    if (asLead) delLead.mutate(v, { onSuccess: onDone });
    else delMember.mutate(v, { onSuccess: onDone });
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>): void => {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    onCancel();
  };

  return (
    <div ref={ref} role="group" aria-label={`Confirm removing ${who}`} onKeyDown={onKeyDown}>
      <p className="sme-q">
        {asLead ? `Remove ${who} as a lead of ${team.name}?` : `Remove ${who} from ${team.name}?`}
        {consequence ? ` ${consequence}` : ""}
      </p>
      {err ? (
        <p className="sme-err" role="alert">
          {err.message}
        </p>
      ) : null}
      <div className="sme-acts">
        <button type="button" className="btn sm ra-mem-yes" disabled={pending} onClick={confirm}>
          Remove
        </button>
        <button type="button" className="btn sm ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}

/** Radios for "All products" / "Only these products" and, for the latter, the team's products. */
function ScopePicker({
  team,
  all,
  setAll,
  products,
  setProducts,
  disabled = false,
}: {
  team: SmeGitIssueTeam;
  all: boolean;
  setAll: (v: boolean) => void;
  products: string[];
  setProducts: (v: string[]) => void;
  /** Locked while the write that carries these choices is in flight. */
  disabled?: boolean;
}): JSX.Element {
  const base = useId();
  return (
    <fieldset className="sme-scopefield">
      <legend>Called for</legend>
      <label>
        <input type="radio" name={`${base}-scope`} disabled={disabled} checked={all} onChange={() => setAll(true)} /> All products
      </label>
      <label>
        <input type="radio" name={`${base}-scope`} disabled={disabled} checked={!all} onChange={() => setAll(false)} /> Only these
        products
      </label>
      <div className="sme-prodpick">
        {team.products.map((p) => (
          <label key={p}>
            <input
              type="checkbox"
              disabled={all || disabled}
              checked={!all && products.includes(p)}
              onChange={(e) => setProducts(e.target.checked ? [...products, p] : products.filter((x) => x !== p))}
            />{" "}
            {p}
          </label>
        ))}
      </div>
      {!all && products.length === 0 ? <span className="sme-hint">Pick at least one product.</span> : null}
    </fieldset>
  );
}

/** The row editor behind "Make lead" and "Edit products": one PUT of the lead with the chosen products. */
function LeadEditor({
  team,
  person,
  onCancel,
  onDone,
}: {
  team: SmeGitIssueTeam;
  person: Person;
  onCancel: () => void;
  onDone: () => void;
}): JSX.Element {
  const ref = useRef<HTMLDivElement>(null);
  useFocusFirst(ref);
  const put = usePutSmeLead();
  const current = person.lead;
  const [all, setAll] = useState(!current || current.products.length === 0);
  const [products, setProducts] = useState<string[]>(() =>
    current ? team.products.filter((p) => current.products.some((x) => x.toLowerCase() === p.toLowerCase())) : [],
  );
  const who = person.name || person.email;
  const needsProduct = !all && products.length === 0;
  // An ordinary refusal goes away once the user changes what was sent.
  const edited = (): void => {
    if (put.error) put.reset();
  };

  const save = (): void => {
    if (needsProduct || put.isPending) return;
    put.mutate({ teamKey: team.key, userId: person.userId, products: all ? [] : products }, { onSuccess: onDone });
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>): void => {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    onCancel();
  };

  return (
    <div
      ref={ref}
      className="sme-leadopt"
      role="group"
      aria-label={current ? `Edit products for ${who}` : `Make ${who} a lead`}
      onKeyDown={onKeyDown}
    >
      <ScopePicker
        team={team}
        all={all}
        setAll={(v) => {
          edited();
          setAll(v);
        }}
        products={products}
        setProducts={(v) => {
          edited();
          setProducts(v);
        }}
        disabled={put.isPending}
      />
      {put.error ? (
        <p className="sme-err" role="alert">
          {put.error.message}
        </p>
      ) : null}
      <div className="sme-acts">
        <button type="button" className="btn sm primary" disabled={needsProduct || put.isPending} onClick={save}>
          {put.isPending ? "Saving…" : "Save"}
        </button>
        <button type="button" className="btn sm" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}

/** Search box and results for an internal person; `exclude` ids are not offered. */
function PersonSearch({
  exclude,
  onPick,
  disabled = false,
}: {
  exclude: Set<string>;
  onPick: (u: { id: string; name: string }) => void;
  disabled?: boolean;
}): JSX.Element {
  const [query, setQuery] = useState("");
  const search = useSearchInternalUsersByName(query, query.trim().length >= 2);
  const id = useId();
  // The search keeps the previous query's results as placeholder data while a
  // new one runs; those are not offered, so a pick is always from this query.
  const current = search.isPlaceholderData ? undefined : search.data;
  const found = (current ?? []).filter((u) => u.id && !exclude.has(u.id)).slice(0, 8);
  const searching = search.isLoading || (search.isPlaceholderData && search.isFetching);
  return (
    <>
      <label htmlFor={id}>Person</label>
      <input
        id={id}
        type="search"
        placeholder="Search by name or email"
        value={query}
        disabled={disabled}
        onChange={(e) => setQuery(e.target.value)}
        autoComplete="off"
      />
      {query.trim().length >= 2 ? (
        <ul className="sme-results" aria-label="People found">
          {searching ? <li className="cp-note">Searching…</li> : null}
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
                <button type="button" className="sme-result" disabled={disabled} onClick={() => onPick({ id: u.id as string, name })}>
                  <span>{name}</span>
                  <span className="cp-note">{u.email}</span>
                </button>
              </li>
            );
          })}
          {current && !search.isError && found.length === 0 ? (
            <li className="cp-note">{current.length === 0 ? "Nobody found" : "Everyone found is already on the team"}</li>
          ) : null}
        </ul>
      ) : null}
    </>
  );
}

/** Adds a member and, when asked, makes them a lead: both writes run in one mutation, so the lead write survives this form closing. */
function AddMemberForm({
  team,
  onLeadFailedAway,
  onCancel,
  onDone,
}: {
  team: SmeGitIssueTeam;
  onLeadFailedAway: LeadFailedAway;
  onCancel: () => void;
  onDone: () => void;
}): JSX.Element {
  const ref = useRef<HTMLDivElement>(null);
  useFocusFirst(ref);
  const [picked, setPicked] = useState<{ id: string; name: string } | null>(null);
  const [asLead, setAsLead] = useState(false);
  const [all, setAll] = useState(true);
  const [products, setProducts] = useState<string[]>([]);
  // While mounted the form shows a failed lead write itself; once it is gone
  // (the editor switched teams) the view above reports it instead.
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const add = useAddSmeMember({
    onLeadFailed: (v, err) => {
      if (!mounted.current) onLeadFailedAway(v.teamKey, v.userId, err.message);
    },
  });
  const taken = new Set(team.members.map((m) => m.userId));
  const needsProduct = asLead && !all && products.length === 0;
  const busy = add.isPending;
  // The member is in; only the lead write failed. That message stays through
  // unrelated edits (the member exists now) until the user starts over.
  const partial = !!add.error && (add.error as { memberAdded?: boolean }).memberAdded === true;
  const edited = (): void => {
    if (add.error && !partial) add.reset();
  };

  const save = (): void => {
    if (!picked || needsProduct || busy) return;
    add.mutate(
      {
        teamKey: team.key,
        userId: picked.id,
        ...(asLead ? { lead: { products: all ? [] : products } } : {}),
      },
      { onSuccess: onDone },
    );
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>): void => {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    onCancel();
  };

  return (
    <div
      ref={ref}
      className="sme-addform"
      role="group"
      aria-label={`Add a ${team.name} SME team member`}
      onKeyDown={onKeyDown}
    >
      {picked ? (
        <div className="sme-picked">
          <b>{picked.name}</b>{" "}
          <button
            type="button"
            className="btn ghost sm"
            disabled={busy}
            onClick={() => {
              if (add.error) add.reset();
              setPicked(null);
            }}
          >
            Change
          </button>
        </div>
      ) : (
        <PersonSearch
          exclude={taken}
          disabled={busy}
          onPick={(u) => {
            edited();
            setPicked(u);
          }}
        />
      )}
      <label>
        <input
          type="checkbox"
          checked={asLead}
          disabled={busy}
          onChange={(e) => {
            edited();
            setAsLead(e.target.checked);
          }}
        />{" "}
        Also make them a lead
      </label>
      {asLead ? (
        <ScopePicker
          team={team}
          all={all}
          setAll={(v) => {
            edited();
            setAll(v);
          }}
          products={products}
          setProducts={(v) => {
            edited();
            setProducts(v);
          }}
          disabled={busy}
        />
      ) : null}
      {add.error ? (
        <div className="sme-err" role="alert">
          {partial ? `Added as a member, but could not make them a lead. ${add.error.message}` : add.error.message}
        </div>
      ) : null}
      <div className="sme-acts">
        <button type="button" className="btn sm primary" disabled={!picked || needsProduct || busy} onClick={save}>
          {busy ? "Adding…" : "Add member"}
        </button>
        <button type="button" className="btn sm" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}

function AddTeamDialog({
  returnFocus,
  onClose,
  onCreated,
}: {
  returnFocus: RefObject<HTMLElement | null>;
  onClose: () => void;
  onCreated: (key: string) => void;
}): JSX.Element {
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const [keyEdited, setKeyEdited] = useState(false);
  const [repository, setRepository] = useState("");
  const post = usePostSmeTeam();
  const titleId = useId();
  const reasonId = useId();
  const problem = teamFieldProblem({ name, key, repository });
  const touched = name !== "" || key !== "" || repository !== "";
  const reason = problem ? (touched ? problem : "Fill in the name and the repository to save.") : "";
  // A refusal (e.g. the repository is already used) goes away once a field is edited.
  const edited = (): void => {
    if (post.error) post.reset();
  };

  const save = (e: FormEvent): void => {
    e.preventDefault();
    if (problem || post.isPending) return;
    post.mutate(
      { name: name.trim(), key, repository: repository.trim() },
      {
        onSuccess: (t) => {
          onCreated(t?.key ?? key);
          onClose();
        },
      },
    );
  };

  return (
    <CaseAlertModal titleId={titleId} returnFocus={returnFocus} onClose={onClose}>
      <form className="cas-edit" noValidate onSubmit={save}>
        <h3 id={titleId}>Add an SME team</h3>
        <label>
          Name
          <input
            type="text"
            value={name}
            required
            disabled={post.isPending}
            onChange={(e) => {
              edited();
              setName(e.target.value);
              if (!keyEdited) setKey(suggestTeamKey(e.target.value));
            }}
            autoComplete="off"
          />
        </label>
        <label>
          Key
          <input
            type="text"
            value={key}
            required
            disabled={post.isPending}
            onChange={(e) => {
              edited();
              setKey(e.target.value);
              setKeyEdited(true);
            }}
            autoComplete="off"
          />
        </label>
        <label>
          Repository
          <input
            type="text"
            placeholder="owner/repo"
            value={repository}
            required
            disabled={post.isPending}
            onChange={(e) => {
              edited();
              setRepository(e.target.value);
            }}
            autoComplete="off"
          />
        </label>
        {reason ? (
          <p id={reasonId} className="sme-dlgreason">
            {reason}
          </p>
        ) : null}
        {post.error ? (
          <p className="cp-err" role="alert">
            {post.error.message}
          </p>
        ) : null}
        <div className="cp-modal-actions">
          <button type="button" className="btn sm" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="btn sm primary"
            disabled={!!problem || post.isPending}
            aria-describedby={reason ? reasonId : undefined}
          >
            {post.isPending ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </CaseAlertModal>
  );
}

function EditTeamDialog({
  team,
  returnFocus,
  onClose,
}: {
  team: SmeGitIssueTeam;
  returnFocus: RefObject<HTMLElement | null>;
  onClose: () => void;
}): JSX.Element {
  // The values the dialog opened with: an edit is judged against these, not
  // the team as a later refresh has it, so a field the editor left alone is
  // never sent (and can't undo someone else's change made meanwhile).
  const [initial] = useState(() => ({ name: team.name, repository: team.repository }));
  const [name, setName] = useState(initial.name);
  const [repository, setRepository] = useState(initial.repository);
  const patch = usePatchSmeTeam();
  const titleId = useId();
  const reasonId = useId();
  const keyHintId = useId();
  const problem = teamFieldProblem({ name, repository });
  const nameChanged = name.trim() !== initial.name;
  const repoChanged = repository.trim() !== initial.repository;
  const unchanged = !nameChanged && !repoChanged;
  const reason = problem || (unchanged ? "Change the name or the repository to save." : "");
  const edited = (): void => {
    if (patch.error) patch.reset();
  };

  const save = (e: FormEvent): void => {
    e.preventDefault();
    if (problem || unchanged || patch.isPending) return;
    patch.mutate(
      {
        teamKey: team.key,
        ...(nameChanged ? { name: name.trim() } : {}),
        ...(repoChanged ? { repository: repository.trim() } : {}),
      },
      { onSuccess: onClose },
    );
  };

  return (
    <CaseAlertModal titleId={titleId} returnFocus={returnFocus} onClose={onClose}>
      <form className="cas-edit" noValidate onSubmit={save}>
        <h3 id={titleId}>Edit {team.name}</h3>
        <label>
          Name
          <input
            type="text"
            value={name}
            required
            disabled={patch.isPending}
            onChange={(e) => {
              edited();
              setName(e.target.value);
            }}
            autoComplete="off"
          />
        </label>
        <label>
          Key
          <input type="text" value={team.key} readOnly aria-describedby={keyHintId} />
        </label>
        <p id={keyHintId} className="cp-help">
          The key can&apos;t be changed
        </p>
        <label>
          Repository
          <input
            type="text"
            value={repository}
            required
            disabled={patch.isPending}
            onChange={(e) => {
              edited();
              setRepository(e.target.value);
            }}
            autoComplete="off"
          />
        </label>
        {reason ? (
          <p id={reasonId} className="sme-dlgreason">
            {reason}
          </p>
        ) : null}
        {patch.error ? (
          <p className="cp-err" role="alert">
            {patch.error.message}
          </p>
        ) : null}
        <div className="cp-modal-actions">
          <button type="button" className="btn sm" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="btn sm primary"
            disabled={!!reason || patch.isPending}
            aria-describedby={reason ? reasonId : undefined}
          >
            {patch.isPending ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </CaseAlertModal>
  );
}

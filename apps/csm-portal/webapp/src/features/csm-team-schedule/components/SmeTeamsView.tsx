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

import { SEARCH_QUERY_MAX_LENGTH } from "@utils/searchQuery";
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
  suggestTeamKey,
  teamFieldProblem,
  type SmeGitIssueLead,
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

const plural = (n: number, one: string, many: string): string => `${n} ${n === 1 ? one : many}`;

/**
 * The Rota Settings "Product SMEs" group, under Team members beside the Cloud
 * SMEs (shown under SME only): the teams a P0 Git issue calls, down the side, and the chosen team's repository and people. Members
 * are who can be rostered L1-L3 on the team's SME roster (the Roster tab);
 * leads are called in place of the roster when nobody is rostered, or nobody
 * holds L3. A lead is picked from the team's members.
 */
export default function SmeTeamsView({
  teams,
  canEdit,
}: {
  teams: SmeGitIssueTeam[];
  canEdit: boolean;
}): JSX.Element {
  const [selected, setSelected] = useState<string | null>(null);
  const [addingTeam, setAddingTeam] = useState(false);
  const uid = useId();
  const addRef = useRef<HTMLButtonElement>(null);
  const tabRefs = useRef(new Map<string, HTMLButtonElement>());
  const team = teams.find((t) => t.key === selected) ?? teams[0];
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
      + Add Product SME team
    </button>
  ) : null;

  return (
    <section className="ra-grp" aria-labelledby="ra-smegit-h">
      <div className="ra-grp-h">
        <h4 id="ra-smegit-h">Product SMEs</h4>
        <span className="ra-grp-hint">CRE cases</span>
      </div>
      <p className="cp-note">
        A P0 Git issue in a team&apos;s repository calls the team&apos;s SME roster: L1 at the first call, then L2, then
        L3 (rostered on the Roster tab). The team&apos;s leads are called when nobody is rostered, or nobody holds L3. A
        member can be rostered; a lead is picked from the members.
      </p>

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
                const on = t.key === team.key;
                const noLead = t.leads.length === 0;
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
                    <span className={`sme-tmeta${noLead ? " bad" : ""}`}>
                      {plural(t.members.length, "member", "members")} ·{" "}
                      {noLead ? "no lead" : plural(t.leads.length, "lead", "leads")}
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

type Inline = { kind: "remove-lead" | "remove-member"; userId: string };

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
  const makeLead = usePutSmeLead();
  // The person "Make lead" was last pressed for: its error is shown on their row.
  const [makingLead, setMakingLead] = useState<string | null>(null);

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
  const lead = (userId: string): void => {
    setMakingLead(userId);
    makeLead.reset();
    // A lead is called for the whole team: no product scope.
    makeLead.mutate({ teamKey: team.key, userId, products: [] });
  };
  const noPhone = people.filter((m) => !m.hasPhone).length;
  const cols = canEdit ? 4 : 3;

  return (
    <>
      <div className="sme-phead">
        <div className="ra-mem-title">
          <h3>{team.name}</h3>
          <span className="sme-repo">{team.repository}</span>
        </div>
        {canEdit ? (
          <button ref={editTeamRef} type="button" className="btn sm" onClick={() => setEditingTeam(true)}>
            Edit team
          </button>
        ) : null}
      </div>

      {team.leads.length === 0 ? (
        <p className="sme-err">
          No lead: when nobody is rostered, or nobody holds L3, a P0 issue in {team.repository} calls nobody.
        </p>
      ) : null}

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

      {noPhone > 0 ? (
        <p className="sme-warn">
          {noPhone} of {people.length} can&apos;t be called
        </p>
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
                <th scope="col">Phone</th>
                {canEdit ? <th scope="col">Actions</th> : null}
              </tr>
            </thead>
            <tbody>
              {people.map((m) => {
                const who = m.name || m.email;
                const hintId = `${headId}-hint-${m.userId}`;
                const here = inline?.userId === m.userId ? inline.kind : null;
                const leadBusy = makingLead === m.userId && makeLead.isPending;
                return (
                  <Fragment key={m.userId}>
                    <tr>
                      <th scope="row" className="sme-who">
                        {who}
                        {m.name && m.email ? <span className="sme-mail">{m.email}</span> : null}
                      </th>
                      <td>{m.lead ? "Lead" : "Member"}</td>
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
                                  title="Remove as lead first"
                                  onClick={(e) => e.preventDefault()}
                                >
                                  Remove from team<span className="cp-vh"> {who}</span>
                                </button>
                                <span id={hintId} className="cp-vh">
                                  Remove as lead first
                                </span>
                              </>
                            ) : (
                              <>
                                <button
                                  type="button"
                                  className="btn sm ghost"
                                  disabled={leadBusy}
                                  onClick={() => lead(m.userId)}
                                >
                                  {leadBusy ? "Saving…" : "Make lead"}
                                  <span className="cp-vh"> {who}</span>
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
                          {makingLead === m.userId && makeLead.error ? (
                            <p className="sme-err" role="alert">
                              Could not make {who} a lead. {makeLead.error.message}
                            </p>
                          ) : null}
                        </td>
                      ) : null}
                    </tr>
                    {canEdit && here ? (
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

/** Confirm, on the row, before a removal; says when the team would then have no lead to fall back on. */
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
  const lastLead = asLead && team.leads.every((l) => l.userId === person.userId);
  const consequence = lastLead
    ? ` ${team.name} then has no lead: when nobody is rostered, or nobody holds L3, nobody is called.`
    : "";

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
        {consequence}
        {asLead ? "" : " Their upcoming turns on the team's roster are removed with them."}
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
        maxLength={SEARCH_QUERY_MAX_LENGTH}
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
  const busy = add.isPending;
  // The member is in; only the lead write failed. That message stays through
  // unrelated edits (the member exists now) until the user starts over.
  const partial = !!add.error && (add.error as { memberAdded?: boolean }).memberAdded === true;
  const edited = (): void => {
    if (add.error && !partial) add.reset();
  };

  const save = (): void => {
    if (!picked || busy) return;
    add.mutate(
      { teamKey: team.key, userId: picked.id, ...(asLead ? { lead: { products: [] } } : {}) },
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
      {add.error ? (
        <div className="sme-err" role="alert">
          {partial ? `Added as a member, but could not make them a lead. ${add.error.message}` : add.error.message}
        </div>
      ) : null}
      <div className="sme-acts">
        <button type="button" className="btn sm primary" disabled={!picked || busy} onClick={save}>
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
        <h3 id={titleId}>Add a Product SME team</h3>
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

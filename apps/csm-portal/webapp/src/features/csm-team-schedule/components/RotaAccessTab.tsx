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
import { useEffect, useMemo, useRef, useState, type JSX, type ReactNode } from "react";
import { useSearchInternalUsersByName } from "@api/useSearchUsersByName";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import { memberFamiliesOf, useChangeRotaAccess, useRotaAccess, type RotaAccessChange } from "../api/useRotaAccess";
import { useGetSmeGitIssueAlerts } from "../api/useSmeGitIssueAlerts";
import { useScheduleAssignmentsByMonth } from "../api/useTeamSchedule";
import type { RotaAdminGrant, RotaFamily, RotaMarkerGrant, ScheduleTeam } from "../types";
import { monthPieces } from "../utils/rota";
import { teamDisplayName } from "../utils/teamDisplayName";
import PublicHolidaysEditor from "./PublicHolidaysEditor";
import RotaReminderSettings from "./RotaReminderSettings";
import ScheduleSkeleton from "./ScheduleSkeleton";
import SmeTeamsView from "./SmeTeamsView";
import { joinStaffName } from "@utils/staffNameMarker";

const FAMILIES: RotaFamily[] = ["CRE", "SRE", "SME"];

interface Props {
  /** Every team on the schedule, from the catalogue: the marker lists are
   *  drawn per team, and a marker is picked from the team's own members. */
  teams: ScheduleTeam[];
}

/**
 * The Rota access tab: who may mark the rotas besides each team's lead.
 *
 * Two grants, both granted and taken back here:
 *   Rota admin   marks every team in one group (CRE, SRE or SME). Only a CSM
 *                admin grants it.
 *   Rota marker  marks one team -- its rotations, leave and allocations -- and
 *                nothing else: not Generate month, not the tags, not the
 *                paging chain. A CSM or portal admin names any team's, a
 *                rota admin their own group's, a team's lead their own
 *                team's, and only from the team's own members.
 *
 * And who is on each team: a CSM admin adds and removes any team's members, a
 * rota admin their own group's, and an SME team's lead or Rota Manager their
 * own team's (a Rota Manager who runs no group sees only this section). Leads are not made here, and a lead (for a
 * rota admin) or anyone with a Case Alerts tier is not removed -- the server
 * refuses it and says why. Their upcoming turns on the team go with them.
 *
 * SME has two kinds of team, kept apart under SME in both lists below:
 *   Cloud SMEs    the product cloud teams SRE escalates its incidents to
 *                 (Asgardeo, Choreo, ...), members in team_member.
 *   Product SMEs  the teams a P0 Git issue calls (Integration, API
 *                 Management, ...), with their own members and leads, a new
 *                 team and its repository (SmeTeamsView). Their members are not
 *                 team members anywhere else (worklog, timesheets), so the
 *                 Cloud SMEs list leaves those teams out.
 *
 * The server decides who may change what and answers with it (canManage); the
 * page only offers what it says. Every change saves the moment it is made.
 */
export default function RotaAccessTab({ teams: synced }: Props): JSX.Element {
  // Team names come synced as identifiers ("americas_cre_team"); the tables
  // and labels below show them as the rest of the page does ("Americas").
  const teams = useMemo(() => synced.map((t) => ({ ...t, name: teamDisplayName(t.name) })), [synced]);
  const access = useRotaAccess();
  const change = useChangeRotaAccess();
  const smeGit = useGetSmeGitIssueAlerts();
  const gitTeamKeys = useMemo(
    () => new Set((smeGit.data?.teams ?? []).map((t) => t.key.toLowerCase())),
    [smeGit.data],
  );
  const [error, setError] = useState<string | null>(null);

  const canAdmins = access.data?.canManage.rotaAdmins ?? false;
  const markerFamilies = useMemo(() => access.data?.canManage.markerFamilies ?? [], [access.data]);
  const memberFamilies = memberFamiliesOf(access.data);
  // The teams whose members the reader changes as their lead (SME only).
  const memberTeamKeys = useMemo(
    () => new Set((access.data?.canManage.memberTeams ?? []).map((k) => k.toLowerCase())),
    [access.data],
  );
  // The teams the reader leads: their Rota Managers are theirs to change even
  // in a group the reader does not run.
  const markerTeams = useMemo(
    () => new Set((access.data?.canManage.markerTeams ?? []).map((k) => k.toLowerCase())),
    [access.data],
  );
  const ledHere = (t: ScheduleTeam): boolean => markerTeams.has(t.key.toLowerCase());
  // Every group the reader may change some team of, in the usual order.
  // Someone who may change the Product SMEs (the SME alert endpoint's canEdit, e.g. a CS head) gets the SME
  // choice too, even with no SME rota-admin right: that right is `markerFamilies`, which this does not touch.
  const editsProductSMEs = smeGit.data?.canEdit === true;
  const groups = FAMILIES.filter(
    (f) =>
      markerFamilies.includes(f) ||
      teams.some((t) => t.family === f && ledHere(t)) ||
      (f === "SME" && editsProductSMEs),
  );
  const [familyChoice, setFamily] = useState<RotaFamily | null>(null);
  const family = familyChoice && groups.includes(familyChoice) ? familyChoice : groups[0];

  // A refusal is shown above the sections, which can be far up the page from
  // the control that caused it (a long member list): bring it into view.
  const errorRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (error) errorRef.current?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
  }, [error]);

  // A group's teams whose members the reader may change: all of them for an
  // admin of the group, only the ones they lead for an SME team's lead.
  // An SME Git issue team's people are kept in its own section below.
  // The Product SMEs (the Git issue teams): for whoever may change them, and
  // an SME group reader; under SME only, beside the Cloud SMEs.
  const showProductSMEs =
    !!smeGit.data && (smeGit.data.canEdit || groups.includes("SME")) && (family === "SME" || !family);
  // Until the Product SME teams are known (loading or failed), no SME team is listed here: a Product SME
  // team would land in this table, and a grant or removal here writes team_member, not the Git issue roster.
  const memberTeamsOf = (f: RotaFamily): ScheduleTeam[] => {
    if (f === "SME" && !smeGit.data) return [];
    return teams.filter(
      (t) =>
        t.family === f &&
        !gitTeamKeys.has(t.key.toLowerCase()) &&
        (memberFamilies.includes(f) || memberTeamKeys.has(t.key.toLowerCase())),
    );
  };

  // The groups whose members the reader may change, in the usual order. A Rota Manager of an SME team who
  // runs no group still has their own team's members, and may hold other groups' rights besides.
  // Built from the reader's rights alone, not from SME classification, so SME stays selectable (and can show
  // its retry) when the Product SME teams fail to load.
  const memberFamilyOptions = FAMILIES.filter(
    (f) => memberFamilies.includes(f) || teams.some((t) => t.family === f && memberTeamKeys.has(t.key.toLowerCase())),
  );
  const [memberChoice, setMemberChoice] = useState<RotaFamily | null>(null);
  // The Rota Managers tabs above already pick the group when both list the same ones; the members get their
  // own tabs only when the reader's groups differ from those.
  const ownMemberTabs =
    memberFamilyOptions.length > 1 && memberFamilyOptions.join() !== groups.join();
  const memberFamily: RotaFamily | undefined =
    ownMemberTabs && memberChoice && memberFamilyOptions.includes(memberChoice)
      ? memberChoice
      : family && memberFamilyOptions.includes(family)
        ? family
        : memberFamilyOptions[0];
  // While the Product SME teams are loading or failed to load, SME's Team members say so (with a retry)
  // instead of listing nothing as "No teams in this group". Only the SME panel needs them: another group's
  // ready controls stay available.
  const smeTeamsUnknown =
    !smeGit.data &&
    (memberFamily === "SME" ||
      (!memberFamily &&
        (family === "SME" || teams.some((t) => t.family === "SME" && memberTeamKeys.has(t.key.toLowerCase())))));

  const apply = (c: RotaAccessChange): void => {
    setError(null);
    change.mutate(c, { onError: (e) => setError(e.message || "That change did not save.") });
  };

  if (access.isLoading) return <ScheduleSkeleton variant="list" label="Loading rota settings…" rows={5} />;
  if (access.isError || !access.data) return <div className="offnone">Rota Settings could not be loaded.</div>;

  return (
    <div className="ra">
      <div className="card-head">
        <h2>Rota Settings</h2>
      </div>
      <p className="ra-intro">
        A team&apos;s lead always marks their own team. Here you can let others do it too. A{" "}
        <b>Rota admin</b> marks every team in one group. A <b>Rota Manager</b> marks one team&apos;s rotations,
        leave and allocations, but can&apos;t generate the month, change the tags or the alert chain.
      </p>
      {error ? (
        <div className="ra-err" role="alert" ref={errorRef}>
          {error}
        </div>
      ) : null}

      {canAdmins ? (
        <section className="ra-sec" aria-labelledby="ra-admins-h">
          <h3 id="ra-admins-h">Rota admins</h3>
          <div className="ra-fams">
            {FAMILIES.map((f) => (
              <AdminColumn
                key={f}
                family={f}
                holders={access.data.rotaAdmins.filter((a) => a.family === f)}
                busy={change.isPending}
                onChange={apply}
              />
            ))}
          </div>
        </section>
      ) : null}

      {family ? (
        <section className="ra-sec" aria-labelledby="ra-markers-h">
          <div className="ra-sech">
            <h3 id="ra-markers-h">Rota Managers</h3>
            {groups.length > 1 ? (
              <div className="seg teamseg" role="tablist" aria-label="Group">
                {groups.map((f) => (
                  <button
                    key={f}
                    id={`ra-fam-${f}`}
                    type="button"
                    role="tab"
                    aria-selected={family === f}
                    aria-controls="ra-markers-panel"
                    className={family === f ? "on" : undefined}
                    onClick={() => setFamily(f)}
                  >
                    {f}
                  </button>
                ))}
              </div>
            ) : null}
          </div>
          {/* One panel for the group chosen above; with a single group there
              are no tabs, so it is a plain region named by the heading. */}
          <div
            id="ra-markers-panel"
            role={groups.length > 1 ? "tabpanel" : undefined}
            aria-labelledby={groups.length > 1 ? `ra-fam-${family}` : undefined}
          >
            {(() => {
              const shown = teams.filter((t) => t.family === family && (markerFamilies.includes(family) || ledHere(t)));
              const markers = access.data.markers.filter((m) => m.family === family);
              if (family !== "SME" || gitTeamKeys.size === 0) {
                return <MarkerTable teams={shown} markers={markers} busy={change.isPending} onChange={apply} />;
              }
              const isProduct = (t: ScheduleTeam): boolean => gitTeamKeys.has(t.key.toLowerCase());
              return SME_KINDS.map((k) => (
                <SmeKindGroup key={k.id} kind={k} idPrefix="ra-mk">
                  <MarkerTable
                    teams={shown.filter((t) => isProduct(t) === (k.id === "product"))}
                    markers={markers}
                    busy={change.isPending}
                    onChange={apply}
                    labelledBy={`ra-mk-${k.id}-h`}
                  />
                </SmeKindGroup>
              ));
            })()}
          </div>
        </section>
      ) : null}

      {memberFamily ||
      showProductSMEs ||
      smeTeamsUnknown ? (
        <section className="ra-sec" aria-labelledby="ra-members-h">
          <div className="ra-sech">
            <h3 id="ra-members-h">Team members</h3>
            {ownMemberTabs ? (
              <div className="seg teamseg" role="tablist" aria-label="Group">
                {memberFamilyOptions.map((f) => (
                  <button
                    key={f}
                    type="button"
                    role="tab"
                    aria-selected={memberFamily === f}
                    className={memberFamily === f ? "on" : undefined}
                    onClick={() => setMemberChoice(f)}
                  >
                    {f}
                  </button>
                ))}
              </div>
            ) : null}
          </div>
          {smeTeamsUnknown ? (
            smeGit.isError ? (
              <div className="offnone" role="alert">
                The SME teams could not be loaded.{" "}
                <button type="button" className="btn sm ghost" onClick={() => void smeGit.refetch()}>
                  Try again
                </button>
              </div>
            ) : (
              <ScheduleSkeleton variant="list" label="Loading SME teams…" rows={3} />
            )
          ) : memberFamily
            ? (() => {
                const cloud = (
                  <>
                    <p className="cp-note">
                      Add {memberFamily} staff to a team, or take them off it. Their upcoming turns on that team are removed
                      with them. Someone with a Case Alerts tier is removed only once it is given to someone else
                      {canAdmins ? "" : ", and a team lead only by a CSM admin"}.
                    </p>
                    <MemberTable
                      key={memberFamily}
                      teams={memberTeamsOf(memberFamily)}
                      canRemoveLeads={canAdmins}
                      busy={change.isPending}
                      onChange={apply}
                    />
                  </>
                );
                return memberFamily === "SME" && showProductSMEs ? (
                  <SmeKindGroup kind={SME_KINDS[0]} idPrefix="ra-mem">
                    {cloud}
                  </SmeKindGroup>
                ) : (
                  cloud
                );
              })()
            : null}
          {showProductSMEs && smeGit.data ? (
            <SmeTeamsView teams={smeGit.data.teams} canEdit={smeGit.data.canEdit} />
          ) : null}
        </section>
      ) : null}

      {markerFamilies.includes("CRE") ? <RotaReminderSettings /> : null}
      {/* Renders only for a portal or rota admin (the server's canEdit). */}
      <PublicHolidaysEditor />
    </div>
  );
}

/** SME's two kinds of team, named with what calls them (see the doc above). */
const SME_KINDS = [
  { id: "cloud", name: "Cloud SMEs", hint: "SRE incidents" },
  { id: "product", name: "Product SMEs", hint: "CRE cases" },
] as const;

/** One kind of SME team under its name and hint, as a labelled group. */
function SmeKindGroup({
  kind,
  idPrefix,
  children,
}: {
  kind: (typeof SME_KINDS)[number];
  idPrefix: string;
  children: ReactNode;
}): JSX.Element {
  const id = `${idPrefix}-${kind.id}-h`;
  return (
    <div className="ra-grp" role="group" aria-labelledby={id}>
      <div className="ra-grp-h">
        <h4 id={id}>{kind.name}</h4>
        <span className="ra-grp-hint">{kind.hint}</span>
      </div>
      {children}
    </div>
  );
}

/** When and by whom, for a grant's tooltip. */
function grantedNote(g: { grantedBy: string; grantedOn: string; active: boolean }, inactive: string): string {
  const on = g.grantedOn ? new Date(g.grantedOn).toLocaleDateString() : "";
  const by = g.grantedBy ? ` by ${g.grantedBy}` : "";
  return `${g.active ? "" : `${inactive} `}Granted${by}${on ? ` on ${on}` : ""}`.trim();
}

/** One group's rota admins: who holds it, removing one, and adding somebody. */
function AdminColumn({
  family,
  holders,
  busy,
  onChange,
}: {
  family: RotaFamily;
  holders: RotaAdminGrant[];
  busy: boolean;
  onChange: (c: RotaAccessChange) => void;
}): JSX.Element {
  return (
    <div className="ra-fam">
      <div className="ra-famh">
        {family} rota admins <b>{holders.length}</b>
      </div>
      {holders.length > 0 ? (
        <ul className="ra-list" aria-label={`${family} rota admins`}>
          {holders.map((a) => (
            <li key={a.userId} className={a.active ? undefined : "off"}>
              <span className="ra-name" title={grantedNote(a, "Not internal staff, so this does nothing.")}>
                {a.name || a.email}
              </span>
              {a.active ? null : <span className="ra-tag">inactive</span>}
              <button
                type="button"
                className="cp-x"
                disabled={busy}
                aria-label={`Remove ${a.name || a.email} as ${family} rota admin`}
                onClick={() => onChange({ kind: "admin", family, userId: a.userId, grant: false })}
              >
                ×
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <span className="cp-note">No {family} rota admins</span>
      )}
      <PersonSearch
        label={`Add a ${family} rota admin`}
        exclude={holders.map((h) => h.userId)}
        busy={busy}
        onPick={(userId) => onChange({ kind: "admin", family, userId, grant: true })}
      />
    </div>
  );
}

/**
 * Internal staff, for a rota admin -- who need not be on any team (a manager
 * running a group's rotas often is not). The directory search matches the
 * username and email, not the display name, hence "name or email".
 */
function PersonSearch({
  label,
  exclude,
  busy,
  onPick,
}: {
  label: string;
  exclude: string[];
  busy: boolean;
  onPick: (userId: string) => void;
}): JSX.Element {
  const [text, setText] = useState("");
  const q = useDebouncedValue(text.trim(), 250);
  const found = useSearchInternalUsersByName(q, q.length >= 2);
  const people = (found.data ?? []).filter((u) => u.id && !exclude.includes(u.id));
  const nameOf = (u: { firstName?: string; lastName?: string; email?: string }) =>
    joinStaffName(u.firstName, u.lastName) ||
    u.email ||
    "";

  return (
    <div className="ra-search">
      <input
        type="search"
        maxLength={SEARCH_QUERY_MAX_LENGTH}
        className="ra-input"
        placeholder="+ Add by name or email"
        aria-label={label}
        value={text}
        disabled={busy}
        onChange={(e) => setText(e.target.value)}
      />
      {q.length >= 2 ? (
        <ul className="ra-found" aria-label={`${label}: matches`}>
          {found.isLoading ? <li className="cp-note">Searching…</li> : null}
          {!found.isLoading && people.length === 0 ? <li className="cp-note">Nobody found</li> : null}
          {people.map((u) => (
            <li key={u.id}>
              <button
                type="button"
                disabled={busy}
                onClick={() => {
                  onPick(u.id as string);
                  setText("");
                }}
              >
                <span className="ra-name">{nameOf(u)}</span>
                {u.email ? <span className="ra-mail">{u.email}</span> : null}
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

/** One group's teams, each with its rota markers and a pick from its members. */
function MarkerTable({
  teams,
  markers,
  busy,
  onChange,
  labelledBy,
}: {
  teams: ScheduleTeam[];
  markers: RotaMarkerGrant[];
  busy: boolean;
  onChange: (c: RotaAccessChange) => void;
  /** The heading naming the table, when one group is split into several. */
  labelledBy?: string;
}): JSX.Element {
  const byTeam = useMemo(() => {
    const out = new Map<string, RotaMarkerGrant[]>();
    for (const m of markers) out.set(m.teamKey, [...(out.get(m.teamKey) ?? []), m]);
    return out;
  }, [markers]);
  const sorted = useMemo(() => [...teams].sort((a, b) => a.sortOrder - b.sortOrder), [teams]);

  if (sorted.length === 0) return <div className="offnone">No teams in this group.</div>;
  return (
    <table className="ra-tbl" aria-labelledby={labelledBy}>
      <thead>
        <tr>
          <th scope="col">Team</th>
          <th scope="col">Lead</th>
          <th scope="col">Rota Managers</th>
        </tr>
      </thead>
      <tbody>
        {sorted.map((t) => {
          const held = byTeam.get(t.key) ?? [];
          const heldIds = new Set(held.map((m) => m.userId));
          const members = t.members ?? [];
          // A team with a head (the Americas team lead) names only them as
          // its Lead; its leads are listed with the Rota Managers, the part
          // of the lead role this table is about. Roles are unchanged.
          const heads = t.heads ?? [];
          const leads = heads.length > 0 ? heads : members.filter((m) => m.isLead);
          const leadManagers = heads.length > 0 ? members.filter((m) => m.isLead && !heldIds.has(m.userId)) : [];
          // A lead already marks their own team; offering them would grant
          // nothing they do not hold.
          const pickable = members.filter((m) => !m.isLead && !heldIds.has(m.userId));
          return (
            <tr key={t.key}>
              <th scope="row" className="ra-team">
                {t.name}
              </th>
              <td className="ra-leads">{leads.length > 0 ? leads.map((m) => m.name).join(", ") : "—"}</td>
              <td>
                <div className="ra-cell">
                  {held.length + leadManagers.length > 0 ? (
                    <ul className="ra-list" aria-label={`${t.name} Rota Managers`}>
                      {leadManagers.map((m) => (
                        <li key={m.userId}>
                          <span className="ra-name" title="A lead of this team, so they manage its rota.">
                            {m.name || m.email}
                          </span>
                        </li>
                      ))}
                      {held.map((m) => (
                        <li key={m.userId} className={m.active ? undefined : "off"}>
                          <span
                            className="ra-name"
                            title={grantedNote(m, "No longer on the team or not internal staff, so this does nothing.")}
                          >
                            {m.name || m.email}
                          </span>
                          {m.active ? null : <span className="ra-tag">inactive</span>}
                          <button
                            type="button"
                            className="cp-x"
                            disabled={busy}
                            aria-label={`Remove ${m.name || m.email} as ${t.name} Rota Manager`}
                            onClick={() => onChange({ kind: "marker", teamKey: t.key, userId: m.userId, grant: false })}
                          >
                            ×
                          </button>
                        </li>
                      ))}
                    </ul>
                  ) : null}
                  <select
                    className="cp-pick cp-add"
                    aria-label={`Add Rota Manager for ${t.name}`}
                    value=""
                    disabled={busy || pickable.length === 0}
                    onChange={(e) =>
                      e.target.value && onChange({ kind: "marker", teamKey: t.key, userId: e.target.value, grant: true })
                    }
                  >
                    <option value="">{pickable.length === 0 ? "No one else on the team" : "+ Add Rota Manager"}</option>
                    {pickable.map((m) => (
                      <option key={m.userId} value={m.userId}>
                        {m.name}
                      </option>
                    ))}
                  </select>
                </div>
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

/**
 * One group's teams and their members, one team at a time: the teams down
 * the side with how many each has, the chosen team's members as a grid, a
 * search to add internal staff, and a filter for a big team. Removing asks
 * first, on the row itself. A lead is shown but, for a rota admin, has no
 * remove: only a CSM admin takes a lead off a team.
 */
function MemberTable({
  teams,
  canRemoveLeads,
  busy,
  onChange,
}: {
  teams: ScheduleTeam[];
  canRemoveLeads: boolean;
  busy: boolean;
  onChange: (c: RotaAccessChange) => void;
}): JSX.Element {
  const sorted = useMemo(() => [...teams].sort((a, b) => a.sortOrder - b.sortOrder), [teams]);
  const [chosen, setChosen] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  const [confirming, setConfirming] = useState<string | null>(null);
  const team = sorted.find((t) => t.key === chosen) ?? sorted[0];

  if (!team) return <div className="offnone">No teams in this group.</div>;

  const members = [...(team.members ?? [])].sort(
    (a, b) => Number(b.isLead) - Number(a.isLead) || a.name.localeCompare(b.name),
  );
  const leads = members.filter((m) => m.isLead);
  const q = filter.trim().toLowerCase();
  const shown = q
    ? members.filter((m) => m.name.toLowerCase().includes(q) || m.email.toLowerCase().includes(q))
    : members;
  const pick = (key: string): void => {
    setChosen(key);
    setFilter("");
    setConfirming(null);
  };

  return (
    <div className="ra-mem">
      <div className="ra-mem-teams" role="tablist" aria-label="Team" aria-orientation="vertical">
        {sorted.map((t) => (
          <button
            key={t.key}
            id={`ra-mem-tab-${t.key}`}
            type="button"
            role="tab"
            aria-selected={t.key === team.key}
            aria-controls="ra-mem-panel"
            className={t.key === team.key ? "on" : undefined}
            onClick={() => pick(t.key)}
          >
            <span className="ra-mem-tname">{t.name}</span>
            <span className="ra-mem-tcount tn">{t.members?.length ?? 0}</span>
          </button>
        ))}
      </div>

      <div id="ra-mem-panel" className="ra-mem-panel" role="tabpanel" aria-labelledby={`ra-mem-tab-${team.key}`}>
        <div className="ra-mem-head">
          <div className="ra-mem-title">
            <b>{team.name}</b>
            <span className="ra-mem-sub">
              {members.length} {members.length === 1 ? "member" : "members"}
              {leads.length > 0 ? ` · Lead ${leads.map((m) => m.name).join(", ")}` : " · No lead"}
            </span>
          </div>
          <div className="ra-mem-add">
            <PersonSearch
              label={`Add a member to ${team.name}`}
              exclude={members.map((m) => m.userId)}
              busy={busy}
              onPick={(userId) => onChange({ kind: "member", teamKey: team.key, userId, grant: true })}
            />
          </div>
        </div>

        {members.length > 10 ? (
          <input
            type="search"
            className="ra-input ra-mem-filter"
            placeholder={`Filter ${members.length} members`}
            aria-label={`Filter ${team.name} members`}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        ) : null}

        {members.length === 0 ? (
          <div className="ra-mem-empty">No one is on {team.name} yet. Add someone above.</div>
        ) : shown.length === 0 ? (
          <div className="ra-mem-empty">No member matches “{filter.trim()}”.</div>
        ) : (
          <ul className="ra-mem-grid" aria-label={`${team.name} members`}>
            {shown.map((m) => {
              const who = m.name || m.email;
              const removable = !m.isLead || canRemoveLeads;
              const asking = confirming === m.userId;
              return (
                <li key={m.userId} className={asking ? "ask" : m.isLead ? "is-lead" : undefined}>
                  {asking ? (
                    <>
                      <span className="ra-mem-q">Remove {who} from {team.name}?</span>
                      <UpcomingTurnsNote userId={m.userId} teamKey={team.key} teamName={team.name} />
                      <span className="ra-mem-acts">
                        <button
                          type="button"
                          className="btn sm ra-mem-yes"
                          disabled={busy}
                          onClick={() => {
                            setConfirming(null);
                            onChange({ kind: "member", teamKey: team.key, userId: m.userId, grant: false });
                          }}
                        >
                          Remove
                        </button>
                        <button type="button" className="btn sm ghost" onClick={() => setConfirming(null)}>
                          Cancel
                        </button>
                      </span>
                    </>
                  ) : (
                    <>
                      <span className="ra-mem-who">
                        <span className="ra-name">{who}</span>
                        {m.email && m.name ? <span className="ra-mail">{m.email}</span> : null}
                      </span>
                      {m.isLead ? <span className="ra-tag">lead</span> : null}
                      {removable ? (
                        <button
                          type="button"
                          className="cp-x"
                          disabled={busy}
                          aria-label={`Remove ${who} from ${team.name}`}
                          title={`Remove from ${team.name}`}
                          onClick={() => setConfirming(m.userId)}
                        >
                          ×
                        </button>
                      ) : null}
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </div>
  );
}

/** How far ahead the remove confirm looks for turns: the rota is planned a
 *  month or two ahead, so six months holds everything in practice. */
const UPCOMING_TURNS_MONTHS = 6;

/**
 * Says, in the remove confirm, which of the person's turns on the team go with
 * them: the server deletes every turn on the team that has not ended yet when
 * somebody is taken off it, and that cannot be undone. Read only while the
 * confirm is open, one month per request (the rota read's cap). The server's
 * deletion does not depend on this count; a failed read only drops the number.
 */
function UpcomingTurnsNote({
  userId,
  teamKey,
  teamName,
}: {
  userId: string;
  teamKey: string;
  teamName: string;
}): JSX.Element {
  const months = useMemo(() => {
    const start = new Date();
    const end = new Date(start.getFullYear(), start.getMonth() + UPCOMING_TURNS_MONTHS, start.getDate());
    return monthPieces(start, end);
  }, []);
  const read = useScheduleAssignmentsByMonth({ userId, teamKeys: [teamKey] }, months);
  // Taken once, when the confirm opens: what "upcoming" means for this answer.
  const [now] = useState(() => Date.now());
  if (read.isLoading) {
    return <span className="ra-mem-turns">Checking their upcoming turns on {teamName}…</span>;
  }
  if (read.isError || !read.data) {
    return <span className="ra-mem-turns">Their upcoming turns on {teamName} will be removed too.</span>;
  }
  const upcoming = read.data.assignments
    .filter((a) => a.engineer.userId === userId && a.teamKey === teamKey && Date.parse(a.endsAt) > now)
    .sort((a, b) => a.rotaDate.localeCompare(b.rotaDate));
  if (upcoming.length === 0) {
    return <span className="ra-mem-turns">They have no upcoming turns on {teamName}.</span>;
  }
  const last = new Date(`${upcoming[upcoming.length - 1].rotaDate}T00:00:00`).toLocaleDateString("en-GB", {
    day: "numeric",
    month: "short",
  });
  const turns = upcoming.length === 1 ? "turn" : "turns";
  return (
    <span className="ra-mem-turns ra-mem-turns-warn">
      Their {upcoming.length} upcoming {turns} on {teamName} (until {last}) will be removed too. This cannot be undone.
    </span>
  );
}

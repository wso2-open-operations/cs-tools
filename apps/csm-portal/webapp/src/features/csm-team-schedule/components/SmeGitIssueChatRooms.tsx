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

import { useEffect, useId, useRef, useState, type FormEvent, type JSX } from "react";
import {
  useCaseAlertSettings,
  useDeleteCaseAlertRoom,
  useSaveCaseAlertRoom,
  useSetCaseAlertWebhook,
  useTestCaseAlertRoom,
} from "../api/useCaseAlertSettings";
import type { CaseAlertChatRoom } from "../types";
import type { SmeGitIssueChannel, SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";

const WEBHOOK_PREFIX = "https://chat.googleapis.com/";

/** What a team with no room gets, as the rest of a sentence. The alert service
 *  posts a team's cards only to its own room, never to another or a shared space. */
const NO_ROOM = "no Chat card is posted for this team (its calls still go out)";

function when(iso: string | undefined): string {
  return iso ? new Date(iso).toLocaleString() : "";
}

/**
 * Each Product SME team's Google Chat room, where the calls for a Git issue
 * post a card at each level and one when they end (channel "both"). Saved as
 * the team's SME room on the Alert Settings (the same rooms, endpoints and
 * rights as the SRE tab's), so the SME rota admin sets them here. The alert
 * service reads saved rooms when it starts.
 */
export default function SmeGitIssueChatRooms({
  teams,
  channel,
}: {
  teams: SmeGitIssueTeam[];
  /** The saved channel: cards are posted only for "both". */
  channel: SmeGitIssueChannel;
}): JSX.Element | null {
  const settings = useCaseAlertSettings();
  const [notice, setNotice] = useState<string | null>(null);
  const s = settings.data;
  if (!s) return null;
  const canEdit = s.canManage.roomLadders.includes("SME");
  const sorted = [...teams].sort((a, b) => a.name.localeCompare(b.name));
  const roomOf = (key: string) =>
    s.rooms.find((r) => r.ladder === "SME" && !r.groupId && (r.teamKey ?? "").toLowerCase() === key.toLowerCase());

  return (
    <section className="cp-chain sme-settings sme-rooms" aria-label="Chat rooms for the SME calls">
      <div className="sme-row">
        <div className="sme-k">
          Chat rooms<small>One per Product SME team</small>
        </div>
        <div>
          {!canEdit ? (
            <p className="cp-from">Only an SME rota admin, the CS head or a portal admin can change these.</p>
          ) : null}
          {sorted.length === 0 ? (
            <p className="cas-sub cas-empty">No Product SME team yet. Teams are added on the Rota Settings tab.</p>
          ) : (
            <table className="ra-tbl cas-spaces" aria-label="Each Product SME team's Chat room">
              <thead>
                <tr>
                  <th>Team</th>
                  <th>Google Chat webhook</th>
                  {canEdit ? <th aria-label="Actions" /> : null}
                </tr>
              </thead>
              <tbody>
                {sorted.map((t) => (
                  <RoomRow
                    key={t.key}
                    team={t}
                    room={roomOf(t.key)}
                    canEdit={canEdit}
                    webhooksEnabled={s.webhooksEnabled}
                    onSaved={setNotice}
                  />
                ))}
              </tbody>
            </table>
          )}
          {notice ? (
            <div className="cp-note" role="status">
              {notice}
            </div>
          ) : null}
          <div className="cp-note">
            A card is posted at each level, and one when the calls end, only when How people are told is Call and
            Chat card{channel === "both" ? "" : " (it is not now)"}. A room saved here is used from the next time
            the alert service restarts.
          </div>
        </div>
      </div>
    </section>
  );
}

function RoomRow({
  team,
  room,
  canEdit,
  webhooksEnabled,
  onSaved,
}: {
  team: SmeGitIssueTeam;
  room: CaseAlertChatRoom | undefined;
  canEdit: boolean;
  webhooksEnabled: boolean;
  onSaved: (msg: string | null) => void;
}): JSX.Element {
  const saveRoom = useSaveCaseAlertRoom();
  const setWebhook = useSetCaseAlertWebhook();
  const deleteRoom = useDeleteCaseAlertRoom();
  const test = useTestCaseAlertRoom();
  const inputId = useId();
  const fieldRef = useRef<HTMLInputElement>(null);
  const [editing, setEditing] = useState(false);
  const [url, setUrl] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (editing) fieldRef.current?.focus();
  }, [editing]);
  const has = !!room?.hasWebhook && room.enabled;

  const run = async (what: () => Promise<unknown>, done: string) => {
    setError(null);
    onSaved(null);
    setBusy(true);
    try {
      await what();
      onSaved(done);
      return true;
    } catch (e) {
      setError((e as Error).message || "That did not work. Try again.");
      return false;
    } finally {
      setBusy(false);
    }
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    const value = url.trim();
    if (!value.startsWith(WEBHOOK_PREFIX)) {
      setError(`That isn't a Google Chat webhook URL. It starts with ${WEBHOOK_PREFIX}`);
      return;
    }
    const ok = await run(async () => {
      // The room first (once), then its URL: the URL is write-only and set on
      // a room that exists.
      const id =
        room?.id ?? (await saveRoom.mutateAsync({ ladder: "SME", teamKey: team.key, label: `${team.name} SME`, enabled: true })).id;
      await setWebhook.mutateAsync({ roomId: id, url: value });
    }, `${team.name} Chat room saved.`);
    if (ok) {
      setEditing(false);
      setUrl("");
    }
  };

  return (
    <tr>
      <td>
        <b>{team.name}</b>
        {team.repository ? <div className="cas-sub">{team.repository}</div> : null}
      </td>
      <td>
        {editing ? (
          <form className="cas-url cas-urlform" onSubmit={(e) => void save(e)} noValidate>
            <label htmlFor={inputId} className="cas-sr">
              Google Chat webhook URL for {team.name}
            </label>
            <input
              id={inputId}
              ref={fieldRef}
              type="url"
              placeholder={`${WEBHOOK_PREFIX}v1/spaces/…`}
              value={url}
              autoComplete="off"
              disabled={busy}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? `${inputId}-err` : undefined}
              onChange={(e) => {
                setUrl(e.target.value);
                setError(null);
              }}
            />
            <div className="cas-acts">
              <button type="submit" className="btn sm primary" disabled={!url.trim() || busy}>
                {busy ? "Saving…" : "Save"}
              </button>
              <button
                type="button"
                className="btn sm"
                disabled={busy}
                onClick={() => {
                  setEditing(false);
                  setUrl("");
                  setError(null);
                }}
              >
                Cancel
              </button>
            </div>
          </form>
        ) : has && room ? (
          <>
            <code className="cas-hint">{room.webhookHint}</code>
            {room.lastTestStatus ? (
              <div className="cas-sub">
                Last test: <span className={`cas-test ${room.lastTestStatus}`}>{room.lastTestStatus}</span>
                {room.lastTestAt ? ` · ${when(room.lastTestAt)}` : ""}
              </div>
            ) : null}
          </>
        ) : (
          <span className="cas-sub">Not set · {NO_ROOM}</span>
        )}
        {error ? (
          <div id={`${inputId}-err`} className="cas-sub cas-warn" role="alert">
            {error}
          </div>
        ) : null}
      </td>
      {canEdit ? (
        <td>
          {editing ? null : confirmRemove ? (
            <div className="cas-acts">
              <span className="cas-sub">Remove? Then {NO_ROOM}.</span>
              <button
                type="button"
                className="btn sm danger"
                disabled={busy || !room}
                onClick={() => {
                  if (!room) return;
                  setConfirmRemove(false);
                  void run(() => deleteRoom.mutateAsync(room.id), `${team.name} Chat room removed.`);
                }}
              >
                Remove
              </button>
              <button type="button" className="btn sm" onClick={() => setConfirmRemove(false)}>
                Cancel
              </button>
            </div>
          ) : (
            <div className="cas-acts">
              <button
                type="button"
                className="btn sm"
                disabled={busy || !webhooksEnabled}
                aria-label={`${has ? "Change the Chat room URL of" : "Add a Chat room URL for"} ${team.name}`}
                onClick={() => setEditing(true)}
              >
                {has ? "Change URL" : "Add URL"}
              </button>
              {has && room ? (
                <button
                  type="button"
                  className="btn sm"
                  disabled={busy || test.isPending || !webhooksEnabled}
                  aria-label={`Send a test card to ${team.name}'s Chat room`}
                  onClick={() =>
                    void run(async () => {
                      const r = await test.mutateAsync(room.id);
                      if (r?.lastTestStatus === "failed") throw new Error(`The test card did not reach ${team.name}'s Chat room.`);
                    }, `Test card sent to ${team.name}'s Chat room.`)
                  }
                >
                  {test.isPending ? "Sending…" : "Test"}
                </button>
              ) : null}
              {room ? (
                <button
                  type="button"
                  className="btn sm"
                  disabled={busy}
                  aria-label={`Remove ${team.name}'s Chat room`}
                  onClick={() => setConfirmRemove(true)}
                >
                  Remove
                </button>
              ) : null}
            </div>
          )}
        </td>
      ) : null}
    </tr>
  );
}

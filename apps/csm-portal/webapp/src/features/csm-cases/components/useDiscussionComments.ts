// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import { useMemo, useState } from "react";
import type {
  ProductDiscussionComment,
  ProductDiscussionContent,
  ProductDiscussionDetail,
  ProductDiscussionPendingComment,
} from "@features/csm-cases/types/productWorkItems";
import { composeDiscussionComments } from "@features/csm-cases/utils/productDiscussionTimeline";

type Entry = {
  comment: ProductDiscussionPendingComment;
  /** When the detail response that showed the command DELIVERED arrived (client clock); set once
   * the entry is retained. Unknown when the detail carries no stamp: it is then never dropped by
   * the rule below. */
  deliveredSeenAt?: number;
};
type Entries = Record<string, Entry>;

function sameEntries(a: Entries, b: Entries): boolean {
  const ka = Object.keys(a);
  if (ka.length !== Object.keys(b).length) return false;
  return ka.every(
    (k) =>
      b[k] &&
      a[k].comment.status === b[k].comment.status &&
      a[k].comment.body === b[k].comment.body &&
      a[k].deliveredSeenAt === b[k].deliveredSeenAt,
  );
}

/**
 * The comments of a discussion: the content's comments, then the portal comments GitHub does not
 * have yet (`pendingComments` of the detail, which also carries the optimistic one just added).
 *
 * When a command is delivered the detail stops listing its comment, and the content only has it
 * after its own refetch. The entry is remembered here and shown until the content carries a
 * comment with that command id, so there is neither a gap nor a duplicate. It is dropped when a
 * successful content read that started after the delivery was seen still does not carry it (the
 * comment was deleted on GitHub meanwhile).
 */
export function useDiscussionComments(
  item: ProductDiscussionDetail | null | undefined,
  content: ProductDiscussionContent | undefined,
): ProductDiscussionComment[] {
  const itemId = item?.id;
  const [remembered, setRemembered] = useState<{ id: string | undefined; entries: Entries }>({
    id: itemId,
    entries: {},
  });
  const listed = item?.pendingComments;
  const commands = item?.commands;

  const onGitHub = new Set(
    (content?.conversation ?? []).map((c) => c.commandId).filter((c): c is string => !!c),
  );
  const readStartedAt = content?.clientRequestedAt;
  const previous = remembered.id === itemId ? remembered.entries : {};
  const next: Entries = {};
  for (const p of listed ?? []) {
    if (!onGitHub.has(p.commandId)) next[p.commandId] = { comment: p };
  }
  for (const [commandId, entry] of Object.entries(previous)) {
    if (commandId in next || onGitHub.has(commandId)) continue;
    // No longer listed: keep it only while its command shows as delivered (a cancelled one is gone).
    if (!commands?.some((c) => c.id === commandId && c.status === "DELIVERED")) continue;
    const seenAt = entry.deliveredSeenAt ?? item?.clientReceivedAt;
    // A read that started after the delivery was seen and still lacks the comment: it is gone.
    if (seenAt !== undefined && readStartedAt !== undefined && readStartedAt >= seenAt) continue;
    next[commandId] = { comment: entry.comment, deliveredSeenAt: seenAt };
  }
  if (remembered.id !== itemId || !sameEntries(previous, next)) {
    setRemembered({ id: itemId, entries: next });
  }

  return useMemo(
    () => composeDiscussionComments(content, listed, Object.values(next).map((e) => e.comment)),
    // `next` is rebuilt every render; its content is covered by these inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [content, listed, commands, remembered],
  );
}

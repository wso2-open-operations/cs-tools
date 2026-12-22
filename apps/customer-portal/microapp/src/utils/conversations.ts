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

// Conversation rules, as the webapp decides them
// (webapp/src/features/support/utils/conversationsList.ts and
// webapp/src/features/support/pages/ConversationDetailsPage.tsx).

/**
 * Whether a conversation in this state can be resumed (more messages sent, a
 * case created from it). Exact match only: "Reopened" or "Inactive" must not
 * count. Abandoned, Resolved and Converted are terminal.
 */
export function isConversationResumable(stateLabel?: string | null): boolean {
  const label = stateLabel?.trim().toLowerCase() ?? "";
  return label === "open" || label === "active";
}

/**
 * Whether a conversation message is Novera's rather than a person's: type
 * "bot", or no person's name with an author of novera, agent, system, unknown
 * or none.
 */
export function isConversationBot(message: {
  type?: string | null;
  createdBy?: string | null;
  createdByFirstName?: string | null;
  createdByLastName?: string | null;
}): boolean {
  if ((message.type ?? "").trim().toLowerCase() === "bot") return true;
  const hasHumanName = Boolean(message.createdByFirstName?.trim() || message.createdByLastName?.trim());
  if (hasHumanName) return false;
  const by = (message.createdBy ?? "").trim().toLowerCase();
  return by === "novera" || by === "agent" || by === "system" || by === "" || by === "unknown";
}

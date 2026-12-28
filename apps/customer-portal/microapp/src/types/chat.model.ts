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

export interface Chat {
  id: string;
  number: string;
  description: string;
  count: number;
  createdOn: Date;
  createdBy: string;
  statusId?: string;
  /** The state's label, e.g. "ACTIVE"; decides whether the chat can be resumed. */
  statusLabel?: string;
}

/** One message of a conversation. */
export interface ChatComment {
  id: string;
  content: string;
  createdOn: Date;
  /** "Novera" for Novera's messages, otherwise the author's name. */
  createdBy: string;
  isBot: boolean;
}

export interface Message {
  content: string;
  direction: "outgoing" | "incoming";
  conversationId: string;
  timestamp: Date;
}

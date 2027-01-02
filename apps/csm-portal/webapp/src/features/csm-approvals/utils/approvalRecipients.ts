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

/** The only domains an added recipient may have, as the backend checks them. */
export const COMPANY_EMAIL_DOMAINS = ["@wso2.com", "@choreolabs.com"] as const;

/**
 * At most this many people can be added beyond the approvers; a request sent
 * again starts from the whole saved list, approvers included, so this is the
 * backend's whole-list limit.
 */
export const MAX_EXTRA_RECIPIENTS = 70;

// Dots only separate non-empty parts of the local part, as the backend parser
// (Go net/mail) requires: no leading, trailing or doubled dot.
const SIMPLE_EMAIL = /^[^\s@<>,;.]+(?:\.[^\s@<>,;.]+)*@[^\s@<>,;]+\.[^\s@<>,;]+$/;

/** Whether `value` is a plain address in a company domain. */
export function isCompanyEmail(value: string): boolean {
  const v = value.trim().toLowerCase();
  return SIMPLE_EMAIL.test(v) && COMPANY_EMAIL_DOMAINS.some((d) => v.endsWith(d));
}

/**
 * Why `value` cannot be added to `current`, or "" when it can. Compares
 * ignoring case.
 */
export function extraRecipientProblem(value: string, current: readonly string[]): string {
  const v = value.trim();
  if (!v) return "Type an email address.";
  if (!isCompanyEmail(v)) return "Only @wso2.com and @choreolabs.com addresses can be added.";
  if (current.some((c) => c.toLowerCase() === v.toLowerCase())) return "That address is already added.";
  if (current.length >= MAX_EXTRA_RECIPIENTS) return `You can add at most ${MAX_EXTRA_RECIPIENTS} more people.`;
  return "";
}

/** The most characters of HTML a note to the approvers can hold, as the backend limits it. */
export const MAX_APPROVAL_MESSAGE_LENGTH = 20000;

/** How long the note is, counted in characters as the backend counts them (not UTF-16 units). */
export function approvalMessageLength(message: string): number {
  return Array.from(message).length;
}

/** Whether the note is too long to send; a note is not sent when the email is off. */
export function approvalMessageTooLong(sendEmail: boolean, message: string): boolean {
  return sendEmail && approvalMessageLength(message) > MAX_APPROVAL_MESSAGE_LENGTH;
}

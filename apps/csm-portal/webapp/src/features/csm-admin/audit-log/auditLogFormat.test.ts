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

import { describe, expect, it } from "vitest";
import type { BeAuditLogEntry } from "@api/backend/types";
import {
  auditEntryLinkParams,
  auditFiltersFromParams,
  auditFiltersToParams,
  auditWindowDays,
  auditWindowProblem,
  buildAuditSearchRequest,
  defaultAuditFilters,
  describeAuditValue,
  isWholeRowDelete,
  prettyAuditValue,
  truncateAuditText,
  type AuditFilterState,
} from "@features/csm-admin/audit-log/auditLogFormat";

const filters: AuditFilterState = {
  tableName: "",
  recordId: "",
  fieldName: "",
  action: "",
  createdBy: "",
  fromDate: "2026-11-27",
  toDate: "2026-12-03",
};

describe("defaultAuditFilters", () => {
  it("opens on the last seven UTC days, today included", () => {
    const f = defaultAuditFilters(new Date("2026-12-03T22:30:00Z"));
    expect(f.fromDate).toBe("2026-11-27");
    expect(f.toDate).toBe("2026-12-03");
    expect(auditWindowDays(f.fromDate, f.toDate)).toBe(7);
    expect(f.tableName + f.recordId + f.fieldName + f.createdBy + f.action).toBe("");
  });
});

describe("auditWindowProblem", () => {
  it("accepts a year and refuses more, or an end before the start", () => {
    expect(auditWindowProblem("2026-12-03", "2026-12-03")).toBeNull();
    expect(auditWindowProblem("2025-12-03", "2026-12-03")).toBeNull(); // 366 days, both ends included
    expect(auditWindowProblem("2025-12-02", "2026-12-03")).toMatch(/366/);
    expect(auditWindowProblem("2026-12-04", "2026-12-03")).toMatch(/must not be after/);
    expect(auditWindowProblem("", "2026-12-03")).toMatch(/both dates/);
  });
});

describe("buildAuditSearchRequest", () => {
  it("covers the whole last day, because the end is exclusive server-side", () => {
    const request = buildAuditSearchRequest(filters, 25, "");
    expect(request.filters.from).toBe("2026-11-27T00:00:00.000Z");
    expect(request.filters.to).toBe("2026-12-04T00:00:00.000Z");
    expect(request.pagination).toEqual({ limit: 25 });
  });

  it("sends only the filters that are set, trimmed, and the cursor when there is one", () => {
    const request = buildAuditSearchRequest(
      { ...filters, tableName: " account ", recordId: "  ", action: "DELETE", createdBy: "a@example.com" },
      50,
      "abc",
    );
    expect(request.filters).toMatchObject({ tableName: "account", action: "DELETE", createdBy: "a@example.com" });
    expect(request.filters).not.toHaveProperty("recordId");
    expect(request.filters).not.toHaveProperty("fieldName");
    expect(request.pagination).toEqual({ limit: 50, cursor: "abc" });
  });
});

describe("describeAuditValue", () => {
  it("tells apart nothing, a hidden value and a value", () => {
    expect(describeAuditValue(null).kind).toBe("empty");
    expect(describeAuditValue(undefined).kind).toBe("empty");
    expect(describeAuditValue("[hidden]")).toEqual({ kind: "hidden", text: "hidden" });
    expect(describeAuditValue("Jane")).toEqual({ kind: "text", text: "Jane" });
    expect(describeAuditValue(42)).toEqual({ kind: "text", text: "42" });
    expect(describeAuditValue(false)).toEqual({ kind: "text", text: "false" });
    expect(describeAuditValue({ a: 1 })).toEqual({ kind: "text", text: '{"a":1}' });
  });

  it("keeps an empty string as a value, not as nothing", () => {
    expect(describeAuditValue("").kind).toBe("text");
  });
});

describe("row and text helpers", () => {
  const entry = (fieldName: string): BeAuditLogEntry => ({
    id: "1", createdOn: "2026-12-03T00:00:00Z", schemaName: "public", tableName: "t", recordId: "1", fieldName,
    action: "DELETE", oldValue: null, newValue: null, createdBy: "a", transactionId: 1, requestId: null,
  });

  it("a delete is the one __row__ entry", () => {
    expect(isWholeRowDelete(entry("__row__"))).toBe(true);
    expect(isWholeRowDelete(entry("name"))).toBe(false);
  });

  it("prints JSON and shortens long text", () => {
    expect(prettyAuditValue({ a: 1 })).toBe('{\n  "a": 1\n}');
    expect(prettyAuditValue(undefined)).toBe("null");
    expect(truncateAuditText("short", 10)).toBe("short");
    expect(truncateAuditText("x".repeat(20), 10)).toBe(`${"x".repeat(9)}…`);
  });
});

describe("audit links", () => {
  const now = new Date("2026-12-04T10:00:00Z");

  it("round-trips the filters through a link", () => {
    const filters = { ...defaultAuditFilters(now), tableName: "account", recordId: '["a","b"]', fieldName: "name", action: "DELETE" as const, createdBy: "a@b.c" };
    expect(auditFiltersFromParams(auditFiltersToParams(filters), now)).toEqual(filters);
  });

  it("falls back to the opening filters for what a hand-edited link gets wrong", () => {
    const bad = new URLSearchParams("action=DROP&from=nope&to=2026-12-01&table=%20t%20");
    const filters = auditFiltersFromParams(bad, now);
    expect(filters.action).toBe("");
    expect(filters.tableName).toBe("t");
    expect(filters.fromDate).toBe(defaultAuditFilters(now).fromDate);
    expect(auditFiltersFromParams(new URLSearchParams("from=2026-12-01&to=2026-12-31"), now).toDate).toBe("2026-12-04");
    expect(auditFiltersFromParams(new URLSearchParams("from=2024-01-01&to=2026-12-01"), now).fromDate).toBe(defaultAuditFilters(now).fromDate);
    // A day that does not exist is not rolled over into the next month.
    expect(auditFiltersFromParams(new URLSearchParams("from=2026-02-31&to=2026-03-04"), now).fromDate).toBe(defaultAuditFilters(now).fromDate);
  });

  it("links one entry over the day it was written", () => {
    const params = auditEntryLinkParams({
      id: "e1", createdOn: "2026-12-04T23:59:59Z", schemaName: "public", tableName: "account", recordId: "42",
      fieldName: "__row__", action: "DELETE", oldValue: {}, newValue: null, createdBy: "x", transactionId: 1,
    } as BeAuditLogEntry);
    expect(Object.fromEntries(params)).toEqual({
      table: "account", record: "42", field: "__row__", action: "DELETE", from: "2026-12-04", to: "2026-12-04", entry: "e1",
    });
  });
});

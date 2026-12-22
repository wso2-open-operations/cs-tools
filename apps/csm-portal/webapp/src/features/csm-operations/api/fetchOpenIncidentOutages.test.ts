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

import { describe, expect, it, vi } from "vitest";
import { fetchOpenIncidentOutages } from "@features/csm-operations/api/fetchOpenIncidentOutages";

const row = (n: number): { id: string } => ({ id: `outage-${n}` });

describe("fetchOpenIncidentOutages", () => {
  it("reads every page, not just the first", async () => {
    const post = vi
      .fn()
      .mockResolvedValueOnce({ outages: Array.from({ length: 50 }, (_, i) => row(i)), total: 51 })
      .mockResolvedValueOnce({ outages: [row(50)], total: 51 });
    const outages = await fetchOpenIncidentOutages({ post } as never, "inc-1");

    expect(outages).toHaveLength(51);
    expect(post).toHaveBeenCalledTimes(2);
    expect(post.mock.calls[1][1].pagination).toEqual({ offset: 50, limit: 50 });
  });

  it("looks back past the default six months, for open outages only", async () => {
    const post = vi.fn().mockResolvedValue({ outages: [], total: 0 });
    await fetchOpenIncidentOutages({ post } as never, "inc-1");
    expect(post.mock.calls[0][1].filters).toMatchObject({
      incidentIds: ["inc-1"],
      statuses: ["in_progress"],
      beginFrom: "2000-01-01 00:00:00",
    });
  });

  it("throws rather than return a list it could not read in full", async () => {
    const post = vi.fn().mockResolvedValue({ outages: [row(1)], total: 100000 });
    await expect(fetchOpenIncidentOutages({ post } as never, "inc-1")).rejects.toThrow();
  });
});

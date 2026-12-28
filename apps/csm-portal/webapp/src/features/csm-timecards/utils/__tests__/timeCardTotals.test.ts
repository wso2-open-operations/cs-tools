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

import { describe, expect, it } from "vitest";
import {
  emptyBreakdown,
  hasLoggedTime,
  timeCardDraftErrors,
  totalMinutes,
} from "@features/csm-timecards/utils/timeCardTotals";
import {
  MAX_MINUTES_PER_TIME_CARD,
  WORK_LOG_MAX,
} from "@features/csm-timecards/constants/timeCardConstants";

describe("timeCardTotals", () => {
  it("emptyBreakdown is all zeros and sums to 0", () => {
    expect(totalMinutes(emptyBreakdown())).toBe(0);
    expect(hasLoggedTime(emptyBreakdown())).toBe(false);
  });

  it("sums activity buckets", () => {
    expect(
      totalMinutes({
        analysisDebugging: 15,
        reproduce: 90,
        settingUp: 20,
        providingSolution: 30,
        answering: 0,
      }),
    ).toBe(155);
  });

  it("detects logged time", () => {
    expect(hasLoggedTime({ ...emptyBreakdown(), answering: 15 })).toBe(true);
  });

  describe("timeCardDraftErrors", () => {
    const valid = {
      date: "2026-06-27",
      breakdown: { ...emptyBreakdown(), analysisDebugging: 60 },
      workLogComment: "Investigated root cause.",
      approverIds: ["lead-1"],
    };

    it("passes a complete draft", () => {
      expect(timeCardDraftErrors(valid)).toEqual({});
    });

    it("flags every missing required field", () => {
      const errors = timeCardDraftErrors({
        date: "",
        breakdown: emptyBreakdown(),
        workLogComment: "   ",
        approverIds: undefined,
      });
      expect(errors.date).toBeDefined();
      expect(errors.minutes).toBeDefined();
      expect(errors.workLogComment).toBeDefined();
      expect(errors.approver).toBeDefined();
    });

    // Regression: a card's approvers list is optional, and on an edit the
    // approver is read-only and never sent. Requiring it there made the form
    // permanently invalid, which disabled Save and blocked the edit entirely.
    it("does not require an approver when requireApprover is false", () => {
      const errors = timeCardDraftErrors({
        ...valid,
        approverIds: undefined,
        requireApprover: false,
      });
      expect(errors.approver).toBeUndefined();
      expect(errors).toEqual({});
    });

    it("rejects an empty approver list but accepts several", () => {
      expect(timeCardDraftErrors({ ...valid, approverIds: [] }).approver).toBeDefined();
      expect(timeCardDraftErrors({ ...valid, approverIds: ["lead-1", "lead-2"] })).toEqual({});
    });

    it("still requires an approver by default", () => {
      const errors = timeCardDraftErrors({ ...valid, approverIds: undefined });
      expect(errors.approver).toBeDefined();
    });

    it("flags a work log comment over WORK_LOG_MAX", () => {
      const errors = timeCardDraftErrors({
        ...valid,
        workLogComment: "a".repeat(WORK_LOG_MAX + 1),
      });
      expect(errors.workLogComment).toBeDefined();
    });

    it("flags an untouched rich-text editor's empty-looking HTML as blank", () => {
      const errors = timeCardDraftErrors({
        ...valid,
        workLogComment: "<p><br></p>",
      });
      expect(errors.workLogComment).toBeDefined();
    });

    it("accepts real HTML content from the rich-text editor", () => {
      const errors = timeCardDraftErrors({
        ...valid,
        workLogComment: "<p>Investigated <strong>root cause</strong>.</p>",
      });
      expect(errors.workLogComment).toBeUndefined();
    });

    it("flags a total over 8 hours (480 minutes)", () => {
      const errors = timeCardDraftErrors({
        ...valid,
        breakdown: {
          ...emptyBreakdown(),
          analysisDebugging: 200,
          reproduce: 150,
          settingUp: 100,
          providingSolution: 40,
        },
      });
      expect(errors.minutes).toBe(
        "Total logged time cannot exceed 8 hours (480 minutes) per time card.",
      );
    });

    it("accepts a total at exactly the 8-hour cap", () => {
      const errors = timeCardDraftErrors({
        ...valid,
        breakdown: {
          ...emptyBreakdown(),
          analysisDebugging: MAX_MINUTES_PER_TIME_CARD,
        },
      });
      expect(errors.minutes).toBeUndefined();
    });
  });
});

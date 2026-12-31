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
import { getResponseReferenceId } from "@utils/correlationId";

const respond = (headers: Record<string, string>): Response =>
  new Response(null, { status: 500, headers });

describe("getResponseReferenceId", () => {
  it("prefers the correlation ID the backend echoed", () => {
    const response = respond({
      "X-CSM-Correlation-ID": "cp-echoed",
      "CF-Ray": "0123456789abcdef-SIN",
    });
    expect(getResponseReferenceId(response, "cp-sent")).toBe("cp-echoed");
  });

  it("uses the Cloudflare ray ID when the backend echoed nothing", () => {
    const response = respond({ "CF-Ray": "0123456789abcdef-SIN" });
    expect(getResponseReferenceId(response, "cp-sent")).toBe("0123456789abcdef-SIN");
  });

  it("falls back to the ID the client sent when neither header is readable", () => {
    expect(getResponseReferenceId(respond({}), "cp-sent")).toBe("cp-sent");
  });

  it("ignores blank header values", () => {
    const response = respond({ "X-CSM-Correlation-ID": " ", "CF-Ray": " " });
    expect(getResponseReferenceId(response, "cp-sent")).toBe("cp-sent");
  });

  it("is undefined when there is no header and no sent ID", () => {
    expect(getResponseReferenceId(respond({}))).toBeUndefined();
  });
});

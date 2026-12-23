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
import { envProductsOf, productLabel } from "./products";

describe("productLabel", () => {
  it("joins the name and version, as the create form labels a product", () => {
    expect(productLabel({ name: "WSO2 API Manager", version: "4.2.0" })).toBe("WSO2 API Manager 4.2.0");
  });

  it("gives the name alone when the version is unknown", () => {
    expect(productLabel({ name: "WSO2 API Manager" })).toBe("WSO2 API Manager");
    expect(productLabel({ name: "WSO2 API Manager", version: " " })).toBe("WSO2 API Manager");
  });
});

describe("envProductsOf", () => {
  it("lists each deployment's product labels once", () => {
    expect(
      envProductsOf(
        [{ name: "Production" }, { name: "Staging" }],
        [
          [
            { name: "APIM", version: "4.2.0" },
            { name: "APIM", version: "4.2.0" },
            { name: "APIM", version: "4.3.0" },
          ],
          undefined,
        ],
      ),
    ).toEqual({ Production: ["APIM 4.2.0", "APIM 4.3.0"], Staging: [] });
  });
});

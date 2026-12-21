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

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import ListFiltersPanel from "@components/list-view/ListFiltersPanel";

describe("ListFiltersPanel", () => {
  it("renders filter field from definitions", () => {
    render(
      <ListFiltersPanel
        filterDefinitions={[
          { id: "status", filterKey: "statusIds", metadataKey: "statuses", multiSelect: true },
        ]}
        filters={{}}
        resolveOptions={() => [{ label: "Open", value: "open" }]}
        onFilterChange={() => {}}
      />,
    );
    // An outlined Select repeats its label in a hidden legend, so match the
    // labelled control rather than the bare text.
    expect(screen.getByRole("combobox", { name: "Status" })).toBeInTheDocument();
  });
});

// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import AsyncEntityMultiSelect from "@components/AsyncEntityMultiSelect";
import AsyncEntitySelect from "@components/AsyncEntitySelect";

const useSearch = () => ({ data: [] as string[], isFetching: false, isError: false });
const identity = (value: string) => value;

describe("search pickers", () => {
  it("caps the single picker input at 200 characters", () => {
    render(
      <AsyncEntitySelect<string>
        id="single"
        label="Person"
        value=""
        onChange={() => {}}
        useSearch={useSearch}
        getId={identity}
        getLabel={identity}
      />,
    );
    expect(screen.getByRole("combobox").getAttribute("maxlength")).toBe("200");
  });

  it("caps the multi picker input at 200 characters", () => {
    render(
      <AsyncEntityMultiSelect<string>
        id="multi"
        label="People"
        values={[]}
        onChange={() => {}}
        useSearch={useSearch}
        getId={identity}
        getLabel={identity}
      />,
    );
    expect(screen.getByRole("combobox").getAttribute("maxlength")).toBe("200");
  });
});

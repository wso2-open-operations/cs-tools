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

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { BeDeployment } from "@api/backend/types";
import CreateDeploymentDialog from "@features/csm-projects/components/CreateDeploymentDialog";
import EditDeploymentDialog from "@features/csm-projects/components/EditDeploymentDialog";

const deployment = { id: "00000000-0000-0000-0000-000000000001", name: "Example" } as BeDeployment;

function expectWithinColumnSize(): void {
  for (const label of [/^Name/, /^Description/]) {
    const max = Number(screen.getByRole("textbox", { name: label }).getAttribute("maxlength"));
    expect(max).toBeGreaterThan(0);
    expect(max).toBeLessThanOrEqual(255);
  }
}

describe("deployment dialogs", () => {
  it("limits the create inputs to what can be saved", () => {
    render(<CreateDeploymentDialog projectId="p" isSaving={false} onClose={() => {}} onCreate={() => {}} />);
    expectWithinColumnSize();
  });

  it("limits the edit inputs to what can be saved", () => {
    render(<EditDeploymentDialog deployment={deployment} isSaving={false} onClose={() => {}} onSave={() => {}} />);
    expectWithinColumnSize();
  });
});

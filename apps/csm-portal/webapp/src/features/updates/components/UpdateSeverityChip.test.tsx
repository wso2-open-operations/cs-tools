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
import "@testing-library/jest-dom/vitest";
import UpdateSeverityChip from "@features/updates/components/UpdateSeverityChip";

describe("UpdateSeverityChip", () => {
  it("renders the severity label", () => {
    render(<UpdateSeverityChip severity="High" />);
    expect(screen.getByText("High")).toBeInTheDocument();
    expect(screen.getByLabelText("Severity: High")).toBeInTheDocument();
  });

  it("renders an unknown severity neutrally without crashing", () => {
    render(<UpdateSeverityChip severity="Weird" />);
    expect(screen.getByText("Weird")).toBeInTheDocument();
  });

  it("renders nothing for empty or missing severity", () => {
    const { container, rerender } = render(<UpdateSeverityChip severity="  " />);
    expect(container).toBeEmptyDOMElement();
    rerender(<UpdateSeverityChip severity={null} />);
    expect(container).toBeEmptyDOMElement();
  });
});

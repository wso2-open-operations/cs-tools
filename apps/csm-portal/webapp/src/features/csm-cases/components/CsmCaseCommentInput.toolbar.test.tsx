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
import { beforeAll, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

vi.mock("@api/backend/client", () => {
  const api = { post: vi.fn() };
  return { useBackendApi: () => api };
});
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: null }),
}));
vi.mock("@features/csm-cases/api/entityAttachments", () => ({
  uploadEntityAttachment: vi.fn(),
  entityAttachmentErrorMessage: (err: unknown, fallback: string) =>
    err instanceof Error ? err.message : fallback,
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn(), clearError: vi.fn(), showErrorBanner: vi.fn() }),
}));
vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ warn: vi.fn(), error: vi.fn(), info: vi.fn(), debug: vi.fn() }),
}));

import CsmCaseCommentInput from "@features/csm-cases/components/CsmCaseCommentInput";

beforeAll(() => {
  if (!Range.prototype.getBoundingClientRect) {
    Range.prototype.getBoundingClientRect = () =>
      ({ x: 0, y: 0, width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 }) as DOMRect;
  }
  if (!Range.prototype.getClientRects) {
    Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  }
});

describe("CsmCaseCommentInput — real editor toolbar", () => {
  it("keeps the full HTML toolbar, attachments and the HTML source switch", () => {
    render(<CsmCaseCommentInput onSubmit={vi.fn()} />);
    expect(screen.getByRole("button", { name: "Underline" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Align Left" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Attach File" })).toBeInTheDocument();
    expect(screen.getByText("HTML source")).toBeInTheDocument();
  });
});

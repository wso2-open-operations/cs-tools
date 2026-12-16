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

import { render, screen, fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import AttachmentListItem from "@case-details-attachments/AttachmentListItem";
import type { CaseAttachment } from "@features/support/types/cases";
import { formatDateTime } from "@features/support/utils/support";

const mockAttachment: CaseAttachment = {
  id: "att-1",
  name: "screenshot.png",
  type: "image/png",
  size: 102400,
  sizeBytes: "102400",
  createdBy: "user@example.com",
  createdOn: "2026-02-13 10:00:00",
  downloadUrl: "https://example.com/download/att-1",
};

function renderItem(
  att = mockAttachment,
  onDownload = vi.fn(),
  isDownloadLoading = false,
) {
  // The item fetches its image preview through a query hook (disabled until expanded).
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <ThemeProvider theme={createTheme()}>
        <AttachmentListItem
          attachment={att}
          onDownload={onDownload}
          isDownloadLoading={isDownloadLoading}
        />
      </ThemeProvider>
    </QueryClientProvider>,
  );
}

describe("AttachmentListItem", () => {
  it("should render attachment name and meta", () => {
    renderItem();
    expect(screen.getByText("screenshot.png")).toBeInTheDocument();
    expect(screen.getByText(/100 KB/)).toBeInTheDocument();
    expect(
      screen.getByText(/Uploaded by user@example.com/),
    ).toBeInTheDocument();
    // The row shows the created time through formatDateTime (since 66f799ddd), not the raw API string.
    expect(
      screen.getByText(formatDateTime(mockAttachment.createdOn)),
    ).toBeInTheDocument();
  });

  it("should call onDownload when Download button is clicked", () => {
    const onDownload = vi.fn();
    renderItem(mockAttachment, onDownload);
    fireEvent.click(screen.getByRole("button", { name: /download/i }));
    expect(onDownload).toHaveBeenCalledWith(mockAttachment);
  });

  it("should show progress on download button when isDownloadLoading", () => {
    renderItem(mockAttachment, vi.fn(), true);
    expect(
      document.querySelector(".MuiCircularProgress-root"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /download/i })).toBeDisabled();
  });
});

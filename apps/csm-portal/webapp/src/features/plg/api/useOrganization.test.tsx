import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

import { queryKeys, useOrganization } from "./hooks";

const getMock = vi.fn();
vi.mock("./client", () => ({ usePlgApi: () => ({ get: getMock }) }));

describe("useOrganization", () => {
  it("seeds the detail under the Cloud id, so settling on it neither blanks nor refetches", async () => {
    getMock.mockResolvedValue({ id: "org-1", moesifCompanyId: "cloud-1", platformCards: [] });
    const client = new QueryClient();
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    renderHook(() => useOrganization("org-1"), { wrapper });
    await waitFor(() => expect(client.getQueryData(queryKeys.organization("cloud-1"))).toBeDefined());

    // The redirect mounts the hook under the Cloud id: data is there at once, with no second request.
    const second = renderHook(() => useOrganization("cloud-1"), { wrapper });
    expect(second.result.current.isPending).toBe(false);
    expect(second.result.current.data?.id).toBe("org-1");
    expect(getMock).toHaveBeenCalledTimes(1);
  });
});

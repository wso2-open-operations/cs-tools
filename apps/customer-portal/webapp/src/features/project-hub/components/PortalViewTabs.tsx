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

import { Box, Tab, Tabs } from "@wso2/oxygen-ui";
import { useQueryClient } from "@tanstack/react-query";
import { useSyncExternalStore, type JSX } from "react";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import {
  getStoredPortalView,
  setStoredPortalView,
  subscribeToPortalView,
  type PortalView,
} from "@utils/portalView";

const VIEW_LABELS: Record<PortalView, string> = {
  my: "My projects",
  all: "All projects",
  owned: "All projects",
};

/**
 * Lets an internal user switch between the projects they are a contact of and
 * every project (staff), or, read only, the projects of the accounts they own (an account owner, whose tab is also labelled All projects). Renders nothing for anyone who has a single view.
 *
 * @returns {JSX.Element | null} The tab bar, or null when there is nothing to pick.
 */
export default function PortalViewTabs(): JSX.Element | null {
  const { data: userDetails } = useGetUserDetails();
  const queryClient = useQueryClient();
  const storedView = useSyncExternalStore(subscribeToPortalView, getStoredPortalView);

  const views = userDetails?.portalViews ?? [];
  if (views.length < 2) return null;

  const view = storedView && views.includes(storedView) ? storedView : "my";

  const handleChange = (_: unknown, next: PortalView) => {
    if (next === view) return;
    setStoredPortalView(next);
    // Cached data belongs to the other view, so refetch everything but the user.
    void queryClient.resetQueries({
      predicate: (query) => query.queryKey[0] !== "userDetails",
    });
  };

  return (
    <Box sx={{ flexShrink: 0, display: "flex", justifyContent: "center", pt: 1 }}>
      <Tabs value={view} onChange={handleChange} aria-label="Project view">
        {views.map((v) => (
          <Tab key={v} value={v} label={VIEW_LABELS[v]} />
        ))}
      </Tabs>
    </Box>
  );
}

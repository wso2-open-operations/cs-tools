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

import { Tab, Tabs } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import {
  setProjectsView,
  useProjectsView,
  type ProjectsView,
} from "@features/project-hub/utils/projectsView";

/**
 * "My projects" / "All projects" for staff. My projects are the ones they are a
 * contact of, where they act as the customer; All projects adds the rest, where
 * they keep their staff privileges. An account owner outside the staff groups
 * gets "Owned projects" instead: the projects of the accounts they own, read
 * only. Renders nothing for anyone else.
 */
export default function ProjectViewTabs(): JSX.Element | null {
  const { view, canChoose } = useProjectsView();
  const { data } = useGetUserDetails();
  if (!canChoose) return null;
  const allLabel = data?.isReadOnly === true ? "Owned projects" : "All projects";
  return (
    <Tabs
      aria-label="Project view"
      onChange={(_, value: ProjectsView) => setProjectsView(value)}
      sx={{ px: 2 }}
      value={view}
    >
      <Tab label="My projects" value="mine" />
      <Tab label={allLabel} value="all" />
    </Tabs>
  );
}

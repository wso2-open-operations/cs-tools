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

// Usage & Metrics with a second tab listing subscription-file downloads.
import { useState, type JSX, type SyntheticEvent } from "react";
import { Box, Button, Tab, Tabs, Tooltip } from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import { useLocation } from "react-router";
import { useNavTransition } from "@hooks/useNavTransition";
import UsageMetricsPage from "@features/csm-usage-metrics/pages/UsageMetricsPage";
import { SubscriptionDownloadsTab } from "@features/csm-usage-metrics/components/SubscriptionDownloadsTab";
import { readBackTarget } from "@features/csm-usage-metrics/utils/usageMetricsLink";

// Tabs reads `value` off its direct children; a Tooltip wrapper has to carry it too.
const TAB_VALUE_PROPS = { usage: { value: "usage" }, downloads: { value: "downloads" } };

export default function UsageMetricsTabsPage(): JSX.Element {
  const [tab, setTab] = useState<"usage" | "downloads">("usage");
  // Back returns to the page that linked here (a dashboard's project list), with that
  // page's own state restored; none when this page was opened directly. It is the first
  // thing on the page, above the tabs, so it stays on both tabs.
  const location = useLocation();
  const navigate = useNavTransition();
  const backTarget = readBackTarget(location.state);
  return (
    <Box>
      {backTarget && (
        <Box sx={{ px: 3, pt: 3 }}>
          <Button
            variant="text"
            size="small"
            startIcon={<ArrowLeft size={16} />}
            onClick={() => navigate(backTarget.from, { state: backTarget.parentState })}
          >
            Back
          </Button>
        </Box>
      )}
      <Tabs
        value={tab}
        onChange={(_: SyntheticEvent, v: "usage" | "downloads") => setTab(v)}
        sx={{ px: 3, borderBottom: 1, borderColor: "divider" }}
      >
        {/* The Tooltip wraps the Tab itself so keyboard focus on the tab shows it too.
            Tabs reads `value` from its direct children, so it is repeated on the Tooltip,
            which forwards it (and the props Tabs injects) on to the Tab. `value` is not
            part of TooltipProps, so it is passed as a spread to satisfy the type checker. */}
        <Tooltip
          {...TAB_VALUE_PROPS.usage}
          title="Projects that have submitted usage metrics."
          placement="top"
          describeChild
        >
          <Tab label="Usage" value="usage" sx={{ textTransform: "none" }} />
        </Tooltip>
        <Tooltip
          {...TAB_VALUE_PROPS.downloads}
          title="Shows each project and whether its license file has been downloaded."
          placement="top"
          describeChild
        >
          <Tab label="License Download Summary" value="downloads" sx={{ textTransform: "none" }} />
        </Tooltip>
      </Tabs>
      {tab === "usage" ? (
        <UsageMetricsPage />
      ) : (
        <Box sx={{ p: 3 }}>
          <SubscriptionDownloadsTab />
        </Box>
      )}
    </Box>
  );
}

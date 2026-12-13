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

// Usage & Metrics with a second tab listing subscription-file downloads.
import { useState, type JSX, type SyntheticEvent } from "react";
import { Box, Tab, Tabs } from "@wso2/oxygen-ui";
import UsageMetricsPage from "@features/csm-usage-metrics/pages/UsageMetricsPage";
import { SubscriptionDownloadsTab } from "@features/csm-usage-metrics/components/SubscriptionDownloadsTab";

export default function UsageMetricsTabsPage(): JSX.Element {
  const [tab, setTab] = useState<"usage" | "downloads">("usage");
  return (
    <Box>
      <Tabs
        value={tab}
        onChange={(_: SyntheticEvent, v: "usage" | "downloads") => setTab(v)}
        sx={{ px: 3, borderBottom: 1, borderColor: "divider" }}
      >
        <Tab label="Usage" value="usage" sx={{ textTransform: "none" }} />
        <Tab label="Subscription downloads" value="downloads" sx={{ textTransform: "none" }} />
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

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

import { Alert } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import type { SmartLinkedIncident } from "@features/csm-operations/utils/smartIncidents";

/**
 * The warning shown before a smart incident is resolved: entity-service resolves every open incident its alerts
 * raised with it (the child-incident cascade), so the person is told which ones first. Nothing when there are none.
 */
export default function SmartIncidentResolveWarning({
  linked,
}: {
  linked: SmartLinkedIncident[];
}): JSX.Element | null {
  if (linked.length === 0) return null;
  const noun = linked.length === 1 ? "incident" : "incidents";
  return (
    <Alert severity="warning" data-testid="smart-resolve-warning">
      This is a smart incident. Resolving it also resolves all {linked.length} open {noun} linked to it:{" "}
      {linked.map((i) => i.number).join(", ")}. They get this resolution code and notes.
    </Alert>
  );
}

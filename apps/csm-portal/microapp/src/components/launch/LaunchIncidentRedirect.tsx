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

import { useEffect } from "react";
import { useNavigate } from "react-router-dom";
import { getLaunchData } from "@components/microapp-bridge";
import { incidents } from "@src/services/incidents";
import { incidentFromLaunchData } from "@utils/incidentAssign";
import { Logger } from "@utils/logger";

// Opens the incident the super app launched this micro app for — the "View incident" action on a
// CSM incident notification passes `{ incidentId }` as launch data. Renders nothing; without
// launch data the app starts on its usual home page.
export function LaunchIncidentRedirect() {
  const navigate = useNavigate();

  useEffect(() => {
    let cancelled = false;

    getLaunchData((data) => {
      const target = incidentFromLaunchData(data);
      if (!target) return;

      const open = (id: string) => {
        if (!cancelled) navigate(`/operations/incidents/${id}`);
      };

      if (target.kind === "id") {
        open(target.id);
        return;
      }
      incidents
        .findIdByNumber(target.number)
        .then((id) => {
          if (id) open(id);
          else Logger.warn("Launch data names an incident that was not found", { number: target.number });
        })
        .catch((error) => Logger.warn("Failed to look up the incident from launch data", error));
    });

    return () => {
      cancelled = true;
    };
  }, [navigate]);

  return null;
}

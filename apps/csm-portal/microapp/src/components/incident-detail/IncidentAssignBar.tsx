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

import { useState } from "react";
import { Button, Chip, Stack, Typography } from "@wso2/oxygen-ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { incidents } from "@src/services/incidents";
import { users } from "@src/services/users";
import type { IncidentDetail } from "@src/types";
import { toApiError } from "@utils/ApiError";
import { assignToMePlan, isIncidentEditor } from "@utils/incidentAssign";
import { stripStaffNameMarker } from "@utils/staffNameMarker";

// "Assign to me" for an incident, the step an on-call engineer takes after opening the incident
// from its notification. Claims the incident the way the webapp does (assignee = caller, NEW →
// IN_PROGRESS); an incident someone else already has is shown as theirs, never taken over.
export function IncidentAssignBar({ id, incident }: { id: string; incident: IncidentDetail }) {
  const queryClient = useQueryClient();
  const { data: me } = useQuery(users.me());
  const [isAssigning, setIsAssigning] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!me?.id) return null;
  const plan = assignToMePlan(incident, me.id);

  const refresh = async (): Promise<void> => {
    await queryClient.invalidateQueries({ queryKey: ["incident", id] });
    void queryClient.invalidateQueries({ queryKey: ["incidents"] });
  };

  const handleAssign = async (): Promise<void> => {
    setIsAssigning(true);
    setError(null);
    try {
      // Re-read first: another on-call engineer may have picked it up since this page loaded, and
      // the PATCH itself would overwrite their assignment.
      const latest = await queryClient.fetchQuery({ ...incidents.get(id), staleTime: 0 });
      const latestPlan = assignToMePlan(latest, me.id as string);
      if (latestPlan.kind === "assign") await incidents.patch(id, latestPlan.payload);
      await refresh();
    } catch (err) {
      setError(toApiError(err, "Could not assign the incident to you. Please try again.").message);
    } finally {
      setIsAssigning(false);
    }
  };

  if (plan.kind === "finished") return null;

  if (plan.kind === "mine") {
    return <Chip size="small" color="success" label="Assigned to you" sx={{ alignSelf: "flex-start" }} />;
  }

  if (plan.kind === "taken") {
    const name = stripStaffNameMarker(plan.assigneeName) || "another engineer";
    return (
      <Typography variant="body2" color="text.secondary">
        Already picked up by {name}
      </Typography>
    );
  }

  if (!isIncidentEditor(me.roles)) return null;

  return (
    <Stack gap={0.5}>
      <Button
        variant="contained"
        disabled={isAssigning}
        onClick={() => void handleAssign()}
        sx={{ borderRadius: 999, alignSelf: "flex-start" }}
      >
        {isAssigning ? "Assigning…" : "Assign to me"}
      </Button>
      {error && (
        <Typography variant="caption" color="error.main">
          {error}
        </Typography>
      )}
    </Stack>
  );
}

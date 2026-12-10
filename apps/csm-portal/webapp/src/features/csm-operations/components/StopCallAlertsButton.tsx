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

import { Button } from "@wso2/oxygen-ui";
import { BellOff } from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX } from "react";
import { useIsCaseTabVisible } from "@context/case-tabs/CaseTabVisibilityContext";
import { useCallAlertStopPermission, type CallAlertTargetType } from "@features/csm-operations/api/useCallAlertStops";
import CallAlertsPermissionError from "@features/csm-operations/components/CallAlertsPermissionError";
import StopCallAlertsDialog from "@features/csm-operations/components/StopCallAlertsDialog";

interface StopCallAlertsButtonProps {
  targetType: CallAlertTargetType;
  targetId: string | null | undefined;
  noun: string;
}

/**
 * "Stop call alerts" for a record's header; renders nothing unless the caller may stop calls.
 * A failed permission check (not a refusal) keeps the button unavailable and shows a retry.
 * The dialog portals outside the page, so a kept-alive case tab that goes into the
 * background would leave it over the tab now in front, still aimed at this record:
 * it closes when this tab stops being the visible one (a routed page always is).
 */
export default function StopCallAlertsButton({ targetType, targetId, noun }: StopCallAlertsButtonProps): JSX.Element | null {
  const { data: canStop, isError, refetch } = useCallAlertStopPermission();
  const [open, setOpen] = useState(false);
  const visible = useIsCaseTabVisible();
  const [lastVisible, setLastVisible] = useState(visible);
  if (lastVisible !== visible) {
    setLastVisible(visible);
    if (!visible) setOpen(false);
  }
  if (isError) {
    return (
      <CallAlertsPermissionError
        message="We couldn't check whether you may stop call alerts."
        onRetry={() => void refetch()}
      />
    );
  }
  if (!canStop || !targetId) return null;
  return (
    <>
      <Button
        variant="outlined"
        size="small"
        className="csm-print-hide"
        startIcon={<BellOff size={14} />}
        onClick={() => setOpen(true)}
      >
        Stop call alerts
      </Button>
      {open && visible && (
        <StopCallAlertsDialog targetType={targetType} targetId={targetId} noun={noun} onClose={() => setOpen(false)} />
      )}
    </>
  );
}

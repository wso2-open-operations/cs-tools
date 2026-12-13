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

import { Alert, Button } from "@wso2/oxygen-ui";
import type { JSX } from "react";

/**
 * Shown when the "may you stop call alerts" check itself failed (an outage, not
 * a refusal): the failure is not a "no", so the user can try again.
 */
export default function CallAlertsPermissionError({
  message = "We couldn't check whether you may see call alerts.",
  onRetry,
}: {
  message?: string;
  onRetry: () => void;
}): JSX.Element {
  return (
    <Alert
      severity="error"
      action={
        <Button color="inherit" size="small" onClick={onRetry}>
          Try again
        </Button>
      }
    >
      {message}
    </Alert>
  );
}

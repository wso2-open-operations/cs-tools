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

import { Box, Button, Link, Stack, Typography } from "@wso2/oxygen-ui";
import { RefreshCw } from "@wso2/oxygen-ui-icons-react";
import { useId, type JSX } from "react";
import warningIllustration from "@assets/access-control/project-suspended.svg";
import TrackingIdCopy from "@components/error/TrackingIdCopy";
import {
  PROJECT_HUB_ERROR_DETAIL,
  PROJECT_HUB_ERROR_RETRY_LABEL,
  PROJECT_HUB_ERROR_SUPPORT_EMAIL,
  PROJECT_HUB_ERROR_SUPPORT_PREFIX,
  PROJECT_HUB_ERROR_TITLE,
} from "@features/project-hub/constants/projectHubConstants";

interface ProjectHubLoadErrorProps {
  error?: unknown;
  /** Re-runs the request that failed. */
  onRetry?: () => void;
}

/**
 * "Something went wrong" state for the project hub: a small alert icon, the
 * message, a retry button, then the support contact and tracking ID.
 *
 * @param {ProjectHubLoadErrorProps} props - The failed request's error and retry handler.
 * @returns {JSX.Element} The error state.
 */
export default function ProjectHubLoadError({
  error,
  onRetry,
}: ProjectHubLoadErrorProps): JSX.Element {
  const headingId = useId();

  return (
    <Stack
      component="section"
      aria-labelledby={headingId}
      spacing={3}
      alignItems="center"
      sx={{ maxWidth: 600, px: 3, py: 4, textAlign: "center" }}
    >
      <Box
        component="img"
        src={warningIllustration}
        alt=""
        aria-hidden
        data-testid="project-hub-error-illustration"
        sx={{ width: { xs: 180, sm: 240 }, height: "auto" }}
      />

      <Stack spacing={1.5} role="alert">
        <Typography id={headingId} component="h1" variant="h4" sx={{ fontWeight: 600, fontSize: { xs: "1.75rem", sm: "2.25rem" } }}>
          {PROJECT_HUB_ERROR_TITLE}
        </Typography>
        <Typography variant="body1" color="text.secondary" sx={{ fontSize: "1.125rem" }}>
          {PROJECT_HUB_ERROR_DETAIL}
        </Typography>
      </Stack>

      {onRetry && (
        <Button variant="contained" size="large" startIcon={<RefreshCw size={16} />} onClick={onRetry}>
          {PROJECT_HUB_ERROR_RETRY_LABEL}
        </Button>
      )}

      <Stack spacing={1.5} alignItems="center">
        <Typography variant="body1" color="text.secondary">
          {PROJECT_HUB_ERROR_SUPPORT_PREFIX}{" "}
          <Link href={`mailto:${PROJECT_HUB_ERROR_SUPPORT_EMAIL}`}>
            {PROJECT_HUB_ERROR_SUPPORT_EMAIL}
          </Link>
          .
        </Typography>
        <TrackingIdCopy error={error} textVariant="body2" />
      </Stack>
    </Stack>
  );
}

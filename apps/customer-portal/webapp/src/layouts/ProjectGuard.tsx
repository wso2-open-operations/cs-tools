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

import { type JSX, useEffect } from "react";
import { Box, LinearProgress } from "@wso2/oxygen-ui";
import { Outlet } from "react-router";
import useNormalizedIdParam from "@hooks/useNormalizedIdParam";
import useGetProjectDetails from "@api/useGetProjectDetails";
import ApiErrorState from "@components/error/ApiErrorState";
import Error404Page from "@components/error/Error404Page";
import ServerErrorState from "@components/error/ServerErrorState";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import { ApiError, isNotFoundError } from "@utils/ApiError";
import ProjectSuspendedNoticePage from "@/components/access-control/ProjectSuspendedNoticePage";
import { useErrorPageContext } from "@context/error-page/ErrorPageContext";
import { isProjectSuspended } from "@utils/permission";

/**
 * ProjectGuard wraps all routes under `projects/:projectId`.
 *
 * It fetches project details once at the layout boundary. If the API
 * returns an error (400, 401, 403, 404, 5xx, etc.) the guard renders
 * {@link ApiErrorState} instead of the child route. If the project is
 * suspended or its contract has ended, it renders the Project Suspension Notice.
 *
 * @returns {JSX.Element} The child outlet or an error/suspension page.
 */
function ProjectGuardContent(): JSX.Element {
  const projectId = useNormalizedIdParam("projectId");
  const { setIsErrorPageDisplayed, setIsProjectSuspended } =
    useErrorPageContext();

  const { data, error, isLoading, refetch } = useGetProjectDetails(projectId ?? "");
  const { data: me } = useGetUserDetails();
  // contactProjectIds is only present for an internal (WSO2) user. They are a
  // customer on the projects they are a contact of and see no other, so a 404
  // here means "not your project", not a broken link.
  const isInternalUser = Array.isArray(me?.contactProjectIds);

  const hasError = !isLoading && Boolean(error);
  const isSuspended =
    !isLoading && isProjectSuspended(data?.closureState);

  const isErrorPageDisplayed = hasError || isSuspended;

  useEffect(() => {
    setIsErrorPageDisplayed(isErrorPageDisplayed);
  }, [isErrorPageDisplayed, setIsErrorPageDisplayed]);

  useEffect(() => {
    setIsProjectSuspended(isSuspended);
  }, [isSuspended, setIsProjectSuspended]);

  if (isLoading) {
    return (
      <Box
        sx={{
          flex: 1,
          display: "flex",
          justifyContent: "center",
          alignItems: "center",
        }}
      >
        <LinearProgress sx={{ width: "60%", maxWidth: 400 }} />
      </Box>
    );
  }

  if (hasError && isNotFoundError(error) && isInternalUser) {
    return (
      <Box sx={{ py: 4, px: 2 }}>
        <Error404Page
          message={
            "You are not a contact of this project, so the Customer Portal can't show it.\n" +
            "To work on a project you are not a contact of, use the CSM Portal."
          }
          error={error}
        />
      </Box>
    );
  }

  const isServerError =
    error instanceof ApiError && error.status >= 500 && error.status < 600;

  if (hasError && isServerError) {
    return (
      <Box sx={{ py: 4, px: 2, display: "flex", justifyContent: "center" }}>
        <ServerErrorState
          error={error}
          detail="An internal server error prevented this project from loading. Please refresh the page or try again shortly."
          onRetry={refetch ? () => void refetch() : undefined}
        />
      </Box>
    );
  }

  if (hasError) {
    return (
      <Box sx={{ py: 4, px: 2 }}>
        <ApiErrorState
          error={error}
          fallbackMessage="Unable to load project details. Please try again later."
          accessMessage="You don't have access to this project, or it doesn't exist."
          showRecoveryAction
        />
      </Box>
    );
  }

  if (isSuspended) {
    return <ProjectSuspendedNoticePage project={data!} />;
  }

  return <Outlet />;
}

export default function ProjectGuard(): JSX.Element {
  return <ProjectGuardContent />;
}

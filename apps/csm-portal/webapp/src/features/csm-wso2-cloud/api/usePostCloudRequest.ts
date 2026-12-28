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

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { createCloudRequest } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { refreshAfterWrite } from "@features/csm-wso2-cloud/api/refreshAfterWrite";
import type { CloudRequest, NewCloudRequest } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * Raises a request (upgrade, delete, lock, ...) for someone to approve. Nothing
 * changes on the organisation or user until it is approved, except a customer
 * upgrade raised by someone who may approve requests: the backend applies it at
 * once and answers with it approved (or, if it cannot be applied, with the
 * error, the request left pending). So what it changed is refreshed as after an
 * approval.
 */
export function usePostCloudRequest() {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<CloudRequest, Error, NewCloudRequest>({
    mutationFn: (input) => createCloudRequest(api, input),
    onSettled: (result) => refreshAfterWrite(queryClient, result),
  });
}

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

import type { JSX } from "react";
import QueryErrorState from "@components/QueryErrorState";
import { useCurrentUser } from "@context/current-user/CurrentUserContext";

/**
 * Shown by a role-gated route when the profile that carries the roles could
 * not be loaded (see `isProfileLoadFailure`). Still denies the route, but
 * says what happened and offers a retry.
 *
 * @returns The error state.
 */
export default function CurrentUserLoadError(): JSX.Element {
  const { error, refetch } = useCurrentUser();
  return (
    <QueryErrorState
      message="We couldn't check your access because the server returned an error. Please try again shortly."
      error={error}
      onRetry={refetch}
    />
  );
}

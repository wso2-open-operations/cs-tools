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

/* eslint-disable react-refresh/only-export-components -- Provider component and its useXxx hook are colocated per the repo's context idiom (fast-refresh DX only) */

import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  type JSX,
  type ReactNode,
} from "react";
import {
  useGetUsersMe,
  type UsersMeResponse,
} from "@features/settings/api/useGetUsersMe";
import { useScheduleCatalogue } from "@features/csm-team-schedule/api/useTeamSchedule";
import { getPortalAccess } from "@context/current-user/portalAccess";
import { setUserPreferredTimeZone } from "@utils/dateTime";

interface CurrentUserContextType {
  /** The signed-in user's platform profile (`GET /users/me`), once loaded. */
  user: UsersMeResponse | undefined;
  /** True while the initial `/users/me` fetch is in flight. */
  isLoading: boolean;
  /** True if the `/users/me` fetch failed. */
  isError: boolean;
  /** The `/users/me` fetch's error, when `isError` is true (typically an
   * `ApiError` — see `@utils/ApiError`'s `isUnauthorizedError`/
   * `isForbiddenError` for branching on its status). */
  error: Error | null;
  /**
   * Whether the caller is on at least one SME team, read from the schedule
   * catalogue (which the backend narrows to a `product_team` caller's own SME
   * teams). Only asked for such a caller; `undefined` for everyone else and
   * while it loads or if it failed. Feeds `canViewTeamSchedule`.
   */
  smeMembership: boolean | undefined;
  /** Re-runs the `/users/me` fetch (the "Try again" of a failed load). */
  refetch: () => void;
}

const CurrentUserContext = createContext<CurrentUserContextType | undefined>(
  undefined,
);

interface CurrentUserProviderProps {
  children: ReactNode;
}

/**
 * Fetches the signed-in user's platform profile (`GET /users/me`) **once** and
 * makes it available app-wide via {@link useCurrentUser}. Mounted inside the
 * auth boundary (AuthGuard), so the call fires a single time per session after
 * sign-in — the IdP-issued claims (email, name) come from the ID token via
 * `useIdTokenClaims`; this is the platform-owned counterpart (UUID, phone, …).
 *
 * Components must read the current user through `useCurrentUser()` rather than
 * calling `useGetUsersMe()` ad hoc, so `/users/me` is not re-issued per feature.
 */
export function CurrentUserProvider({
  children,
}: CurrentUserProviderProps): JSX.Element {
  const { data, isLoading, isError, error, refetch } = useGetUsersMe();

  // Seed the app-wide preferred-timezone store (used for view-only date
  // formatting) from the profile, so dates render in the user's own zone.
  useEffect(() => {
    setUserPreferredTimeZone(data?.timeZone);
  }, [data?.timeZone]);

  // A product_team caller sees Team Schedule only when they are on an SME team.
  // The catalogue is the backend's own answer (it keeps just their SME teams),
  // and the same query Team Schedule itself reads, so it is fetched once.
  const asksMembership = getPortalAccess(data?.roles).isSmeScheduleOnly;
  const catalogue = useScheduleCatalogue(asksMembership);
  const smeMembership =
    asksMembership && catalogue.data && !catalogue.isError
      ? catalogue.data.teams.some((t) => t.family === "SME")
      : undefined;

  const value = useMemo<CurrentUserContextType>(
    () => ({
      user: data,
      isLoading,
      isError,
      error: error ?? null,
      smeMembership,
      refetch: () => void refetch(),
    }),
    [data, isLoading, isError, error, smeMembership, refetch],
  );

  return (
    <CurrentUserContext.Provider value={value}>
      {children}
    </CurrentUserContext.Provider>
  );
}

/**
 * Access the signed-in user's platform profile. Must be used within a
 * {@link CurrentUserProvider} (mounted by AuthGuard).
 */
export function useCurrentUser(): CurrentUserContextType {
  const ctx = useContext(CurrentUserContext);
  if (ctx === undefined) {
    throw new Error("useCurrentUser must be used within a CurrentUserProvider");
  }
  return ctx;
}

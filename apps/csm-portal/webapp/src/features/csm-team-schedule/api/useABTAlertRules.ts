/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";
import { BackendApiError, useBackendApi } from "@api/backend/client";
import type { ABTAlertOption, ABTAlertRule, ABTAlertRules } from "../types";

const RULES_KEY = ["team-schedule", "abt-alerts", "rules"] as const;
const BASE = "/team-schedule/abt-alerts/rules";

/**
 * The ABT case alert spaces, or null for a reader who may not manage them
 * (canView false, or a 403 from an older entity-service) or while
 * entity-service has no such route yet (404, the portal deployed first): the
 * section hides.
 * enabled false makes no read (SRE settings, which have no ABT changes).
 */
export function useABTAlertRules(enabled = true): UseQueryResult<ABTAlertRules | null, Error> {
  const api = useBackendApi();
  return useQuery<ABTAlertRules | null, Error>({
    queryKey: RULES_KEY,
    queryFn: async () => {
      try {
        const data = await api.get<ABTAlertRules>(BASE);
        return data?.canView === false ? null : data;
      } catch (err) {
        if (err instanceof BackendApiError && (err.status === 403 || err.status === 404)) return null;
        throw err;
      }
    },
    staleTime: 60 * 1000,
    enabled,
  });
}

/** A space's fields on create or change. On a change, an absent field keeps
 *  its value and an absent or empty webhookUrl keeps the saved URL. */
export interface ABTAlertRuleInput {
  /** One ABT's key; "" is every ABT. On a change, any teamKey ("" too) moves a
   *  No ABT space to that ABT, or to every ABT. Never sent with noAbt. */
  teamKey?: string;
  /** True for a space of cases with no ABT team ("No ABT assigned"); on a
   *  change, moves the space there. Never sent false or with a teamKey. */
  noAbt?: true;
  options?: ABTAlertOption[];
  webhookUrl?: string;
  /** On a change: the space's updatedOn when the edit began. If the space
   *  changed since, entity-service answers 409 and saves nothing, so a change
   *  made from an old copy never reverts another lead's. */
  expectedUpdatedOn?: string;
}

/** Every change reads the spaces again, so the table stays current. A change
 *  that succeeds is first written into the cached list (apply), before its
 *  caller goes on: Submit then clears the pending change and offers Edit again
 *  on the space as saved, not as it was before the change. */
function useRulesMutation<TVars, TResult>(
  fn: (vars: TVars) => Promise<TResult>,
  apply?: (rules: ABTAlertRule[], result: TResult, vars: TVars) => ABTAlertRule[],
): UseMutationResult<TResult, Error, TVars> {
  const qc = useQueryClient();
  return useMutation<TResult, Error, TVars>({
    mutationFn: fn,
    // A create or change carries the webhook URL, a credential: once nothing
    // shows the mutation any more, it leaves the cache at once, not after the
    // default five minutes.
    gcTime: 0,
    onSuccess: async (result, vars) => {
      if (!apply) return;
      // A read in flight began before this change; its answer must not
      // overwrite the change in the cache.
      await qc.cancelQueries({ queryKey: RULES_KEY });
      qc.setQueryData<ABTAlertRules | null>(RULES_KEY, (data) =>
        data ? { ...data, rules: apply(data.rules, result, vars) } : data,
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: RULES_KEY });
    },
  });
}

/** The list with saved in place of the space with its id, or added. A cached
 *  copy changed later than saved (a newer read or change answered first) is
 *  kept: a late answer must not put back an older space. */
function withRule(rules: ABTAlertRule[], saved: ABTAlertRule | undefined): ABTAlertRule[] {
  if (!saved?.id) return rules;
  if (!rules.some((r) => r.id === saved.id)) return [...rules, saved];
  return rules.map((r) => (r.id === saved.id && !isNewer(r.updatedOn, saved.updatedOn) ? saved : r));
}

/** Whether a was changed after b. A missing or unreadable time is never newer. */
function isNewer(a: string | undefined, b: string | undefined): boolean {
  const ta = a ? Date.parse(a) : NaN;
  const tb = b ? Date.parse(b) : NaN;
  return !Number.isNaN(ta) && !Number.isNaN(tb) && ta > tb;
}

export function useCreateABTAlertRule(): UseMutationResult<ABTAlertRule, Error, ABTAlertRuleInput> {
  const api = useBackendApi();
  return useRulesMutation(
    (input: ABTAlertRuleInput) => api.post<ABTAlertRuleInput, ABTAlertRule>(BASE, input),
    (rules, saved) => withRule(rules, saved),
  );
}

export function useUpdateABTAlertRule(): UseMutationResult<
  ABTAlertRule,
  Error,
  { id: string; input: ABTAlertRuleInput }
> {
  const api = useBackendApi();
  return useRulesMutation(
    ({ id, input }: { id: string; input: ABTAlertRuleInput }) =>
      api.patch<ABTAlertRuleInput, ABTAlertRule>(`${BASE}/${encodeURIComponent(id)}`, input),
    (rules, saved) => withRule(rules, saved),
  );
}

export function useDeleteABTAlertRule(): UseMutationResult<unknown, Error, string> {
  const api = useBackendApi();
  return useRulesMutation(
    (id: string) => api.del(`${BASE}/${encodeURIComponent(id)}`),
    (rules, _result, id) => rules.filter((r) => r.id !== id),
  );
}

export interface ABTAlertTestResult {
  lastTestStatus: "delivered" | "failed";
  lastTestAt: string;
}

export function useTestABTAlertRule(): UseMutationResult<ABTAlertTestResult, Error, string> {
  const api = useBackendApi();
  return useRulesMutation((id: string) => api.postEmpty<ABTAlertTestResult>(`${BASE}/${encodeURIComponent(id)}/test`));
}

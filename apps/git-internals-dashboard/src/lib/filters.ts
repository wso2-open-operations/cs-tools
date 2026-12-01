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

import { useSearchParams } from "react-router";
import type { PriorityTier, ProductRef, ScopeBucket, SlaBucket, SlaClock } from "@api/types";
import { tierLabel } from "@lib/palette";
import { SLA_BUCKETS } from "@lib/sla";

// The `priorities` filter's value for "no priority".
export const NO_PRIORITY_VALUE = "none";

export const DEFAULT_CLOCK: SlaClock = "resolution";

/** The items list's per-clock SLA filter (and URL) key. */
export const CLOCK_BUCKETS_KEY = {
  acknowledgement: "acknowledgementBuckets",
  resolution: "resolutionBuckets",
} as const satisfies Record<SlaClock, string>;

/** Buckets with no dropdown on the items list: shown there as a removable scope chip. */
export const SCOPE_BUCKETS: ScopeBucket[] = ["productSide", "attention", "untracked"];

/** The `products` filter value for a product: its name, or Unmapped:<owner>/<repository> when it has none. */
export function productFilterValue(product: ProductRef): string {
  return product.productName ?? `Unmapped:${product.owner}/${product.repository}`;
}

/** Display name of a product; an unmapped repository shows as owner/repository. */
export function productLabel(product: ProductRef): string {
  return product.productName ?? `${product.owner}/${product.repository}`;
}

/** The `priorities` filter value for a tier, or for no priority (null). */
export function priorityFilterValue(priority: string | null): string {
  return priority ?? NO_PRIORITY_VALUE;
}

/** Product filter options from the overview's own product list. */
export function productOptionsFrom(products: ProductRef[] | undefined): { value: string; label: string }[] {
  return (products ?? []).map((p) => ({ value: productFilterValue(p), label: productLabel(p) }));
}

/** Priority filter options from the overview's own tiers, in the API's order. */
export function priorityOptionsFrom(tiers: PriorityTier[] | undefined): { value: string; label: string }[] {
  return (tiers ?? []).map((t) => ({ value: t.priority, label: tierLabel(t.priority) }));
}

/** The SLA clock chosen by the segmented control, from the URL's `clock` (default resolution). */
export function useClock(): [SlaClock, (clock: SlaClock) => void] {
  const [params, setParams] = useSearchParams();
  const raw = params.get("clock");
  const clock: SlaClock = raw === "acknowledgement" || raw === "resolution" ? raw : DEFAULT_CLOCK;
  const setClock = (next: SlaClock) => {
    const search = new URLSearchParams(params);
    if (next === DEFAULT_CLOCK) search.delete("clock");
    else search.set("clock", next);
    setParams(search, { replace: true });
  };
  return [clock, setClock];
}

export type GlobalFilterKey = "products" | "priorities";

/** Reads the header's single-valued Product/Priority filters from the URL and returns a setter that also resets pagination. */
export function useGlobalFilters(): {
  product: string | undefined;
  priority: string | undefined;
  setFilter: (key: GlobalFilterKey, value: string) => void;
} {
  const [params, setParams] = useSearchParams();
  const setFilter = (key: GlobalFilterKey, value: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    next.delete("page"); // a filter change invalidates whatever page the previous filter's results were on
    setParams(next, { replace: true });
  };
  return {
    product: params.get("products") ?? undefined,
    priority: params.get("priorities") ?? undefined,
    setFilter,
  };
}

export const ISSUE_LIST_FILTER_KEYS = [
  "products",
  "priorities",
  "statuses",
  "acknowledgementBuckets",
  "resolutionBuckets",
] as const;
export type IssueListFilterKey = (typeof ISSUE_LIST_FILTER_KEYS)[number];

export interface IssueListFilters {
  products: string[];
  priorities: string[];
  statuses: string[];
  acknowledgementBuckets: SlaBucket[];
  resolutionBuckets: SlaBucket[];
}

/** Keeps the URL values that are SLA bucket names, so a stale or hand-edited value never reaches the API. */
function bucketsFrom(values: string[]): SlaBucket[] {
  return values.filter((v): v is SlaBucket => (SLA_BUCKETS as string[]).includes(v));
}

/**
 * Reads the items list's five multi-select filters from repeated URL params
 * and returns a setter that replaces all occurrences of one key, resets
 * pagination, and replaces (rather than pushes) history — matching
 * useGlobalFilters's setFilter.
 */
export function useIssueListFilters(): IssueListFilters & { setFilter: (key: IssueListFilterKey, values: string[]) => void } {
  const [params, setParams] = useSearchParams();
  const setFilter = (key: IssueListFilterKey, values: string[]) => {
    const next = new URLSearchParams(params);
    next.delete(key);
    for (const v of values) next.append(key, v);
    next.delete("page");
    setParams(next, { replace: true });
  };
  return {
    products: params.getAll("products"),
    priorities: params.getAll("priorities"),
    statuses: params.getAll("statuses"),
    acknowledgementBuckets: bucketsFrom(params.getAll("acknowledgementBuckets")),
    resolutionBuckets: bucketsFrom(params.getAll("resolutionBuckets")),
    setFilter,
  };
}

/** Wraps a single-valued filter into the one-element array the API's repeatable filters expect, or undefined when unset. */
export function toFilterList(value: string | undefined): string[] | undefined {
  return value ? [value] : undefined;
}

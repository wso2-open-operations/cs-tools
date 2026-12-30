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


import { useEffect, useMemo, type JSX } from "react";
import ProjectFilterMultiSelect from "@features/csm-projects/components/ProjectFilterMultiSelect";
import { useProductOptions, useProductVersionOptions } from "@features/csm-projects/api/useProductVersionOptions";

interface ProjectProductVersionMultiSelectProps {
  id: string;
  /** The products chosen in the Product row; their versions are what this offers. */
  productIds: string[];
  /** Selected product version ids. */
  values: string[];
  onChange: (next: string[]) => void;
  /** The field's label; defaults to a hint that follows the product choice. */
  label?: string;
}

/**
 * The projects list's Product version value picker. It offers the versions of the
 * products chosen in the Product row (grouped under each product's name when there
 * are several) and stays disabled until one is chosen. A version whose product is
 * no longer chosen is dropped as soon as the versions have loaded, so the list
 * never asks for a version of a product it is not also asking for.
 */
export default function ProjectProductVersionMultiSelect({
  id,
  productIds,
  values,
  onChange,
  label,
}: ProjectProductVersionMultiSelectProps): JSX.Element {
  const noProduct = productIds.length === 0;
  const { data: versions, isLoading, isPending, isError, refetch } = useProductVersionOptions(productIds);
  const { data: products } = useProductOptions(productIds.length > 1);
  const productName = useMemo(() => new Map((products ?? []).map((p) => [p.id, p.name])), [products]);

  const options = useMemo(
    () =>
      versions.map((v) => ({
        id: v.id,
        label: v.version,
        group: productIds.length > 1 ? (productName.get(v.productId) ?? "Product") : undefined,
      })),
    [versions, productIds.length, productName],
  );

  // Drop a selected version that no longer belongs to a chosen product, once the
  // versions are known (while loading, or paused offline, an empty list would
  // wrongly clear them all).
  useEffect(() => {
    if (isPending || isError || values.length === 0) return;
    const valid = new Set(versions.map((v) => v.id));
    const kept = values.filter((v) => valid.has(v));
    if (kept.length !== values.length) onChange(kept);
  }, [isPending, isError, versions, values, onChange]);

  return (
    <ProjectFilterMultiSelect
      id={id}
      options={options}
      values={noProduct ? [] : values}
      onChange={onChange}
      loading={!noProduct && isLoading}
      error={!noProduct && isError}
      onRetry={refetch}
      errorLabel="Versions"
      label={label ?? (noProduct ? "Select a product first" : "Value(s)")}
      placeholder="Pick a version…"
      noOptionsText="No versions found"
      disabled={noProduct}
      disabledTooltip="Choose a product first"
    />
  );
}

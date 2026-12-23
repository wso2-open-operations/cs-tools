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

import type { Product } from "@src/types";

/**
 * A product as the create form labels it and as Novera is offered it: the name and,
 * if known, the version. As the webapp's getDeploymentProductDisplayLabel, so a
 * product Novera returns can be matched to the form's choice.
 */
export function productLabel(product: Pick<Product, "name" | "version">): string {
  return [product.name?.trim(), product.version?.trim()].filter(Boolean).join(" ");
}

/**
 * The products of each deployment by label, for classification, as the webapp's
 * buildEnvProducts: each label once, and empty labels left out.
 */
export function envProductsOf(
  deployments: { name: string }[],
  productsByDeployment: (Pick<Product, "name" | "version">[] | undefined)[],
): Record<string, string[]> {
  return deployments.reduce<Record<string, string[]>>((acc, deployment, index) => {
    const labels = (productsByDeployment[index] ?? []).map(productLabel).filter(Boolean);
    return { ...acc, [deployment.name]: [...new Set(labels)] };
  }, {});
}

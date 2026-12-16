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

import {
  Box,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import { useMemo, type JSX } from "react";
import QueryErrorState from "@components/QueryErrorState";
import { useGetCatalogProducts } from "@features/csm-products/api/useGetCatalogProducts";
import type { CatalogProduct } from "@features/csm-products/types/productCatalog";

const SKELETON_ROWS = 6;

/** What each tab lists, and the words its empty state uses. */
const COPY: Record<
  CatalogProduct["class"],
  { heading: string; empty: string }
> = {
  software: { heading: "Product", empty: "No products." },
  service: { heading: "Service", empty: "No services." },
  internal_app: { heading: "App", empty: "No apps." },
};

/**
 * Services and Apps tabs: the names of the catalogue products of one class,
 * read from the same product list the Products tab uses. Only the name is
 * shown; a service or an app has no versions to list. Adding one is Add product
 * above the tabs, which opens on this tab's class.
 */
export default function CatalogProductNamesPage({
  productClass,
}: {
  productClass: CatalogProduct["class"];
}): JSX.Element {
  const products = useGetCatalogProducts();
  const rows = useMemo(
    () =>
      (products.data ?? []).filter((product) => product.class === productClass),
    [products.data, productClass],
  );
  const copy = COPY[productClass];

  if (products.isError) {
    return (
      <QueryErrorState
        message="Could not load the product catalogue."
        error={products.error}
        onRetry={() => void products.refetch()}
      />
    );
  }

  return (
    <Box
      sx={{
        border: 1,
        borderColor: "divider",
        borderRadius: 1,
        overflow: "hidden",
      }}
    >
      <TableContainer sx={{ maxHeight: "calc(100vh - 280px)" }}>
        <Table
          size="small"
          stickyHeader
          sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}
        >
          <TableHead>
            <TableRow>
              <TableCell>{copy.heading}</TableCell>
            </TableRow>
          </TableHead>
          <TableBody>
            {products.isLoading &&
              Array.from({ length: SKELETON_ROWS }).map((_, i) => (
                <TableRow key={`s-${i}`}>
                  <TableCell>
                    <Skeleton />
                  </TableCell>
                </TableRow>
              ))}
            {!products.isLoading && rows.length === 0 && (
              <TableRow>
                <TableCell>
                  <Typography variant="body2" color="text.secondary">
                    {copy.empty}
                  </Typography>
                </TableCell>
              </TableRow>
            )}
            {!products.isLoading &&
              rows.map((product) => (
                <TableRow key={product.id}>
                  <TableCell
                    sx={{
                      fontWeight: 600,
                      maxWidth: 480,
                      overflowWrap: "anywhere",
                    }}
                  >
                    {product.name}
                  </TableCell>
                </TableRow>
              ))}
          </TableBody>
        </Table>
      </TableContainer>
    </Box>
  );
}

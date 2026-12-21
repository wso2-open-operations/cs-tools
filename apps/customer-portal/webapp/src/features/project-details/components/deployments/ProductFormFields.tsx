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
  Autocomplete,
  Box,
  MenuItem,
  Skeleton,
  TextField,
} from "@wso2/oxygen-ui";
import { useCallback, useMemo, type JSX, type SyntheticEvent } from "react";
import type { ProductItem } from "@features/project-details/types/products";
import { SelectMenuLoadMoreRow } from "@components/select-menu-load-more-row/SelectMenuLoadMoreRow";
import { paginatedSelectMenuListProps } from "@utils/common";
import type { UseProductFormResult } from "@features/project-details/components/deployments/useProductForm";
import { formatVersionWithProfile } from "@features/project-details/utils/deploymentProfile";

/** Label shown for a product option. */
function productLabel(p: ProductItem): string {
  return p.label ?? p.name ?? p.id;
}

export type ProductFormFieldsProps = Pick<
  UseProductFormResult,
  | "form"
  | "products"
  | "selectedProduct"
  | "productsSearchFailed"
  | "versions"
  | "isLoadingProducts"
  | "isFetchingProducts"
  | "isLoadingVersions"
  | "isFetchingVersions"
  | "canLoadMoreProducts"
  | "canLoadMoreVersions"
  | "isFetchingMoreProducts"
  | "isFetchingMoreVersions"
  | "handleProductsScroll"
  | "handleVersionsScroll"
  | "handleProductSelect"
  | "handleProductSearchChange"
  | "clearProductSearch"
  | "handleVersionChange"
  | "handleTextChange"
> & {
  isSubmitting: boolean;
};

/**
 * Pure presentational product/version + metrics form fields, shared by the
 * standalone AddProductModal and the add-deployment wizard's product step.
 * All state and data-fetching live in useProductForm; this component only
 * renders and wires up the handlers it is given.
 *
 * @param {ProductFormFieldsProps} props - Form state, paginated options, and change handlers from useProductForm.
 * @returns {JSX.Element} The product form fields.
 */
export function ProductFormFields({
  form,
  products,
  selectedProduct: pickedProduct,
  productsSearchFailed,
  versions,
  isLoadingProducts,
  isFetchingProducts,
  isLoadingVersions,
  isFetchingVersions,
  canLoadMoreVersions,
  isFetchingMoreVersions,
  handleProductsScroll,
  handleVersionsScroll,
  handleProductSelect,
  handleProductSearchChange,
  clearProductSearch,
  handleVersionChange,
  handleTextChange,
  isSubmitting,
}: ProductFormFieldsProps): JSX.Element {
  // The picked object from the hook, not a lookup in the freshly fetched
  // list: a new response holds new objects, and a changed `value` identity
  // makes the Autocomplete replace the typed text with the label.
  const selectedProduct = useMemo(
    () =>
      pickedProduct?.id === form.productId
        ? pickedProduct
        : (products.find((p) => p.id === form.productId) ?? null),
    [pickedProduct, products, form.productId],
  );

  // Popup closes that must not touch the search: Escape and the popup
  // indicator leave the typed text in place, so the term has to stay with it.
  const handleProductClose = useCallback(
    (_event: SyntheticEvent, reason: string) => {
      if (reason === "selectOption" || reason === "blur") clearProductSearch();
    },
    [clearProductSearch],
  );

  // Must keep one identity across renders: the Autocomplete re-syncs its text
  // whenever this callback changes.
  const handleProductInputChange = useCallback(
    (_event: SyntheticEvent, value: string, reason: string) => {
      // An emptied box (typed away or cleared) lifts the filter at once. A
      // "reset" with text is the box being set to the picked product's name,
      // which is not a search.
      if (value === "") clearProductSearch();
      else if (reason === "input") handleProductSearchChange(value);
    },
    [clearProductSearch, handleProductSearchChange],
  );

  return (
    <>
      <Box
        sx={{
          display: "grid",
          gridTemplateColumns: "1fr 1fr",
          gap: 2,
          mt: 2,
          mb: 2,
        }}
      >
        <Autocomplete<ProductItem>
          fullWidth
          size="small"
          id="product-name"
          options={products}
          value={selectedProduct}
          // Never disabled while a search is in flight: a disabled input loses
          // focus, which closes the popup and wipes what the user typed.
          disabled={isSubmitting}
          getOptionLabel={productLabel}
          isOptionEqualToValue={(option, val) => option.id === val.id}
          // The server does the matching (the list is paginated), so the
          // loaded options are shown as they are.
          filterOptions={(options) => options}
          loading={isLoadingProducts || isFetchingProducts}
          loadingText="Loading..."
          noOptionsText={
            productsSearchFailed
              ? "Could not search products. Try again."
              : "No products found"
          }
          onChange={(_event, option) => handleProductSelect(option?.id ?? "")}
          onInputChange={handleProductInputChange}
          onClose={handleProductClose}
          slotProps={{
            popper: { sx: { zIndex: 1400 } },
            listbox: paginatedSelectMenuListProps(handleProductsScroll),
          }}
          renderInput={(params) => (
            <TextField {...params} label="Product Name *" placeholder="Select" />
          )}
        />
        <TextField
          select
          fullWidth
          size="small"
          id="product-version"
          label="Version *"
          value={form.versionId}
          onChange={handleVersionChange}
          disabled={isSubmitting || !form.productId || isLoadingVersions}
          sx={{
            "& .MuiSelect-select": {
              color: !form.versionId ? "text.secondary" : undefined,
            },
          }}
          SelectProps={{
            MenuProps: {
              MenuListProps: paginatedSelectMenuListProps(handleVersionsScroll),
              PaperProps: {
                sx: { zIndex: 1400 },
              },
            },
          }}
        >
          <MenuItem value="">Select</MenuItem>
          {versions.map((v) => (
            <MenuItem key={v.id} value={v.id}>
              {formatVersionWithProfile(v.version, v.deploymentProfile)}
            </MenuItem>
          ))}
          <SelectMenuLoadMoreRow
            visible={Boolean(canLoadMoreVersions && isFetchingMoreVersions)}
          />
          {(isLoadingVersions || isFetchingVersions) &&
            versions.length === 0 && (
              <MenuItem disabled>
                <Skeleton variant="text" width="100%" />
              </MenuItem>
            )}
        </TextField>
      </Box>

      <Box
        sx={{
          display: "grid",
          gridTemplateColumns: "1fr 1fr",
          gap: 2,
          mb: 2,
        }}
      >
        <TextField
          id="product-cores"
          label="Core Count"
          placeholder="e.g., 8"
          type="number"
          value={form.cores}
          onChange={handleTextChange("cores")}
          fullWidth
          size="small"
          disabled={isSubmitting}
          inputProps={{ min: 0 }}
        />
        <TextField
          id="product-tps"
          label="TPS (Transactions Per Second)"
          placeholder="e.g., 5000"
          type="number"
          value={form.tps}
          onChange={handleTextChange("tps")}
          fullWidth
          size="small"
          disabled={isSubmitting}
          inputProps={{ min: 0 }}
        />
      </Box>

      <TextField
        id="product-description"
        label="Description"
        placeholder="Enter Description..."
        fullWidth
        size="small"
        multiline
        rows={2}
        value={form.description}
        onChange={handleTextChange("description")}
        disabled={isSubmitting}
      />
    </>
  );
}

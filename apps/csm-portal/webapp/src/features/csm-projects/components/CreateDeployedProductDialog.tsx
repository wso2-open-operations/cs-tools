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
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormHelperText,
  InputLabel,
  MenuItem,
  Select,
  TextField,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import type { BeDeployedProductCreatePayload } from "@api/backend/types";
import { useSearchProducts } from "@features/csm-projects/api/useSearchProducts";
import { useSearchProductVersions } from "@features/csm-projects/api/useSearchProductVersions";
import {
  DEPLOYED_PRODUCT_CATEGORY_OPTIONS,
  deployedProductCategoryLabel,
  deployedProductProjectKind,
} from "@features/csm-projects/utils/deployments";

interface CreateDeployedProductDialogProps {
  /** The project this deployed product belongs to (required by the BE contract). */
  projectId: string;
  /**
   * The project's type name. It decides what is offered: Internal App Support
   * takes internal_app products only (no version), Cloud Support and Cloud
   * Evaluation Support take cloud (service) products (no version), every other
   * type takes software products (with a version). Unknown (undefined) shows
   * every product; the entity service still refuses a wrong one.
   */
  projectTypeName?: string;
  /**
   * Products already deployed in this deployment. An internal app can be
   * deployed once per deployment, so those are listed last and disabled (the
   * entity service refuses a repeat too).
   */
  takenProductIds?: string[];
  /** True while the POST is in flight; disables actions. */
  isSaving: boolean;
  onClose: () => void;
  /** Submit the create payload via `POST /deployments/{id}/products`. */
  onCreate: (payload: BeDeployedProductCreatePayload) => void;
}

const DESCRIPTION_MAX = 4000;

/** The product class each kind of project takes. */
const PRODUCT_CLASS_BY_PROJECT_KIND = {
  internal: "internal_app",
  cloud: "service",
  software: "software",
} as const;

/**
 * Create a deployed product under the current deployment. Product and version
 * are required (an internal_app product and a cloud product in a cloud project
 * have no versions, so none is asked for); cores, tps, category, and
 * description are optional.
 *
 * Product list comes from `POST /products/search` (full catalogue, bounded).
 * Version list is dependent on the selected product and comes from
 * `POST /products/{id}/versions/search` (lazy-loaded after product pick).
 *
 * Mount only while open.
 */
export default function CreateDeployedProductDialog({
  projectId,
  projectTypeName,
  takenProductIds,
  isSaving,
  onClose,
  onCreate,
}: CreateDeployedProductDialogProps): JSX.Element {
  const [pickedProductId, setProductId] = useState("");
  const [versionId, setVersionId] = useState("");
  const [cores, setCores] = useState("");
  const [tps, setTps] = useState("");
  const [description, setDescription] = useState("");
  const [category, setCategory] = useState("");

  const projectKind = deployedProductProjectKind(projectTypeName);
  const { data: products, isLoading: productsLoading } = useSearchProducts();
  const isTaken = (p: { id: string; class?: string | null }): boolean =>
    p.class === "internal_app" && !!takenProductIds?.includes(p.id);
  const allowed = (products ?? []).filter(
    (p) =>
      projectKind === undefined ||
      p.class === PRODUCT_CLASS_BY_PROJECT_KIND[projectKind],
  );
  // Products already added stay listed, after the ones that can still be added.
  const listed = [
    ...allowed.filter((p) => !isTaken(p)),
    ...allowed.filter(isTaken),
  ];
  const pickable = allowed.filter((p) => !isTaken(p));
  // A selection the project's type no longer allows (the type resolved after it
  // was picked) reads as nothing selected, so it can neither show nor save.
  const productId =
    products && !pickable.some((p) => p.id === pickedProductId)
      ? ""
      : pickedProductId;
  // An internal app has no versions, cores, TPS or category: only the product
  // (and an optional description) is recorded.
  const isApp =
    projectKind === "internal" ||
    products?.find((p) => p.id === productId)?.class === "internal_app";
  // A cloud project takes cloud products, which have no version either (the
  // sizing fields stay), so no version field is shown before a product is picked.
  const hasVersions = !isApp && projectKind !== "cloud";
  const { data: versions, isLoading: versionsLoading } =
    useSearchProductVersions(hasVersions ? productId || undefined : undefined);

  const productError = productId === "";
  const versionError = hasVersions && versionId === "";
  // Validate optional numeric fields only when the user has typed something.
  const coresNum = cores.trim() === "" ? undefined : Number(cores);
  const tpsNum = tps.trim() === "" ? undefined : Number(tps);
  const coresError =
    !isApp &&
    cores.trim() !== "" &&
    (!Number.isInteger(coresNum) || (coresNum as number) < 0);
  const tpsError =
    !isApp &&
    tps.trim() !== "" &&
    (isNaN(tpsNum as number) || (tpsNum as number) < 0);

  const canSave =
    !isSaving && !productError && !versionError && !coresError && !tpsError;

  const handleCreate = (): void => {
    if (!canSave) return;
    const payload: BeDeployedProductCreatePayload = {
      projectId,
      productId,
    };
    if (hasVersions) payload.versionId = versionId;
    if (!isApp && coresNum !== undefined) payload.cores = coresNum;
    if (!isApp && tpsNum !== undefined) payload.tps = tpsNum;
    const trimmedDescription = description.trim();
    if (trimmedDescription) payload.description = trimmedDescription;
    if (!isApp && category) payload.category = category;
    onCreate(payload);
  };

  // When the product changes, reset the version so the user must pick again.
  const handleProductChange = (newProductId: string): void => {
    setProductId(newProductId);
    setVersionId("");
  };

  return (
    <Dialog open onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>Add deployed product</DialogTitle>
      <DialogContent dividers>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2, pt: 0.5 }}>
          {/* Product picker */}
          <FormControl
            size="small"
            fullWidth
            required
            error={productId === "" && tps.length > 0}
          >
            <InputLabel
              id="create-dp-product-label"
              shrink={productId !== ""}
              sx={{ top: "0px !important" }}
            >
              Product
            </InputLabel>
            <Select
              labelId="create-dp-product-label"
              label="Product"
              value={productId}
              onChange={(e) => handleProductChange(e.target.value as string)}
              notched={productId !== ""}
              startAdornment={
                productsLoading ? (
                  <CircularProgress size={16} sx={{ mr: 1 }} />
                ) : null
              }
            >
              {listed.map((p) => (
                <MenuItem key={p.id} value={p.id} disabled={isTaken(p)}>
                  {isTaken(p) ? (
                    // A disabled item takes no pointer events, so the tooltip
                    // target turns them back on. The item stays the Select's
                    // direct child (so it is never selectable), and
                    // describeChild keeps the product name as its accessible
                    // name with the reason as its description.
                    <Tooltip
                      title="This product is already added to this deployment."
                      placement="right"
                      describeChild
                    >
                      <Box
                        component="span"
                        sx={{ display: "block", width: "100%", pointerEvents: "auto" }}
                      >
                        {p.name ?? p.id}
                      </Box>
                    </Tooltip>
                  ) : (
                    (p.name ?? p.id)
                  )}
                </MenuItem>
              ))}
            </Select>
            {productId === "" && tps.length > 0 && (
              <FormHelperText>Product is required.</FormHelperText>
            )}
          </FormControl>

          {/* Version picker — disabled until a product is selected */}
          {hasVersions && (
            <FormControl
              size="small"
              fullWidth
              required
              disabled={!productId}
              error={
                productId !== "" && versionId === "" && description.length > 0
              }
            >
              <InputLabel
                id="create-dp-version-label"
                shrink={versionId !== ""}
                sx={{ top: "0px !important" }}
              >
                Version
              </InputLabel>
              <Select
                labelId="create-dp-version-label"
                label="Version"
                value={versionId}
                onChange={(e) => setVersionId(e.target.value as string)}
                notched={versionId !== ""}
                startAdornment={
                  versionsLoading ? (
                    <CircularProgress size={16} sx={{ mr: 1 }} />
                  ) : null
                }
              >
                {(versions ?? []).map((v) => (
                  <MenuItem key={v.id} value={v.id}>
                    {v.version ?? v.id}
                  </MenuItem>
                ))}
              </Select>
              {!productId && (
                <FormHelperText>Select a product first.</FormHelperText>
              )}
              {productId !== "" &&
                versionId === "" &&
                description.length > 0 && (
                  <FormHelperText>Version is required.</FormHelperText>
                )}
              {productId !== "" &&
                !versionsLoading &&
                (versions ?? []).length === 0 && (
                  <FormHelperText>
                    <Typography
                      variant="inherit"
                      component="span"
                      color="text.secondary"
                    >
                      No versions available for this product.
                    </Typography>
                  </FormHelperText>
                )}
            </FormControl>
          )}

          {!isApp && (
            <>
              {/* Optional sizing fields */}
              <TextField
                label="Cores"
                value={cores}
                onChange={(e) => setCores(e.target.value)}
                size="small"
                fullWidth
                type="number"
                slotProps={{ htmlInput: { min: 0, step: 1 } }}
                error={coresError}
                helperText={
                  coresError ? "Must be a non-negative integer." : " "
                }
              />

              <TextField
                label="TPS"
                value={tps}
                onChange={(e) => setTps(e.target.value)}
                size="small"
                fullWidth
                type="number"
                slotProps={{ htmlInput: { min: 0, step: 0.1 } }}
                error={tpsError}
                helperText={tpsError ? "Must be a non-negative number." : " "}
              />

              {/* Category — optional; only MS/PC-categorized deployed products
              support service request creation, so this is what lets staff
              make a deployed product SR-eligible. */}
              <FormControl size="small" fullWidth>
                <InputLabel id="create-dp-category-label" shrink>
                  Category
                </InputLabel>
                <Select
                  labelId="create-dp-category-label"
                  label="Category"
                  value={category}
                  onChange={(e) => setCategory(e.target.value as string)}
                  notched
                  displayEmpty
                >
                  <MenuItem value="">
                    <Typography
                      variant="inherit"
                      component="span"
                      color="text.secondary"
                    >
                      Not set
                    </Typography>
                  </MenuItem>
                  {DEPLOYED_PRODUCT_CATEGORY_OPTIONS.map((c) => (
                    <MenuItem key={c} value={c}>
                      {deployedProductCategoryLabel(c)}
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            </>
          )}

          <TextField
            label="Description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            size="small"
            fullWidth
            multiline
            minRows={2}
            slotProps={{ htmlInput: { maxLength: DESCRIPTION_MAX } }}
          />
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={isSaving}>
          Cancel
        </Button>
        <Button variant="contained" disabled={!canSave} onClick={handleCreate}>
          Add product
        </Button>
      </DialogActions>
    </Dialog>
  );
}

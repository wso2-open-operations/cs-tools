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

import { Box, Button } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import { type JSX, Suspense, useMemo, useState } from "react";
import { Outlet, useLocation } from "react-router";
import RouteSuspenseFallback from "@components/route-fallback/RouteSuspenseFallback";
import SectionTabs from "@components/section-tabs/SectionTabs";
import { useRouteTabs } from "@hooks/useSectionTabs";
import { isFeatureVisible } from "@config/featureFlags";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import { useGetCatalogProducts } from "@features/csm-products/api/useGetCatalogProducts";
import AddProductDialog from "@features/csm-products/components/AddProductDialog";
import AddVersionDialog from "@features/csm-products/components/AddVersionDialog";
import { isListedProduct } from "@features/csm-products/utils/catalogProducts";

/**
 * Settings ▸ Product catalogue: the data behind the public Support Matrix and
 * Release Matrix, under its own second-level tab strip (Catalogue, Release
 * lines), driven by the navigation tree. `CsmAdminLayout` renders the
 * "Settings" title and the first-level strip above it. `useRouteTabs` resolves
 * tabs for the deployment only, so a tab whose nav node `requires` a
 * capability is narrowed here by the caller's access, the same way
 * `CsmAdminLayout` narrows its tabs.
 */
export default function ProductsLayout(): JSX.Element {
  const access = usePortalAccess();
  const canManage = access.canManageProductCatalog;
  const { showSuccess } = useSuccessBanner();
  const { pathname } = useLocation();
  const [addingProduct, setAddingProduct] = useState(false);
  const [addingVersion, setAddingVersion] = useState(false);
  const products = useGetCatalogProducts();
  // A version can only be added to a listed (on-premise, not end-of-life) product.
  const versionTargets = useMemo(
    () => (products.data ?? []).filter(isListedProduct),
    [products.data],
  );
  // Add product opens on the class of the tab that is open.
  const path = pathname.replace(/\/+$/, "");
  const initialClass = path.endsWith("/services")
    ? "service"
    : path.endsWith("/apps")
      ? "internal_app"
      : undefined;
  const allTabs = useRouteTabs("admin.product-catalog");
  const tabs = useMemo(() => {
    const visible = allTabs.tabs.filter((tab) =>
      isFeatureVisible(tab.node.id, access),
    );
    const activeKey = visible.some((tab) => tab.key === allTabs.activeKey)
      ? allTabs.activeKey
      : (visible[0]?.key ?? "");
    return { ...allTabs, tabs: visible, activeKey };
  }, [allTabs, access]);

  const saved = (message: string): void => {
    setAddingProduct(false);
    setAddingVersion(false);
    showSuccess(message);
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
      {canManage && (
        <Box sx={{ display: "flex", gap: 1, justifyContent: "flex-end" }}>
          <Button
            variant="outlined"
            size="small"
            startIcon={<Plus size={16} />}
            onClick={() => setAddingProduct(true)}
          >
            Add product
          </Button>
          <Button
            variant="contained"
            size="small"
            startIcon={<Plus size={16} />}
            onClick={() => setAddingVersion(true)}
          >
            Add product version
          </Button>
        </Box>
      )}

      <SectionTabs
        {...tabs}
        ariaLabel="Product Catalogue tabs"
        variant="secondary"
      />

      <Suspense fallback={<RouteSuspenseFallback />}>
        <Outlet />
      </Suspense>

      {addingProduct && (
        <AddProductDialog
          initialClass={initialClass}
          onClose={() => setAddingProduct(false)}
          onSaved={saved}
        />
      )}
      {addingVersion && (
        <AddVersionDialog
          products={versionTargets}
          onClose={() => setAddingVersion(false)}
          onSaved={saved}
        />
      )}
    </Box>
  );
}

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
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  Typography,
} from "@wso2/oxygen-ui";
import { Fragment, type JSX, type ReactNode } from "react";
import CatalogStatusChip from "@features/csm-products/components/CatalogStatusChip";
import {
  CARBON_FIELD_LABEL,
  EMPTY_VALUE,
  formatCatalogDate,
  PRODUCT_BUSINESS_UNIT_OPTIONS,
  PRODUCT_MANUFACTURER_OPTIONS,
  PRODUCT_UNIT_OPTIONS,
  type CatalogOption,
} from "@features/csm-products/utils/catalogFormat";
import type { CatalogListing } from "@features/csm-products/utils/catalogProducts";
import type { CatalogCarbon } from "@features/csm-products/types/productCatalog";

const CLASS_LABELS: Record<string, string> = { software: "Software", service: "Service", internal_app: "Internal App" };

interface VersionDetailsDialogProps {
  listing: CatalogListing;
  /** Shows Edit, for catalogue managers. */
  canEdit: boolean;
  onClose: () => void;
  onEdit: () => void;
}

function optionLabel(options: readonly CatalogOption[], value: string | null): string {
  if (!value) return EMPTY_VALUE;
  return options.find((o) => o.value === value)?.label ?? value;
}

function text(value: string | null | undefined): string {
  return value?.trim() ? value : EMPTY_VALUE;
}

function yesNo(value: boolean | null): string {
  if (value === null) return EMPTY_VALUE;
  return value ? "Yes" : "No";
}

function Section({ title, rows }: { title: string; rows: [string, ReactNode][] }): JSX.Element {
  return (
    <Box>
      <Typography variant="subtitle2" sx={{ mb: 1 }}>
        {title}
      </Typography>
      <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "180px 1fr" }, columnGap: 2, rowGap: 0.75 }}>
        {rows.map(([label, value]) => (
          <Fragment key={label}>
            <Typography variant="body2" color="text.secondary">
              {label}
            </Typography>
            <Box sx={{ typography: "body2", wordBreak: "break-word" }}>{value}</Box>
          </Fragment>
        ))}
      </Box>
    </Box>
  );
}

/**
 * Read-only view of one catalogue row: the version's product, its support
 * status and dates, and how it is published to the Support and Release
 * Matrix. Opened by clicking a row; a catalogue manager can go on to Edit.
 */
export default function VersionDetailsDialog({ listing, canEdit, onClose, onEdit }: VersionDetailsDialogProps): JSX.Element {
  const { product, version, rows } = listing;
  const profiles = rows.map((r) => r.deploymentProfile ?? "No deployment profile");
  const title = `${product.name} ${version.version}${listing.named && version.publicName ? ` · ${version.publicName}` : ""}`;
  const carbon = version.carbon
    ? (Object.keys(CARBON_FIELD_LABEL) as (keyof CatalogCarbon)[]).map(
        (key): [string, ReactNode] => [CARBON_FIELD_LABEL[key], text(version.carbon?.[key])],
      )
    : null;

  return (
    <Dialog open onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{title}</DialogTitle>
      <DialogContent>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2, pt: 1 }}>
          <Section
            title="Product"
            rows={[
              ["Name", product.name],
              ["Code", text(product.code)],
              ["Class", CLASS_LABELS[product.class] ?? "Software"],
              ["Unit", optionLabel(PRODUCT_UNIT_OPTIONS, product.unit)],
              ["Business unit", optionLabel(PRODUCT_BUSINESS_UNIT_OPTIONS, product.businessUnit)],
              ["Manufacturer", optionLabel(PRODUCT_MANUFACTURER_OPTIONS, product.manufacturer)],
              ["Description", text(product.description)],
            ]}
          />
          <Divider />
          <Section
            title="Version"
            rows={[
              ["Version", version.version],
              ["Support status", <CatalogStatusChip key="status" status={version.currentSupportStatus} />],
              ["Deployment profiles", profiles.join(", ")],
              ["Release line", text(version.releaseLineName)],
            ]}
          />
          <Divider />
          <Section
            title="Dates"
            rows={[
              ["Released", formatCatalogDate(version.releaseDate)],
              ["Earliest EOL", formatCatalogDate(version.earliestPossibleSupportEolDate)],
              ["EOL announced", formatCatalogDate(version.supportEolAnnouncementDate)],
              ["EOL", formatCatalogDate(version.supportEolDate)],
            ]}
          />
          <Divider />
          <Section
            title="Publishing"
            rows={[
              ["Visible on Support Matrix", yesNo(version.showInSupportMatrix)],
              ["Visible on Release Matrix", yesNo(version.isPublic)],
              ["Public name", text(version.publicName)],
              ["Public abbreviation", text(version.publicAbbreviation)],
              ["Tags", version.tags.length > 0 ? version.tags.join(", ") : EMPTY_VALUE],
              ["Release links", text(version.releaseLinks)],
              ["Legacy status", yesNo(version.legacyStatus)],
              ["Description", text(version.description)],
            ]}
          />
          {carbon && (
            <>
              <Divider />
              <Section title="Carbon platform" rows={carbon} />
            </>
          )}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Close</Button>
        {canEdit && (
          <Button variant="contained" onClick={onEdit}>
            Edit
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}

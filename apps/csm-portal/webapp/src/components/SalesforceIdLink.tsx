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

import { Typography } from "@wso2/oxygen-ui";
import type { SxProps, Theme } from "@mui/material/styles";
import type { JSX, MouseEvent, KeyboardEvent } from "react";

interface SalesforceIdLinkProps {
  /** The Salesforce record id shown as the link text. */
  sfId?: string | null;
  /** Direct URL of the record; absent when none is configured. */
  salesforceUrl?: string | null;
  /** Monospace rendering, used on the detail pages. */
  mono?: boolean;
}

// Stops the click/Enter from reaching a clickable table row that wraps the link.
const stop = (e: MouseEvent | KeyboardEvent): void => e.stopPropagation();

/**
 * A Salesforce id, linked to its record (new tab) when `salesforceUrl` is
 * present, otherwise the id as plain text, or a dash when there is no id.
 */
export default function SalesforceIdLink({
  sfId,
  salesforceUrl,
  mono = false,
}: SalesforceIdLinkProps): JSX.Element {
  const monoSx: SxProps<Theme> = mono
    ? { fontFamily: "monospace", wordBreak: "break-all" }
    : {};
  if (!sfId) {
    return (
      <Typography variant="body2" component="span" sx={monoSx}>
        —
      </Typography>
    );
  }
  if (!salesforceUrl) {
    return (
      <Typography variant="body2" component="span" sx={monoSx}>
        {sfId}
      </Typography>
    );
  }
  return (
    <Typography
      variant="body2"
      component="a"
      href={salesforceUrl}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={`Open Salesforce record ${sfId} in a new tab`}
      onClick={stop}
      onKeyDown={stop}
      sx={[
        monoSx,
        (t: Theme) => ({
          textDecoration: "none",
          color: t.palette.primary.dark,
          ...t.applyStyles("dark", { color: t.palette.primary.main }),
          "&:hover": { textDecoration: "underline" },
          "&:focus-visible": {
            outline: "2px solid",
            outlineColor: "primary.main",
            outlineOffset: 2,
            borderRadius: 0.5,
          },
        }),
      ]}
    >
      {sfId}
    </Typography>
  );
}

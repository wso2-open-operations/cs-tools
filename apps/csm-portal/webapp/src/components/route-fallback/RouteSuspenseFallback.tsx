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

import { Box } from "@wso2/oxygen-ui";
import { type JSX } from "react";
import WheelLoader from "@components/wheel-loader/WheelLoader";

interface RouteSuspenseFallbackProps {
  /**
   * Centre the wheel on the whole window, header included, rather than on the
   * content area. For the full-page loading states (sign-in, the access check,
   * first load): the boot screen in index.html centres its wheel on the window,
   * so this one takes over in the same place instead of jumping down by half
   * the header's height.
   */
  centerOnWindow?: boolean;
}

/**
 * Fallback rendered while a page is loading. Sits inside the persistent app
 * shell so only the content region shows progress, with the brand's wheel
 * loader centred in it, or on the window (see `centerOnWindow`).
 */
export default function RouteSuspenseFallback({
  centerOnWindow = false,
}: RouteSuspenseFallbackProps): JSX.Element {
  return (
    <Box
      sx={{
        flex: 1,
        minHeight: 0,
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
        gap: 2,
        ...(centerOnWindow && { position: "fixed", inset: 0, pointerEvents: "none" }),
      }}
    >
      <WheelLoader />
    </Box>
  );
}

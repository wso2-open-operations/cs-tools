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

import { type JSX, useMemo } from "react";
import { keyframes } from "@emotion/react";
import { Box } from "@wso2/oxygen-ui";
import { ASPECT, OVAL_PX, PERIOD_MS, SLOTS, slotDelay, slotStyle, wheelKeyframes } from "./wheelFrame";

/**
 * The brand's standard loader, the "Wheel": the mark's ovals step round its ring.
 *
 * The ring has ten slots, the mark's nine ovals and the gap on its right, where
 * an oval is invisible. Every period each oval moves one slot clockwise, in a
 * short move that overshoots a little and settles. It is drawn whole from its
 * first frame, since it takes over from the boot screen's wheel in index.html.
 *
 * It is CSS animation of transform and opacity only, which the browser runs off
 * the main thread: a wheel moved by script froze whenever the page was busy,
 * such as while the app renders after sign-in. When the OS asks for reduced
 * motion the animation is paused, so each oval holds its own slot.
 */
export interface WheelLoaderProps {
  /** Height in px; the width follows the mark's proportions. */
  size?: number;
  /** What a screen reader announces. */
  label?: string;
}

export default function WheelLoader({ size = 48, label = "Loading" }: WheelLoaderProps): JSX.Element {
  const turn = useMemo(() => keyframes(wheelKeyframes(size)), [size]);
  return (
    <Box
      role="progressbar"
      aria-label={label}
      sx={{ position: "relative", display: "block", height: size, width: size * ASPECT, flexShrink: 0 }}
    >
      {SLOTS.map((slot, i) => (
        <Box
          key={i}
          component="span"
          data-wheel-oval=""
          // The oval's own slot, for the first paint and for reduced motion.
          style={{ ...slotStyle(slot, size), animationDelay: slotDelay(i) }}
          sx={(theme) => ({
            position: "absolute",
            top: 0,
            left: 0,
            width: OVAL_PX,
            height: OVAL_PX,
            borderRadius: "50%",
            willChange: "transform, opacity",
            animation: `${turn} ${(PERIOD_MS * SLOTS.length) / 1000}s infinite`,
            "@media (prefers-reduced-motion: reduce)": { animationPlayState: "paused" },
            // The Oxygen theme's text colours, whatever theme the app has: the
            // same mark as the boot screen, so the two hand over unseen.
            bgcolor: "#0B1633",
            ...theme.applyStyles("dark", { bgcolor: "#FFFFFF" }),
          })}
        />
      ))}
    </Box>
  );
}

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

import { useEffect, useRef, type JSX } from "react";
import { Box } from "@wso2/oxygen-ui";
import { ASPECT, SLOTS, VIEW_BOX, wheelFrame } from "./wheelFrame";

/**
 * The brand's standard loader, the "Wheel": the mark's ovals step round its ring.
 *
 * The ring has ten slots, the mark's nine ovals and the gap on its right, where
 * an oval is invisible. Every period each oval moves one slot clockwise, in a
 * short move that overshoots a little and settles. It fades and grows in at the
 * start. When the OS asks for reduced motion the mark stands still.
 */

function prefersReducedMotion(): boolean {
  return typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches === true;
}

export interface WheelLoaderProps {
  /** Height in px; the width follows the mark's proportions. */
  size?: number;
  /** What a screen reader announces. */
  label?: string;
}

export default function WheelLoader({ size = 48, label = "Loading" }: WheelLoaderProps): JSX.Element {
  const ovals = useRef<(SVGEllipseElement | null)[]>([]);

  useEffect(() => {
    if (prefersReducedMotion()) return;
    let frame = 0;
    const start = performance.now();
    const tick = (now: number) => {
      wheelFrame(now - start).forEach((s, i) => {
        const el = ovals.current[i];
        if (!el) return;
        el.setAttribute("cx", String(s.cx));
        el.setAttribute("cy", String(s.cy));
        el.setAttribute("rx", String(s.rx));
        el.setAttribute("ry", String(s.ry));
        el.setAttribute("opacity", String(s.opacity));
      });
      frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  }, []);

  // The first paint is the still mark: the whole of it when motion is reduced,
  // and the frame the wheel starts from otherwise.
  const still = prefersReducedMotion() ? SLOTS : wheelFrame(0);
  return (
    <Box
      component="svg"
      xmlns="http://www.w3.org/2000/svg"
      viewBox={VIEW_BOX}
      role="progressbar"
      aria-label={label}
      // The Oxygen theme's text colours, whatever theme the app has: the same
      // mark as the boot screen in index.html, so the two hand over unseen.
      sx={(theme) => ({
        height: size,
        width: size * ASPECT,
        display: "block",
        fill: "#0B1633",
        ...theme.applyStyles("dark", { fill: "#FFFFFF" }),
      })}
    >
      {still.map((s, i) => (
        <ellipse
          key={i}
          ref={(el) => {
            ovals.current[i] = el;
          }}
          cx={s.cx}
          cy={s.cy}
          rx={s.rx}
          ry={s.ry}
          opacity={s.opacity}
        />
      ))}
    </Box>
  );
}

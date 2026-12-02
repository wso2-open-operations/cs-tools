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

/** How a trend series is drawn when other series have exactly the same values and would hide it. */
export interface OverlapStyle {
  /** Dash pattern: each series of the group takes every Nth dash of the shared line. */
  dashArray: string;
  /** Where in the pattern this series starts, so the group's dashes interleave. */
  dashOffset: number;
  /** Marker radius at each data point: the group's markers nest as rings. */
  markerRadius: number;
}

const DASH = 4;
const BASE_RADIUS = 3;
const RING_STEP = 1.5;

/** The draw style of every series whose points are identical to another's; a series that is unique has none. */
export function overlapStyles(series: { key: string; points: number[] }[]): Map<string, OverlapStyle> {
  const groups = new Map<string, string[]>();
  for (const s of series) {
    const signature = s.points.join(",");
    groups.set(signature, [...(groups.get(signature) ?? []), s.key]);
  }
  const styles = new Map<string, OverlapStyle>();
  for (const keys of groups.values()) {
    if (keys.length < 2) continue;
    keys.forEach((key, i) =>
      styles.set(key, {
        dashArray: `${DASH} ${DASH * (keys.length - 1)}`,
        dashOffset: DASH * i,
        markerRadius: BASE_RADIUS + RING_STEP * (keys.length - 1 - i),
      }),
    );
  }
  return styles;
}

/** The points of a series worth a marker: each one whose value differs from the previous point, and the last. */
export function markerIndexes(points: number[]): Set<number> {
  const marked = new Set<number>();
  points.forEach((value, i) => {
    if (i > 0 && value !== points[i - 1]) marked.add(i);
  });
  if (points.length > 0) marked.add(points.length - 1);
  return marked;
}

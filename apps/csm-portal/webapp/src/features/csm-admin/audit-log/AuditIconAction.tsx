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

import { IconButton, Tooltip, type IconButtonProps } from "@wso2/oxygen-ui";
import type { JSX, ReactNode } from "react";

interface AuditIconActionProps {
  /** Names the action: the tooltip text, and the accessible name unless ariaLabel is given. */
  label: string;
  /** A fuller accessible name for a row, e.g. which record the action is on. */
  ariaLabel?: string;
  icon: ReactNode;
  onClick: () => void;
  color?: IconButtonProps["color"];
  disabled?: boolean;
  /** Longer hint for the tooltip when the label alone is not enough (e.g. why it is disabled). */
  hint?: string;
}

/** An icon-only row action; the tooltip carries the words. */
export default function AuditIconAction({
  label,
  ariaLabel,
  icon,
  onClick,
  color = "default",
  disabled,
  hint,
}: AuditIconActionProps): JSX.Element {
  return (
    <Tooltip title={hint ?? label}>
      {/* The span lets the tooltip show on a disabled button. */}
      <span>
        <IconButton
          size="small"
          color={color}
          aria-label={ariaLabel ?? label}
          disabled={disabled}
          onClick={(event) => {
            event.stopPropagation();
            onClick();
          }}
        >
          {icon}
        </IconButton>
      </span>
    </Tooltip>
  );
}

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
import { Check, Copy } from "@wso2/oxygen-ui-icons-react";
import { useEffect, useRef, useState, type JSX } from "react";

interface CopyButtonProps {
  /** What is copied, so the button's name is specific ("Copy output"). */
  label: string;
  /** The text to copy. The button is disabled while it is empty. */
  text: string;
  size?: "small" | "medium";
  variant?: "outlined" | "text";
}

type CopyState = "idle" | "copied" | "failed";

const RESET_MS = 2000;

const VISUALLY_HIDDEN = {
  position: "absolute",
  width: 1,
  height: 1,
  overflow: "hidden",
  clip: "rect(0 0 0 0)",
  whiteSpace: "nowrap",
} as const;

/**
 * Copies text to the clipboard, and says so in words for a screen reader as
 * well as with the button's own label. The text only goes to the clipboard the
 * user asked for; nothing is stored or sent.
 */
export default function CopyButton({
  label,
  text,
  size = "small",
  variant = "outlined",
}: CopyButtonProps): JSX.Element {
  // The outcome belongs to the text it was for: once the text changes, the
  // button reads as idle again, and a copy that finishes for older text is ignored.
  const [outcome, setOutcome] = useState<{ status: CopyState; text: string }>({ status: "idle", text: "" });
  // Clear the stored outcome as soon as the text changes. Hiding it is not enough:
  // A, then B, then A again would otherwise show "Copied" for a clipboard that no longer holds A.
  const [seenText, setSeenText] = useState(text);
  if (seenText !== text) {
    setSeenText(text);
    setOutcome({ status: "idle", text: "" });
  }
  const state: CopyState = outcome.text === text ? outcome.status : "idle";
  const currentText = useRef(text);
  useEffect(() => {
    currentText.current = text;
  });

  useEffect(() => {
    if (outcome.status === "idle") return undefined;
    const timer = window.setTimeout(() => setOutcome({ status: "idle", text: "" }), RESET_MS);
    return () => window.clearTimeout(timer);
  }, [outcome]);

  const copy = async (): Promise<void> => {
    const requested = text;
    let status: CopyState = "copied";
    try {
      await navigator.clipboard.writeText(requested);
    } catch {
      status = "failed";
    }
    if (currentText.current === requested) setOutcome({ status, text: requested });
  };

  return (
    <>
      <Button
        size={size}
        variant={variant}
        color={state === "failed" ? "error" : "primary"}
        disabled={!text}
        startIcon={state === "copied" ? <Check size={14} /> : <Copy size={14} />}
        onClick={() => void copy()}
      >
        {state === "copied" ? "Copied" : state === "failed" ? "Could not copy" : label}
      </Button>
      <Box role="status" sx={VISUALLY_HIDDEN}>
        {state === "copied" ? `${label}: copied to clipboard` : state === "failed" ? "Could not copy" : ""}
      </Box>
    </>
  );
}

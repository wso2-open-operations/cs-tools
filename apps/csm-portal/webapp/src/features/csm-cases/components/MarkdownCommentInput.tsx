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

import { Box, Button, FormControlLabel, IconButton, Switch, TextField, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Maximize2, Minimize2, Send } from "@wso2/oxygen-ui-icons-react";
import MarkdownIcon from "@components/icons/MarkdownIcon";
import { useState, type JSX, type KeyboardEvent } from "react";
import Editor from "@components/rich-text-editor/Editor";

const DEFAULT_MAX_CHARS = 60000;

export interface MarkdownCommentInputProps {
  /** Markdown. */
  value: string;
  onChange: (markdown: string) => void;
  sourceMode: boolean;
  onSourceModeChange: (source: boolean) => void;
  /** Called with `value.trim()`. */
  onSubmit: (markdown: string) => void;
  submitting?: boolean;
  /** Shown inline in the bottom row. */
  error?: string | null;
  /** The parent bumps this after a successful send; the editor remounts empty. */
  resetKey?: number;
  autoFocus?: boolean;
  maxChars?: number;
  submitLabel?: string;
  placeholder?: string;
}

/**
 * Controlled GitHub-flavoured Markdown composer: the case comment input's
 * layout without the internal-note toggle, attachments or images.
 */
export function MarkdownCommentInput({
  value,
  onChange,
  sourceMode,
  onSourceModeChange,
  onSubmit,
  submitting = false,
  error = null,
  resetKey,
  autoFocus,
  maxChars = DEFAULT_MAX_CHARS,
  submitLabel = "Send to GitHub",
  placeholder = "Comment on the GitHub discussion…",
}: MarkdownCommentInputProps): JSX.Element {
  const [maximized, setMaximized] = useState(false);
  const [mountKey, setMountKey] = useState(0);

  const body = value.trim();
  const length = body.length;
  const tooLong = length > maxChars;
  const blank = length === 0;
  const canSend = !blank && !tooLong && !submitting;

  const submit = (): void => {
    if (!canSend) return;
    onSubmit(body);
  };

  const toggleSource = (next: boolean): void => {
    onSourceModeChange(next);
    // Back to rich mode: remount the editor so it re-imports the edited Markdown. The
    // remounted editor keeps the source string as the value until the user edits (see
    // keepImportedMarkdown below): the import would otherwise rewrite the draft.
    if (!next) setMountKey((k) => k + 1);
  };

  const onSourceKeyDown = (e: KeyboardEvent): void => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      submit();
    }
  };

  const bottomText = tooLong
    ? `Comments are limited to ${maxChars} characters (${length} now).`
    : (error ?? "Ctrl/Cmd + Enter to send");
  const bottomIsError = tooLong || !!error;

  return (
    <Box data-testid="markdown-comment-composer" sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 1, flexWrap: "wrap" }}>
        <Typography variant="caption" color="text.secondary">
          {sourceMode ? "Markdown source — edit the raw Markdown directly." : "Comment on the GitHub discussion…"}
        </Typography>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
          <FormControlLabel
            control={
              <Switch
                size="small"
                checked={sourceMode}
                onChange={(e) => toggleSource(e.target.checked)}
                disabled={submitting}
              />
            }
            label={
              <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, fontSize: "0.8rem" }}>
                <MarkdownIcon size={16} />
                Markdown source
              </Box>
            }
          />
          <Tooltip title={maximized ? "Collapse editor" : "Maximize editor"}>
            <IconButton
              size="small"
              onClick={() => setMaximized((m) => !m)}
              aria-label={maximized ? "Collapse comment editor" : "Maximize comment editor"}
            >
              {maximized ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
            </IconButton>
          </Tooltip>
        </Box>
      </Box>

      {sourceMode ? (
        <TextField
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={onSourceKeyDown}
          placeholder="Write Markdown here…"
          multiline
          minRows={maximized ? 18 : 6}
          maxRows={maximized ? 32 : 12}
          disabled={submitting}
          slotProps={{
            htmlInput: {
              "aria-label": "Markdown source",
              style: {
                fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                fontSize: "0.825rem",
                lineHeight: 1.45,
              },
              spellCheck: false,
            },
          }}
          fullWidth
          variant="outlined"
        />
      ) : (
        <Editor
          key={`${resetKey ?? 0}-${mountKey}`}
          format="markdown"
          value={value}
          onChange={onChange}
          keepImportedMarkdown={mountKey > 0}
          disabled={submitting}
          placeholder={placeholder}
          minHeight={maximized ? 480 : 96}
          maxHeight={maximized ? 720 : 260}
          toolbarVariant="full"
          showKeyboardHint
          autoFocus={autoFocus}
          enterToSubmit={false}
          onSubmitKeyDown={submit}
        />
      )}

      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 1 }}>
        <Typography
          variant="caption"
          color={bottomIsError ? "error" : "text.secondary"}
          role={bottomIsError ? "alert" : undefined}
        >
          {bottomText}
        </Typography>
        <Button
          variant="contained"
          color="primary"
          size="small"
          startIcon={<Send size={16} />}
          disabled={!canSend}
          onClick={submit}
        >
          {submitting ? "Sending…" : submitLabel}
        </Button>
      </Box>
    </Box>
  );
}

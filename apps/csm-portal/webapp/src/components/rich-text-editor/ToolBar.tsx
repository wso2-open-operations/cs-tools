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
  $createRangeSelection,
  $getRoot,
  $getSelection,
  $isRangeSelection,
  $setSelection,
  FORMAT_ELEMENT_COMMAND,
  FORMAT_TEXT_COMMAND,
  type ElementFormatType,
  INDENT_CONTENT_COMMAND,
  OUTDENT_CONTENT_COMMAND,
  SELECTION_CHANGE_COMMAND,
  COMMAND_PRIORITY_CRITICAL,
  UNDO_COMMAND,
  REDO_COMMAND,
  CAN_UNDO_COMMAND,
  CAN_REDO_COMMAND,
} from "lexical";
import {
  INSERT_ORDERED_LIST_COMMAND,
  INSERT_UNORDERED_LIST_COMMAND,
  REMOVE_LIST_COMMAND,
  ListNode,
} from "@lexical/list";
import { useLexicalComposerContext } from "@lexical/react/LexicalComposerContext";
import {
  ToggleButton,
  Stack,
  Divider,
  Tooltip,
  Box,
  useTheme,
  Popover,
  TextField,
  Button,
  IconButton,
  Typography,
  Checkbox,
  FormControlLabel,
} from "@wso2/oxygen-ui";
import { useEffect, useState, useCallback, useRef } from "react";
import {
  Bold,
  Italic,
  Underline,
  Strikethrough,
  List,
  ListOrdered,
  AlignLeft,
  AlignCenter,
  AlignRight,
  AlignJustify,
  ImageIcon,
  Code,
  Code2,
  Link as LinkIcon,
  Indent,
  Outdent,
  Undo as UndoIcon,
  Redo as RedoIcon,
  Paperclip,
  ChevronLeft,
  ChevronRight,
} from "@wso2/oxygen-ui-icons-react";
import { mergeRegister, $getNearestNodeOfType } from "@lexical/utils";
import {
  ALLOWED_IMAGE_MIME_TYPES,
  ALLOWED_IMAGE_TYPES_LABEL,
  MAX_COMMENT_IMAGES_MESSAGE,
  RICH_TEXT_BLOCK_TAGS,
} from "@components/rich-text-editor/richTextConstants";
import {
  imagePasteRefusalMessage,
  inlineImageRefusal,
  inlineImagesInEditor,
  inlineImagesTotalMessage,
  rememberInlineImageSize,
} from "@components/rich-text-editor/inlineImageLimits";
import { useAttachmentLimits } from "@api/useGetAttachmentLimits";
import { formatMegabytes } from "@config/attachmentLimitsConfig";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import {
  INSERT_IMAGE_COMMAND,
  scrollElement,
  sanitizeUrl,
  type ImageUploadHandler,
} from "@components/rich-text-editor/richTextEditor";
import { $createCodeNode, $isCodeNode } from "@lexical/code";
import { $patchStyleText, $setBlocksType } from "@lexical/selection";
import { TOGGLE_LINK_COMMAND, $isLinkNode } from "@lexical/link";
import {
  $createHeadingNode,
  $createQuoteNode,
  $isHeadingNode,
  $isQuoteNode,
} from "@lexical/rich-text";
import { $createParagraphNode, type LexicalCommand } from "lexical";
import {
  $caretOnRootIntoBlock,
  $splitSelectedLinesIntoParagraphs,
} from "@components/rich-text-editor/splitLineBreakLines";

export type ToolbarVariant = "full" | "describeIssue";

const Toolbar = ({
  onAttachmentClick,
  attachDisabledReason,
  disabled = false,
  variant = "full",
  showKeyboardHint = false,
  enterToSubmit = false,
  enterInsertsLineBreak = false,
  imageUploader,
  markdownMode = false,
  allowLinkNewTab = false,
}: {
  onAttachmentClick?: () => void;
  /** Why attaching is off (the form is full): the button is disabled and says so. */
  attachDisabledReason?: string;
  disabled?: boolean;
  variant?: ToolbarVariant;
  showKeyboardHint?: boolean;
  enterToSubmit?: boolean;
  /**
   * Enter inserts a `<br>` (see Editor): a list or heading conversion first
   * splits the selected `<br>`-separated lines into paragraphs, so each line
   * becomes its own item/heading.
   */
  enterInsertsLineBreak?: boolean;
  /** Stores a picked image instead of embedding it as base64; see {@link ImageUploadHandler}. */
  imageUploader?: ImageUploadHandler;
  /**
   * Markdown mode (see Editor `format`): hides what Markdown cannot express (underline, alignment,
   * indent, images, attachments) and trims the block select to headings, paragraph and quote.
   */
  markdownMode?: boolean;
  /**
   * Offer an "Open in new tab" choice in the link popover. Off by default: only
   * turn it on where the content is rendered with its link targets kept.
   */
  allowLinkNewTab?: boolean;
}) => {
  const isDescribeIssue = variant === "describeIssue";
  const { maxInlineImagesBytes } = useAttachmentLimits();
  const [editor] = useLexicalComposerContext();
  const theme = useTheme();
  const { showError } = useErrorBanner();

  const [isBold, setIsBold] = useState(false);
  const [isItalic, setIsItalic] = useState(false);
  const [isUnderline, setIsUnderline] = useState(false);
  const [isStrikethrough, setIsStrikethrough] = useState(false);
  const [isLink, setIsLink] = useState(false);
  const [isCode, setIsCode] = useState(false);
  const [isInlineCode, setIsInlineCode] = useState(false);
  const [canUndo, setCanUndo] = useState(false);
  const [canRedo, setCanRedo] = useState(false);
  const [blockVariant, setBlockVariant] = useState("body1");
  const [elementAlign, setElementAlign] = useState<ElementFormatType>("");
  const [hasContent, setHasContent] = useState(false);
  const [listType, setListType] = useState<"bullet" | "number" | null>(null);

  const [linkAnchorEl, setLinkAnchorEl] = useState<HTMLButtonElement | null>(
    null,
  );
  const [linkUrl, setLinkUrl] = useState("");
  const [linkText, setLinkText] = useState("");
  const [linkNewTab, setLinkNewTab] = useState(false);

  // Focus editor helper
  const focusEditor = useCallback(() => {
    editor.focus();
  }, [editor]);

  const updateToolbar = useCallback(() => {
    setHasContent($getRoot().getTextContent().length > 0);
    const selection = $getSelection();
    if ($isRangeSelection(selection)) {
      setIsBold(selection.hasFormat("bold"));
      setIsItalic(selection.hasFormat("italic"));
      setIsUnderline(selection.hasFormat("underline"));
      setIsStrikethrough(selection.hasFormat("strikethrough"));
      setIsInlineCode(selection.hasFormat("code"));

      const node = selection.anchor.getNode();
      const parent = node?.getParent();
      setIsLink($isLinkNode(parent) || $isLinkNode(node));

      const listNode = $getNearestNodeOfType(node, ListNode);
      const nodeListType = listNode?.getListType();
      setListType(
        nodeListType === "bullet" || nodeListType === "number"
          ? nodeListType
          : null,
      );

      let element: ReturnType<typeof selection.anchor.getNode>;
      try {
        element =
          selection.anchor.type === "element"
            ? selection.anchor.getNode()
            : selection.anchor.getNode().getTopLevelElementOrThrow();
      } catch {
        setBlockVariant("body1");
        setIsCode(false);
        setElementAlign("");
        return;
      }
      setIsCode($isCodeNode(element));

      const formatType =
        "getFormatType" in element &&
        typeof element.getFormatType === "function"
          ? (element.getFormatType() as ElementFormatType)
          : "";
      setElementAlign(formatType);

      if ($isHeadingNode(element)) {
        setBlockVariant(element.getTag());
      } else if ($isQuoteNode(element)) {
        setBlockVariant("quote");
      } else if ($isCodeNode(element)) {
        setBlockVariant("body1");
      } else {
        setBlockVariant("body1");
      }
    }
  }, []);

  useEffect(() => {
    return mergeRegister(
      editor.registerCommand(
        SELECTION_CHANGE_COMMAND,
        () => {
          updateToolbar();
          return false;
        },
        COMMAND_PRIORITY_CRITICAL,
      ),
      editor.registerUpdateListener(({ editorState }) => {
        editorState.read(() => {
          updateToolbar();
        });
      }),
      editor.registerCommand(
        CAN_UNDO_COMMAND,
        (payload: boolean) => {
          setCanUndo(payload);
          return false;
        },
        COMMAND_PRIORITY_CRITICAL,
      ),
      editor.registerCommand(
        CAN_REDO_COMMAND,
        (payload: boolean) => {
          setCanRedo(payload);
          return false;
        },
        COMMAND_PRIORITY_CRITICAL,
      ),
    );
  }, [editor, updateToolbar]);

  const onFormatText = (
    format: "bold" | "italic" | "underline" | "strikethrough" | "code",
  ) => {
    focusEditor();
    editor.dispatchCommand(FORMAT_TEXT_COMMAND, format);
  };

  /**
   * Indent / Outdent / alignment. In the reply box (`enterInsertsLineBreak`) they apply
   * to the selected lines only, like a list or heading conversion: the selected
   * `<br>`-separated lines become paragraphs of their own first (blank lines kept), in
   * the same update so undo is one step. Elsewhere the command runs as it always did.
   */
  const dispatchPerLine = <P,>(command: LexicalCommand<P>, payload: P) => {
    editor.update(() => {
      // A caret on the root (a click into an empty editor) has no block to indent/align.
      $caretOnRootIntoBlock();
      if (!enterInsertsLineBreak) {
        editor.dispatchCommand(command, payload);
        return;
      }
      const selection = $getSelection();
      if ($isRangeSelection(selection)) $splitSelectedLinesIntoParagraphs(selection);
      editor.dispatchCommand(command, payload);
    });
  };

  const onFormatAlign = (format: ElementFormatType) => {
    focusEditor();
    dispatchPerLine(FORMAT_ELEMENT_COMMAND, format);
  };

  const imageInputRef = useRef<HTMLInputElement | null>(null);

  const onImageUpload = (e: React.ChangeEvent<HTMLInputElement>) => {
    focusEditor();
    const file = e.target.files?.[0];
    if (file) {
      const resetInput = () => {
        if (imageInputRef.current) imageInputRef.current.value = "";
      };
      if (
        !ALLOWED_IMAGE_MIME_TYPES.includes(
          file.type as (typeof ALLOWED_IMAGE_MIME_TYPES)[number],
        )
      ) {
        showError(
          `Image "${file.name}" has an unsupported format${file.type ? ` (${file.type})` : ""}. Allowed formats: ${ALLOWED_IMAGE_TYPES_LABEL}.`,
        );
        resetInput();
        return;
      }
      const maxImageBytes = maxInlineImagesBytes;
      if (file.size > maxImageBytes) {
        showError(
          `Image "${file.name}" exceeds the maximum allowed size of ${formatMegabytes(maxImageBytes)}. Please choose a smaller file.`,
        );
        resetInput();
        return;
      }
      if (!imageUploader) {
        showError(imagePasteRefusalMessage("disabled", maxImageBytes));
        resetInput();
        return;
      }
      const refusal = inlineImageRefusal(inlineImagesInEditor(editor), file.size, maxImageBytes);
      if (refusal) {
        showError(refusal === "count" ? MAX_COMMENT_IMAGES_MESSAGE : inlineImagesTotalMessage(maxImageBytes));
        resetInput();
        return;
      }
      const src = imageUploader(file);
      rememberInlineImageSize(src, file.size);
      editor.focus(() => {
        editor.dispatchCommand(INSERT_IMAGE_COMMAND, { src, altText: file.name });
      });
      resetInput();
      return;
    }
  };

  /**
   * See `enterInsertsLineBreak`: one list item per selected line, not one holding
   * `<br>`s, and the selected blank lines are dropped rather than made empty
   * items. Split and conversion share one update, so undo is a single step.
   */
  const insertListFromLines = (command: LexicalCommand<void>) => {
    if (!enterInsertsLineBreak) {
      editor.dispatchCommand(command, undefined);
      return;
    }
    editor.update(() => {
      // Chrome leaves a click into an empty editor as a caret on the root: put it in a
      // paragraph first so the split and the list command both see a usable selection.
      $caretOnRootIntoBlock();
      const selection = $getSelection();
      if ($isRangeSelection(selection)) {
        $splitSelectedLinesIntoParagraphs(selection, { dropBlankLines: true });
      }
      editor.dispatchCommand(command, undefined);
    });
  };

  const onFormatCode = () => {
    focusEditor();
    editor.update(() => {
      $caretOnRootIntoBlock();
      const selection = $getSelection();
      if ($isRangeSelection(selection)) {
        if (isCode) {
          $setBlocksType(selection, () => $createParagraphNode());
        } else {
          $setBlocksType(selection, () => $createCodeNode());
        }
      }
    });
  };

  /**
   * `$setBlocksType` replaces the selected blocks and leaves a fresh selection; the
   * object read before it points at removed nodes (`$patchStyleText` then throws "no
   * common ancestor" over 2+ blocks and the whole update is dropped), so re-read it.
   */
  const $patchConverted = (style: Record<string, string | null>) => {
    const converted = $getSelection();
    if ($isRangeSelection(converted)) $patchStyleText(converted, style);
  };

  const onBlockChange = (e: React.ChangeEvent<HTMLSelectElement>) => {
    focusEditor();
    const blockType = e.target.value;
    setBlockVariant(blockType);
    editor.update(() => {
      // A truly empty editor has its caret on the root; convert a paragraph, not the root.
      $caretOnRootIntoBlock();
      const selection = $getSelection();
      if (!$isRangeSelection(selection)) return;
      if (blockType.startsWith("h")) {
        if (enterInsertsLineBreak) $splitSelectedLinesIntoParagraphs(selection);
        const level = parseInt(blockType.substring(1));
        $setBlocksType(selection, () =>
          $createHeadingNode(`h${level}` as "h1" | "h2" | "h3" | "h4" | "h5" | "h6"),
        );
        $patchConverted({ "font-size": null });
      } else if (blockType === "quote") {
        $setBlocksType(selection, () => $createQuoteNode());
        $patchConverted({ "font-size": null });
      } else {
        $setBlocksType(selection, () => $createParagraphNode());
        const typo = theme.typography[blockType as keyof typeof theme.typography] as {
          fontSize?: string | number;
        };
        const fontSize = typo?.fontSize ?? theme.typography.body1.fontSize;
        $patchConverted({ "font-size": String(fontSize) });
      }
    });
  };

  const resetLinkFields = () => {
    setLinkUrl("");
    setLinkText("");
    setLinkNewTab(false);
  };

  const onLinkClick = (event: React.MouseEvent<HTMLElement>) => {
    focusEditor();
    if (isLink) {
      editor.dispatchCommand(TOGGLE_LINK_COMMAND, null);
    } else {
      resetLinkFields();
      setLinkAnchorEl(event.currentTarget as HTMLButtonElement);
      // getTextContent needs an active editor state, so read inside the editor.
      const selectedText = editor.getEditorState().read(() => {
        const selection = $getSelection();
        return $isRangeSelection(selection) ? selection.getTextContent() : null;
      });
      if (selectedText !== null) setLinkText(selectedText);
    }
  };

  const onLinkSubmit = () => {
    focusEditor();
    const sanitized = sanitizeUrl(linkUrl);
    if (sanitized) {
      editor.update(() => {
        const selection = $getSelection();
        if ($isRangeSelection(selection)) {
          if (linkText && linkText !== selection.getTextContent()) {
            selection.insertText(linkText);
            const afterInsert = $getSelection();
            if ($isRangeSelection(afterInsert)) {
              const endKey = afterInsert.anchor.key;
              const endOffset = afterInsert.anchor.offset;
              const startOffset = Math.max(0, endOffset - linkText.length);
              const rangeSelection = $createRangeSelection();
              rangeSelection.anchor.set(endKey, startOffset, "text");
              rangeSelection.focus.set(endKey, endOffset, "text");
              $setSelection(rangeSelection);
            }
          }
          editor.dispatchCommand(
            TOGGLE_LINK_COMMAND,
            allowLinkNewTab
              ? {
                  url: sanitized,
                  target: linkNewTab ? "_blank" : undefined,
                  rel: linkNewTab ? "noopener noreferrer" : undefined,
                }
              : sanitized,
          );
        }
      });
    }
    setLinkAnchorEl(null);
    resetLinkFields();
  };

  const [canScrollLeft, setCanScrollLeft] = useState(false);
  const [canScrollRight, setCanScrollRight] = useState(false);
  const toolbarScrollRef = useRef<HTMLDivElement | null>(null);

  const scrollRef = useCallback((node: HTMLDivElement | null) => {
    toolbarScrollRef.current = node;
  }, []);

  useEffect(() => {
    const node = toolbarScrollRef.current;
    if (!node) return;
    const checkScroll = () => {
      setCanScrollLeft(node.scrollLeft > 0);
      setCanScrollRight(
        node.scrollLeft < node.scrollWidth - node.clientWidth - 1,
      );
    };
    checkScroll();
    node.addEventListener("scroll", checkScroll);
    window.addEventListener("resize", checkScroll);
    return () => {
      node.removeEventListener("scroll", checkScroll);
      window.removeEventListener("resize", checkScroll);
    };
  }, []);

  const scroll = useCallback((direction: "left" | "right") => {
    scrollElement(toolbarScrollRef, direction);
  }, []);

  return (
    <Box
      sx={{
        position: "relative",
        opacity: disabled ? 0.5 : 1,
        transition: "opacity 0.2s",
        width: "100%",
        display: "flex",
        alignItems: "center",
        mb: 1, // Move margin here
      }}
    >
      {canScrollLeft && (
        <Box
          sx={{
            display: "flex",
            alignItems: "center",
            mr: 0.5,
            flexShrink: 0,
          }}
        >
          <IconButton
            size="small"
            onClick={() => scroll("left")}
            aria-label="Scroll toolbar left"
            sx={{
              color: "text.secondary",
              "&:hover": { color: "primary.main", bgcolor: "action.hover" },
            }}
          >
            <ChevronLeft size={16} />
          </IconButton>
        </Box>
      )}

      <Box
        ref={scrollRef}
        sx={{
          overflowX: "auto",
          overflowY: "hidden",
          flex: 1,
          minWidth: 0,
          msOverflowStyle: "none",
          scrollbarWidth: "none",
          "&::-webkit-scrollbar": {
            display: "none",
          },
        }}
      >
        <Stack
          direction="row"
          spacing={0.25}
          sx={{
            flexWrap: "nowrap",
            gap: 0.25,
            width: "max-content",
            ...(disabled && { pointerEvents: "none" }),
          }}
        >
          <Tooltip title="Undo">
            <span>
              <ToggleButton
                size="small"
                value="undo"
                disabled={!canUndo}
                onClick={() => {
                  focusEditor();
                  editor.dispatchCommand(UNDO_COMMAND, undefined);
                }}
              >
                <UndoIcon size={16} />
              </ToggleButton>
            </span>
          </Tooltip>
          <Tooltip title="Redo">
            <span>
              <ToggleButton
                size="small"
                value="redo"
                disabled={!canRedo}
                onClick={() => {
                  focusEditor();
                  editor.dispatchCommand(REDO_COMMAND, undefined);
                }}
              >
                <RedoIcon size={16} />
              </ToggleButton>
            </span>
          </Tooltip>

          {!isDescribeIssue && (
            <>
              <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />

              <Tooltip title="Font variant">
                <Box
                  component="span"
                  sx={{
                    display: "inline-flex",
                    alignItems: "center",
                  }}
                >
                  <select
                    aria-label="Font variant"
                    value={blockVariant}
                    onChange={onBlockChange}
                    onClick={(e) => e.stopPropagation()}
                    style={{
                      height: 28,
                      padding: "0 4px",
                      fontSize: theme.typography.body2.fontSize as string,
                      border: `1px solid ${theme.palette.divider}`,
                      borderRadius: 4,
                      backgroundColor: "transparent",
                      color: "inherit",
                      cursor: "pointer",
                      outline: "none",
                    }}
                  >
                    {[
                      ...(markdownMode
                        ? RICH_TEXT_BLOCK_TAGS.filter(
                            ({ value }) => value.startsWith("h") || value === "body1",
                          ).map((tag) => (tag.value === "body1" ? { ...tag, label: "Paragraph" } : tag))
                        : RICH_TEXT_BLOCK_TAGS),
                      {
                        value: "quote",
                        label: "Quote",
                        variant: "quote" as const,
                      },
                    ].map(({ value, label }) => (
                      <option
                        key={value}
                        value={value}
                        style={{
                          backgroundColor: theme.palette.background.paper,
                          color: theme.palette.text.primary,
                        }}
                      >
                        {label}
                      </option>
                    ))}
                  </select>
                </Box>
              </Tooltip>

              <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />
            </>
          )}

          <Tooltip title="Bold">
            <ToggleButton
              size="small"
              value="bold"
              selected={isBold}
              onClick={() => onFormatText("bold")}
            >
              <Bold size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Italic">
            <ToggleButton
              size="small"
              value="italic"
              selected={isItalic}
              onClick={() => onFormatText("italic")}
            >
              <Italic size={16} />
            </ToggleButton>
          </Tooltip>

          {!markdownMode && (
            <Tooltip title="Underline">
              <ToggleButton
                size="small"
                value="underline"
                selected={isUnderline}
                onClick={() => onFormatText("underline")}
              >
                <Underline size={16} />
              </ToggleButton>
            </Tooltip>
          )}

          <Tooltip title="Strikethrough">
            <ToggleButton
              size="small"
              value="strikethrough"
              selected={isStrikethrough}
              onClick={() => onFormatText("strikethrough")}
            >
              <Strikethrough size={16} />
            </ToggleButton>
          </Tooltip>

          {!markdownMode && (
            <>
          <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />

          <Tooltip title="Align Left">
            <ToggleButton
              size="small"
              value="left"
              selected={
                elementAlign === "left" || (elementAlign === "" && hasContent)
              }
              onClick={() => onFormatAlign("left")}
            >
              <AlignLeft size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Align Center">
            <ToggleButton
              size="small"
              value="center"
              selected={elementAlign === "center"}
              onClick={() => onFormatAlign("center")}
            >
              <AlignCenter size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Align Right">
            <ToggleButton
              size="small"
              value="right"
              selected={elementAlign === "right"}
              onClick={() => onFormatAlign("right")}
            >
              <AlignRight size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Justify">
            <ToggleButton
              size="small"
              value="justify"
              selected={elementAlign === "justify"}
              onClick={() => onFormatAlign("justify")}
            >
              <AlignJustify size={16} />
            </ToggleButton>
          </Tooltip>

          <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />

          <Tooltip title="Indent">
            <ToggleButton
              size="small"
              value="indent"
              onClick={() => {
                focusEditor();
                dispatchPerLine(INDENT_CONTENT_COMMAND, undefined);
              }}
            >
              <Indent size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Outdent">
            <ToggleButton
              size="small"
              value="outdent"
              onClick={() => {
                focusEditor();
                dispatchPerLine(OUTDENT_CONTENT_COMMAND, undefined);
              }}
            >
              <Outdent size={16} />
            </ToggleButton>
          </Tooltip>

          <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />
            </>
          )}
          {markdownMode && <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />}

          <Tooltip title="Bullet List">
            <ToggleButton
              size="small"
              value="bullet"
              selected={listType === "bullet"}
              onClick={() => {
                focusEditor();
                if (listType === "bullet") {
                  editor.dispatchCommand(REMOVE_LIST_COMMAND, undefined);
                } else {
                  insertListFromLines(INSERT_UNORDERED_LIST_COMMAND);
                }
              }}
            >
              <List size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Numbered List">
            <ToggleButton
              size="small"
              value="numbered"
              selected={listType === "number"}
              onClick={() => {
                focusEditor();
                if (listType === "number") {
                  editor.dispatchCommand(REMOVE_LIST_COMMAND, undefined);
                } else {
                  insertListFromLines(INSERT_ORDERED_LIST_COMMAND);
                }
              }}
            >
              <ListOrdered size={16} />
            </ToggleButton>
          </Tooltip>

          <Divider orientation="vertical" flexItem sx={{ mx: 1 }} />

          <Tooltip title="Link">
            <ToggleButton
              size="small"
              value="link"
              selected={isLink}
              onClick={onLinkClick}
            >
              <LinkIcon size={16} />
            </ToggleButton>
          </Tooltip>

          <Popover
            open={Boolean(linkAnchorEl)}
            anchorEl={linkAnchorEl}
            onClose={() => {
              setLinkAnchorEl(null);
              resetLinkFields();
            }}
            anchorOrigin={{
              vertical: "bottom",
              horizontal: "left",
            }}
            PaperProps={{
              sx: { borderRadius: 2, boxShadow: theme.shadows[3] },
            }}
          >
            <Box
              sx={{
                p: 1.5,
                display: "flex",
                flexDirection: "column",
                gap: 1.5,
              }}
            >
              <TextField
                label="URL"
                size="small"
                fullWidth
                value={linkUrl}
                onChange={(e) => setLinkUrl(e.target.value)}
                autoFocus
                slotProps={{
                  input: { sx: { fontSize: "0.8125rem" } },
                  inputLabel: { sx: { fontSize: "0.8125rem" } },
                }}
              />
              <TextField
                label="Text (Optional)"
                size="small"
                fullWidth
                value={linkText}
                onChange={(e) => setLinkText(e.target.value)}
                slotProps={{
                  input: { sx: { fontSize: "0.8125rem" } },
                  inputLabel: { sx: { fontSize: "0.8125rem" } },
                }}
              />
              {allowLinkNewTab && (
                <FormControlLabel
                  control={
                    <Checkbox
                      size="small"
                      checked={linkNewTab}
                      onChange={(e) => setLinkNewTab(e.target.checked)}
                    />
                  }
                  label="Open in new tab"
                  slotProps={{ typography: { sx: { fontSize: "0.8125rem" } } }}
                  sx={{ mx: 0 }}
                />
              )}
              <Button
                variant="contained"
                size="small"
                onClick={onLinkSubmit}
                disabled={!linkUrl}
                fullWidth
                sx={{ textTransform: "none", py: 0.5 }}
              >
                Add Link
              </Button>
            </Box>
          </Popover>

          <Tooltip title="Inline Code">
            <ToggleButton
              size="small"
              value="inline-code"
              selected={isInlineCode}
              onClick={() => onFormatText("code")}
            >
              <Code2 size={16} />
            </ToggleButton>
          </Tooltip>

          <Tooltip title="Code Block">
            <ToggleButton
              size="small"
              value="code-block"
              selected={isCode}
              onClick={onFormatCode}
            >
              <Code size={16} />
            </ToggleButton>
          </Tooltip>

          {!isDescribeIssue && !markdownMode && (
            <>
              {imageUploader && (
                <Tooltip title="Upload Image">
                  <ToggleButton size="small" component="label" value="image">
                    <ImageIcon size={16} />
                    <input
                      ref={imageInputRef}
                      type="file"
                      hidden
                      accept={ALLOWED_IMAGE_MIME_TYPES.join(",")}
                      onChange={onImageUpload}
                    />
                  </ToggleButton>
                </Tooltip>
              )}

              {onAttachmentClick && (
                <Tooltip title={attachDisabledReason ?? "Attach File"}>
                  <span>
                    <ToggleButton
                      size="small"
                      value="attachment"
                      disabled={!!attachDisabledReason}
                      aria-label={attachDisabledReason ?? "Attach File"}
                      onClick={() => {
                        focusEditor();
                        onAttachmentClick();
                      }}
                    >
                      <Paperclip size={16} />
                    </ToggleButton>
                  </span>
                </Tooltip>
              )}
            </>
          )}
        </Stack>
      </Box>

      {canScrollRight && (
        <Box
          sx={{
            display: "flex",
            alignItems: "center",
            ml: 0.5,
            flexShrink: 0,
          }}
        >
          <IconButton
            size="small"
            onClick={() => scroll("right")}
            aria-label="Scroll toolbar right"
            sx={{
              color: "text.secondary",
              "&:hover": { color: "primary.main", bgcolor: "action.hover" },
            }}
          >
            <ChevronRight size={16} />
          </IconButton>
        </Box>
      )}

      {showKeyboardHint && !disabled && (
        <Box
          sx={{
            display: "flex",
            flexDirection: "row",
            flexShrink: 0,
            pl: 1,
          }}
        >
          {enterToSubmit ? (
            <Typography
              component="span"
              variant="caption"
              sx={{
                color: "text.secondary",
                whiteSpace: "nowrap",
                lineHeight: 1.4,
              }}
            >
              <Typography component="span" variant="caption" fontWeight={600}>
                Shift+Enter
              </Typography>
              {" for new line and "}
              <Typography component="span" variant="caption" fontWeight={600}>
                Enter
              </Typography>
              {" to send"}
            </Typography>
          ) : (
            <Typography
              component="span"
              variant="caption"
              sx={{
                color: "text.secondary",
                whiteSpace: "nowrap",
                lineHeight: 1.4,
              }}
            >
              <Typography component="span" variant="caption" fontWeight={600}>
                Ctrl+Enter
              </Typography>
              {" (or "}
              <Typography component="span" variant="caption" fontWeight={600}>
                ⌘+Enter
              </Typography>
              {") to send"}
            </Typography>
          )}
        </Box>
      )}
    </Box>
  );
};

export default Toolbar;

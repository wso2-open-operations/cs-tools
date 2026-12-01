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
  Alert,
  Autocomplete,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Switch,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useRef, useState, type JSX } from "react";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import { useGetProductRepoMapping } from "@features/csm-cases/api/useGetProductRepoMapping";
import {
  productDiscussionLinkErrorMessage,
  useLinkProductDiscussion,
  useSearchProductDiscussionsForLink,
  type LinkProductDiscussionInput,
} from "@features/csm-cases/api/useProductDiscussionLinks";
import { ProductDiscussionSlaStanding } from "@features/csm-cases/components/ProductDiscussionSlaStanding";
import type { ProductDiscussionSummary } from "@features/csm-cases/types/productWorkItems";
import { parseProductDiscussionLinkQuery } from "@features/csm-cases/utils/productDiscussionLinkQuery";
import {
  productDiscussionStatusColor,
  productDiscussionStatusLabel,
} from "@features/csm-cases/utils/productWorkItems";

interface LinkProductDiscussionDialogProps {
  caseId: string;
  caseNumber?: string;
  /** The case's product, used to find the repository the search starts in. */
  productName?: string;
  onClose: () => void;
  onLinked?: () => void;
}

type LinkOption =
  | { kind: "item"; key: string; item: ProductDiscussionSummary }
  | { kind: "github"; key: string; owner: string; repository: string; issueNumber: number };

const ALREADY_LINKED = "Already linked to this case";
const RESOLVED_OR_CLOSED = "Resolved or closed";

function itemOption(item: ProductDiscussionSummary): LinkOption {
  return { kind: "item", key: item.id, item };
}

function optionLabel(option: LinkOption): string {
  return option.kind === "item"
    ? `${option.item.github.repository}#${option.item.github.issueNumber}`
    : `${option.owner}/${option.repository}#${option.issueNumber}`;
}

/** Why an option can't be chosen, or null when it can. Already-linked wins. */
function disabledReason(option: LinkOption, caseId: string): string | null {
  if (option.kind !== "item") return null;
  const { item } = option;
  const linked = item.linkedCases
    ? item.linkedCases.some((c) => c.id === caseId)
    : item.case?.id === caseId;
  if (linked) return ALREADY_LINKED;
  if (item.resolvedOrClosed) return RESOLVED_OR_CLOSED;
  return null;
}

function linkedCount(item: ProductDiscussionSummary): number {
  return item.linkedCases?.length ?? (item.case ? 1 : 0);
}

function sameIssue(item: ProductDiscussionSummary, owner: string, repository: string, n: number): boolean {
  return (
    item.github.owner.toLowerCase() === owner.toLowerCase() &&
    item.github.repository.toLowerCase() === repository.toLowerCase() &&
    item.github.issueNumber === n
  );
}

const GITHUB_NOTICE = "A comment naming this case will be posted on the GitHub issue.";

/**
 * Links an existing product discussion (an internal GitHub issue) to this case, so
 * one issue can serve many cases. Search starts in the case product's
 * repository; "All repositories" widens it. A GitHub issue the portal does
 * not know yet can be registered from its URL. Render it only while open so
 * its state resets.
 */
export default function LinkProductDiscussionDialog({
  caseId,
  caseNumber,
  productName,
  onClose,
  onLinked,
}: LinkProductDiscussionDialogProps): JSX.Element {
  const mapping = useGetProductRepoMapping(productName);
  const mappingPending = mapping.isLoading;
  const scope =
    mapping.data?.owner && mapping.data?.repository
      ? { owner: mapping.data.owner, repository: mapping.data.repository }
      : null;

  const [allRepos, setAllRepos] = useState(false);
  const [term, setTerm] = useState("");
  const [selected, setSelected] = useState<LinkOption | null>(null);
  const debounced = useDebouncedValue(term, 300);
  const link = useLinkProductDiscussion(caseId);

  const scoped = scope !== null && !allRepos;
  const search = useSearchProductDiscussionsForLink(debounced, scoped ? scope : null, !mappingPending);
  const parsed = parseProductDiscussionLinkQuery(term);

  const parsedDebounced = parseProductDiscussionLinkQuery(debounced);
  // The search matches the number as a substring too, so for a named issue keep only that issue.
  const namedIssue =
    parsedDebounced.kind === "url" || parsedDebounced.kind === "ref" ? parsedDebounced : null;
  const namedOwner = namedIssue ? (namedIssue.owner ?? (scoped ? scope.owner : undefined)) : undefined;
  const items = (search.data ?? []).filter(
    (i) =>
      !namedIssue ||
      (i.github.issueNumber === namedIssue.issueNumber &&
        i.github.repository.toLowerCase() === namedIssue.repository.toLowerCase() &&
        (!namedOwner || i.github.owner.toLowerCase() === namedOwner.toLowerCase())),
  );
  const options: LinkOption[] = items.map(itemOption);
  const githubTarget =
    namedIssue && namedOwner
      ? {
          owner: namedOwner,
          repository: namedIssue.repository,
          issueNumber: namedIssue.issueNumber,
        }
      : null;
  const needsOwner = namedIssue !== null && !namedOwner;
  if (
    githubTarget &&
    search.isSuccess &&
    !items.some((i) => sameIssue(i, githubTarget.owner, githubTarget.repository, githubTarget.issueNumber))
  ) {
    options.unshift({
      kind: "github",
      key: `gh:${optionLabel({ kind: "github", key: "", ...githubTarget })}`,
      ...githubTarget,
    });
  }
  if (selected && !options.some((o) => o.key === selected.key)) options.push(selected);

  const canLink = selected !== null && disabledReason(selected, caseId) === null;

  const inFlight = useRef(false);
  const submit = (): void => {
    if (!selected || !canLink || link.isPending || inFlight.current) return;
    inFlight.current = true;
    const input: LinkProductDiscussionInput =
      selected.kind === "item"
        ? { workItemId: selected.item.id }
        : { owner: selected.owner, repository: selected.repository, issueNumber: selected.issueNumber };
    link.mutate(input, {
      onSuccess: () => {
        onLinked?.();
        onClose();
      },
      onSettled: () => {
        inFlight.current = false;
      },
    });
  };

  const forcedRepo = parsed.kind === "url" || (parsed.kind === "ref" && !!parsed.owner);
  let scopeCaption: string;
  if (mappingPending) scopeCaption = "Looking up the case's product repository…";
  else if (!scope)
    scopeCaption = "Searching all repositories. The case's product has no repository mapping.";
  else if (scoped) scopeCaption = `Searching ${scope.owner}/${scope.repository}`;
  else scopeCaption = "Searching all repositories";

  return (
    <Dialog open onClose={link.isPending ? undefined : onClose} maxWidth="sm" fullWidth>
      <DialogTitle>Link existing discussion</DialogTitle>
      <DialogContent dividers>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
          {caseNumber && (
            <Typography variant="caption" color="text.secondary">
              {`Links an existing product discussion to case ${caseNumber}.`}
            </Typography>
          )}

          <Autocomplete<LinkOption>
            options={options}
            value={selected}
            onChange={(_e, next) => setSelected(next)}
            inputValue={term}
            onInputChange={(_e, next) => setTerm(next)}
            filterOptions={(all) => all}
            getOptionLabel={optionLabel}
            getOptionKey={(o) => o.key}
            isOptionEqualToValue={(a, b) => a.key === b.key}
            getOptionDisabled={(o) => disabledReason(o, caseId) !== null}
            loading={search.isFetching || mappingPending || term.trim() !== debounced.trim()}
            loadingText="Searching…"
            noOptionsText={
              search.isError
                ? "The search failed."
                : parsed.kind === "empty"
                  ? "Type to search."
                  : needsOwner
                    ? "Add the owner: owner/repo#n or paste the issue URL"
                    : "No matching product discussions."
            }
            disabled={link.isPending}
            renderInput={(params) => (
              <TextField
                {...params}
                autoFocus
                label="Product discussion"
                placeholder="repo#123, PD number, title words, or a GitHub issue URL"
                error={search.isError}
                helperText={search.isError ? productDiscussionLinkErrorMessage(search.error, "The search failed.") : undefined}
              />
            )}
            renderOption={(props, option) => {
              const { key, ...rest } = props as typeof props & { key?: string };
              const reason = disabledReason(option, caseId);
              if (option.kind === "github") {
                return (
                  <li key={key} {...rest}>
                    <Typography variant="body2">
                      {`Link ${optionLabel(option)} from GitHub`}
                    </Typography>
                  </li>
                );
              }
              const { item } = option;
              const n = linkedCount(item);
              return (
                <li key={key} {...rest}>
                  <Box sx={{ display: "flex", flexDirection: "column", gap: 0.25, minWidth: 0, width: "100%" }}>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1, minWidth: 0 }}>
                      <Typography variant="body2" sx={{ fontWeight: 700, flexShrink: 0 }}>
                        {optionLabel(option)}
                      </Typography>
                      <Typography variant="body2" noWrap sx={{ flex: 1, minWidth: 0 }}>
                        {item.title}
                      </Typography>
                      <Chip
                        size="small"
                        variant="outlined"
                        color={productDiscussionStatusColor(item)}
                        label={productDiscussionStatusLabel(item)}
                      />
                    </Box>
                    <Typography variant="caption" color="text.secondary">
                      {n === 0 ? "Not linked to a case" : `Linked to ${n} case${n === 1 ? "" : "s"}`}
                    </Typography>
                    {reason && (
                      <Typography variant="caption" color="error">
                        {reason}
                      </Typography>
                    )}
                  </Box>
                </li>
              );
            }}
          />

          <Box>
            <FormControlLabel
              control={
                <Switch
                  size="small"
                  checked={!scoped}
                  disabled={!scope || link.isPending}
                  onChange={(e) => setAllRepos(e.target.checked)}
                />
              }
              label="All repositories"
            />
            <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
              {scopeCaption}
            </Typography>
            {forcedRepo && (
              <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                A URL or owner/repo#number is always searched in its own repository.
              </Typography>
            )}
          </Box>

          {selected && canLink && (
            <Box
              data-testid="link-confirm-summary"
              sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5, display: "flex", flexDirection: "column", gap: 1 }}
            >
              {selected.kind === "github" ? (
                <Typography variant="body2">
                  {`${optionLabel(selected)} will be read from GitHub and linked.`}
                </Typography>
              ) : (
                <>
                  <Typography variant="body2" sx={{ fontWeight: 600 }}>
                    {`${selected.item.github.owner}/${optionLabel(selected)} — ${selected.item.title}`}
                  </Typography>
                  <Box sx={{ display: "flex", alignItems: "flex-start", gap: 2, flexWrap: "wrap" }}>
                    <Chip
                      size="small"
                      variant="outlined"
                      color={productDiscussionStatusColor(selected.item)}
                      label={productDiscussionStatusLabel(selected.item)}
                    />
                    <ProductDiscussionSlaStanding sla={selected.item.sla} />
                  </Box>
                  <Typography variant="body2">
                    {`Linked cases: ${
                      selected.item.linkedCases && selected.item.linkedCases.length > 0
                        ? selected.item.linkedCases
                            .map((c) => (c.originating ? `${c.number} (raised from)` : c.number))
                            .join(", ")
                        : selected.item.case
                          ? selected.item.case.number
                          : "None"
                    }`}
                  </Typography>
                </>
              )}
              <Alert severity="info">{GITHUB_NOTICE}</Alert>
            </Box>
          )}

          {link.isError && (
            <Alert severity="error">
              {productDiscussionLinkErrorMessage(link.error, "Could not link the product discussion. Try again.")}
            </Alert>
          )}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={link.isPending}>
          Cancel
        </Button>
        <Button variant="contained" onClick={submit} disabled={!canLink || link.isPending} loading={link.isPending}>
          Link
        </Button>
      </DialogActions>
    </Dialog>
  );
}

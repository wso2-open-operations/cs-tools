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


import { Autocomplete, Box, Checkbox, Link, ListItemText, ListSubheader, TextField, Tooltip } from "@wso2/oxygen-ui";
import type * as React from "react";
import type { JSX, ReactNode } from "react";
import { MAX_PROJECT_DEPLOYMENT_FILTER_VALUES } from "@features/csm-projects/utils/projectFilters";

/**
 * The Select-based value controls in the Advanced builder rows (Project state,
 * Deployment type, ...) are 38.7px tall in this theme, while a small Autocomplete's
 * input is 35.7px, so a looked-up picker would sit 3px short of the Field and
 * Operator boxes in its own row. The input is lifted to match, and kept on one
 * line (the selection is one ellipsised line, see below).
 */
export const BUILDER_VALUE_CONTROL_HEIGHT = 38.7;

export interface FilterOption {
  id: string;
  label: string;
  /** Options with the same group sit together under that heading. */
  group?: string;
}

interface ProjectFilterMultiSelectProps {
  id: string;
  options: FilterOption[];
  /** Selected option ids. */
  values: string[];
  onChange: (next: string[]) => void;
  loading?: boolean;
  /** The lookup failed: said under the field, with a retry. */
  error?: boolean;
  onRetry?: () => void;
  /** What failed to load, for the retry message (e.g. "Products"). */
  errorLabel?: string;
  /** The field's label (it sits in the box like a placeholder while nothing is
   *  selected, so a disabled field can say why). Defaults to "Value(s)", like every
   *  other row. */
  label?: string;
  /** Shown while nothing is selected and the field is focused. */
  placeholder?: string;
  noOptionsText?: string;
  disabled?: boolean;
  /** Explains a disabled field on hover, like MultiSelectField's. */
  disabledTooltip?: string;
  /** The most that can be selected; the search refuses more (400). Once it is
   *  reached the unselected options are disabled and the field says so, while
   *  deselecting stays possible. */
  maxSelected?: number;
}

/**
 * The look every projects list filter with a looked-up list shares with the Region
 * picker: a small outlined Autocomplete, one checkbox row per option, and the
 * selection written as one ellipsised line of text with the full list on hover, so
 * the row keeps the same fixed height next to its siblings however much is chosen.
 * A selected id the list does not (yet) hold, as from a shared link, still shows
 * (as its id) and can be removed.
 */
export default function ProjectFilterMultiSelect({
  id,
  options,
  values,
  onChange,
  loading,
  error,
  onRetry,
  errorLabel = "Options",
  label = "Value(s)",
  placeholder,
  noOptionsText = "No matches",
  disabled,
  disabledTooltip,
  maxSelected = MAX_PROJECT_DEPLOYMENT_FILTER_VALUES,
}: ProjectFilterMultiSelectProps): JSX.Element {
  const known = new Map(options.map((o) => [o.id, o]));
  const all: FilterOption[] = [...options];
  for (const v of values) if (!known.has(v)) all.push({ id: v, label: v });
  const byId = new Map(all.map((o) => [o.id, o]));
  const selected = values.map((v) => byId.get(v) as FilterOption);
  const grouped = all.some((o) => o.group);
  const atLimit = values.length >= maxSelected;

  const field = (
    <Autocomplete<FilterOption, true, false, false>
      multiple
      size="small"
      id={id}
      options={all}
      value={selected}
      loading={loading}
      disabled={disabled}
      disableCloseOnSelect
      sx={{ "& .MuiAutocomplete-inputRoot": { flexWrap: "nowrap", minHeight: BUILDER_VALUE_CONTROL_HEIGHT } }}
      groupBy={grouped ? (o) => o.group ?? "" : undefined}
      // A plain heading that scrolls with its options: this theme's paper is
      // translucent, so a sticky one lets the options scrolled under it show through.
      renderGroup={(params) => (
        <li key={params.key}>
          <ListSubheader sx={{ position: "static", py: 0.5, px: 2, fontSize: 12, fontWeight: 600, lineHeight: "20px", bgcolor: "transparent" }}>
            {params.group}
          </ListSubheader>
          <ul style={{ padding: 0 }}>{params.children}</ul>
        </li>
      )}
      getOptionLabel={(o) => o.label}
      isOptionEqualToValue={(a, b) => a.id === b.id}
      getOptionDisabled={(o) => atLimit && !values.includes(o.id)}
      // Never more than the search takes, whatever else calls this.
      onChange={(_event, next) => onChange(next.map((o) => o.id).slice(0, maxSelected))}
      noOptionsText={error ? `${errorLabel} couldn't be loaded.` : noOptionsText}
      renderTags={(value) => {
        const displayText = value.map((o) => o.label).join(", ");
        const content = (
          <Box
            component="span"
            sx={{ flex: "1 1 0", minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", pl: 1 }}
          >
            {displayText}
          </Box>
        );
        return value.length === 1 ? content : <Tooltip title={displayText} placement="top">{content}</Tooltip>;
      }}
      renderOption={(props, option, { selected: isSelected }) => {
        const { key, ...liProps } = props as React.HTMLAttributes<HTMLLIElement> & { key: string };
        return (
          <li key={key} {...liProps} style={{ paddingTop: 2, paddingBottom: 2 }}>
            <Checkbox size="small" checked={isSelected} sx={{ mr: 1, p: 0.25 }} />
            <ListItemText primary={option.label} slotProps={{ primary: { style: { fontSize: 13 } } }} />
          </li>
        );
      }}
      renderInput={(params) => (
        <TextField
          {...params}
          label={label}
          placeholder={values.length ? undefined : placeholder}
          error={error}
          helperText={helper(error, errorLabel, onRetry) ?? (atLimit ? `You can choose up to ${maxSelected}.` : undefined)}
        />
      )}
    />
  );
  // A disabled field cannot be hovered, so its reason sits on a wrapper.
  return disabled && disabledTooltip ? (
    <Tooltip title={disabledTooltip} placement="top">
      <Box component="span" sx={{ display: "block" }}>{field}</Box>
    </Tooltip>
  ) : (
    field
  );
}

function helper(error: boolean | undefined, label: string, onRetry?: () => void): ReactNode {
  if (!error) return undefined;
  return (
    <>
      {label} couldn&apos;t be loaded.{" "}
      {onRetry && (
        <Link component="button" type="button" onClick={onRetry}>
          Try again
        </Link>
      )}
    </>
  );
}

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

// Project picker for the Usage tab: one type-ahead field (instead of a dropdown with a
// second search box inside it). Lists only projects that have published usage; the
// backend does that filtering. Loads the first page on open and the rest on scroll.
import { useEffect, useMemo, useState, type JSX, type UIEvent } from "react";
import { Autocomplete, Box, TextField, Typography } from "@wso2/oxygen-ui";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import { usePostApi } from "@features/csm-usage-metrics/api/useUsageMetricsApi";

const URL = "/usage-metrics/projects/search";
const PAGE_SIZE = 20;

interface ProjectItem {
  id: string;
  name: string;
  key: string;
}

interface ProjectsResponse {
  projects: ProjectItem[];
  totalRecords: number;
  offset: number;
}

interface Option {
  id: string;
  label: string;
  key?: string;
  name?: string;
}

export interface UsageProjectSelectProps {
  /** Selected project id ("" when none). */
  value: string;
  /** Display label of the selected project, used until a search result names it. */
  label: string;
  onChange: (id: string, label: string) => void;
}

const toOption = (p: ProjectItem): Option => ({ id: p.id, key: p.key, name: p.name, label: `${p.key} – ${p.name}` });

export function UsageProjectSelect({ value, label, onChange }: UsageProjectSelectProps): JSX.Element {
  const { data, loading, error, postApiData } = usePostApi<ProjectsResponse>();
  const [open, setOpen] = useState(false);
  const [input, setInput] = useState("");
  const [items, setItems] = useState<ProjectItem[]>([]);
  const [total, setTotal] = useState(0);
  // The query the loaded list belongs to; paging is only allowed within it.
  const [itemsQuery, setItemsQuery] = useState("");
  // One character is too broad to be a useful search; the list stays on the first page.
  const query = useDebouncedValue(input.trim().length >= 2 ? input.trim() : "", 300);

  useEffect(() => {
    if (!open) return;
    void postApiData(
      { filters: query ? { searchQuery: query } : {}, pagination: { offset: 0, limit: PAGE_SIZE } },
      URL,
    );
  }, [open, query, postApiData]);

  // Fold each response into the list as it arrives (adjusting state while rendering,
  // keyed on the response object, rather than in an effect).
  const [seen, setSeen] = useState<ProjectsResponse | undefined>();
  if (data && data !== seen) {
    setSeen(data);
    setTotal(data.totalRecords);
    if (data.offset === 0) {
      setItemsQuery(query);
      setItems(data.projects);
    } else if (data.offset === items.length && itemsQuery === query) {
      setItems([...items, ...data.projects]);
    }
  }

  const selected = useMemo<Option | null>(() => {
    if (!value) return null;
    // Depends on value/label only, so the reference stays stable while pages load.
    return { id: value, label: label || value };
  }, [value, label]);

  const options = useMemo<Option[]>(() => {
    const list = items.map(toOption);
    // The current selection stays in the list so the field never loses its label.
    return selected && !list.some((o) => o.id === selected.id) ? [selected, ...list] : list;
  }, [items, selected]);

  const onScroll = (event: UIEvent<HTMLElement>): void => {
    const el = event.currentTarget;
    if (!loading && itemsQuery === query && items.length < total && el.scrollHeight - el.scrollTop - el.clientHeight < 80) {
      void postApiData(
        { filters: query ? { searchQuery: query } : {}, pagination: { offset: items.length, limit: PAGE_SIZE } },
        URL,
      );
    }
  };

  return (
    <Autocomplete<Option>
      size="small"
      sx={{ width: 380 }}
      options={options}
      value={selected}
      open={open}
      onOpen={() => setOpen(true)}
      onClose={() => {
        // Closing discards half-typed text, so the next open starts from the first page.
        setOpen(false);
        setInput("");
      }}
      loading={loading && items.length === 0}
      // The backend already filtered by the typed text.
      filterOptions={(opts) => opts}
      getOptionLabel={(o) => o.label}
      isOptionEqualToValue={(o, v) => o.id === v.id}
      slotProps={{ listbox: { onScroll, sx: { maxHeight: 360 } } }}
      onChange={(_e, next) => {
        setInput("");
        onChange(next?.id ?? "", next?.label ?? "");
      }}
      onInputChange={(_e, text, reason) => {
        if (reason === "input") setInput(text);
        else if (reason === "clear") setInput("");
      }}
      noOptionsText={error ? "Couldn't load projects. Try again." : loading ? "Loading projects…" : "No projects with usage found"}
      renderOption={(props, o) => {
        const { key, ...rest } = props as typeof props & { key: string };
        return (
          <li key={key} {...rest}>
            {o.key ? (
              <Box>
                <Typography fontSize={13} fontWeight={600}>
                  {o.key}
                </Typography>
                <Typography fontSize={12} color="text.secondary">
                  {o.name}
                </Typography>
              </Box>
            ) : (
              <Typography fontSize={13}>{o.label}</Typography>
            )}
          </li>
        );
      }}
      renderInput={(params) => <TextField {...params} placeholder="Search projects with usage…" />}
    />
  );
}

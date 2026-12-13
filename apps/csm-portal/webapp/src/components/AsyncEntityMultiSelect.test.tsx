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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import AsyncEntityMultiSelect from "@components/AsyncEntityMultiSelect";

interface Item {
  id: string;
  name: string;
}

// Nothing searched yet: a value is labelled only from `knownLabels`.
const useSearch = () => ({ data: [] as Item[], isFetching: false, isError: false });

function picker(knownLabels?: Record<string, string>) {
  return (
    <AsyncEntityMultiSelect<Item>
      id="test-multi"
      label="Assignment group"
      values={["group-1"]}
      onChange={() => {}}
      useSearch={useSearch}
      getId={(i) => i.id}
      getLabel={(i) => i.name}
      knownLabels={knownLabels}
      compactSelectedValues
    />
  );
}

describe("AsyncEntityMultiSelect — known labels", () => {
  it("labels a value from knownLabels given at mount", () => {
    render(picker({ "group-1": "Choreo SRE Team" }));
    expect(screen.getByText("Choreo SRE Team")).toBeInTheDocument();
  });

  // A caller may still be loading the labels (e.g. looking up the groups a
  // restored filter selected) when the picker mounts.
  it("labels a value from knownLabels that arrive after mount, instead of showing its id", () => {
    const { rerender } = render(picker(undefined));
    expect(screen.getByText("group-1")).toBeInTheDocument();

    rerender(picker({ "group-1": "Choreo SRE Team" }));

    expect(screen.getByText("Choreo SRE Team")).toBeInTheDocument();
    expect(screen.queryByText("group-1")).not.toBeInTheDocument();
  });

  // Regression: picking another value while a restored one's name was still
  // loading cached the restored one's raw id as its label, which then
  // outranked the name once it arrived.
  it("still takes a restored value's name that arrives after another value was picked", () => {
    const useSearchCab = () => ({
      data: [{ id: "group-2", name: "CAB Approval" }],
      isFetching: false,
      isError: false,
    });
    const onChange = vi.fn();
    const withValues = (values: string[], knownLabels?: Record<string, string>) => (
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Assignment group"
        values={values}
        onChange={onChange}
        useSearch={useSearchCab}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
        knownLabels={knownLabels}
        compactSelectedValues
      />
    );
    const { rerender } = render(withValues(["group-1"]));

    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Assignment group" }));
    fireEvent.click(screen.getByRole("option", { name: "CAB Approval" }));
    expect(onChange).toHaveBeenCalledWith(["group-1", "group-2"]);

    rerender(withValues(["group-1", "group-2"], { "group-1": "Choreo SRE Team" }));

    expect(screen.getByText("Choreo SRE Team, CAB Approval")).toBeInTheDocument();
  });
});

describe("AsyncEntityMultiSelect — typing", () => {
  // Regression: every new search result (and every render, with inline
  // getId/getLabel) rebuilt the selected-values array, and Autocomplete
  // clears what is typed whenever its value changes identity — so the text
  // vanished as soon as the results arrived.
  it("keeps what is typed when the search results change", () => {
    let results: Item[] = [];
    const useSearchLive = () => ({ data: results, isFetching: false, isError: false });
    const ui = () => (
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Groups"
        values={[]}
        onChange={() => {}}
        useSearch={useSearchLive}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
      />
    );
    const { rerender } = render(ui());
    const input = screen.getByRole("combobox", { name: "Groups" });

    act(() => input.focus());
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: "apim" } });
    expect(input).toHaveValue("apim");

    results = [{ id: "g1", name: "APIM1" }];
    rerender(ui());

    expect(screen.getByRole("option", { name: "APIM1" })).toBeInTheDocument();
    expect(input).toHaveValue("apim");
  });

  // Regression: a selected value's label changing (a restored group's name
  // arriving) is a new `value` too, which Autocomplete answered by clearing
  // the textbox while the search still ran for what had been typed.
  it("keeps what is typed when a selected value's name resolves", () => {
    const ui = (knownLabels?: Record<string, string>) => (
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Groups"
        values={["group-1"]}
        onChange={() => {}}
        useSearch={useSearch}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
        knownLabels={knownLabels}
        compactSelectedValues
      />
    );
    const { rerender } = render(ui());
    const input = screen.getByRole("combobox", { name: "Groups" });

    act(() => input.focus());
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: "apim" } });

    rerender(ui({ "group-1": "Choreo SRE Team" }));

    expect(screen.getByRole("option", { name: "Choreo SRE Team" })).toBeInTheDocument();
    expect(input).toHaveValue("apim");
  });

  it("still clears what is typed once an option is picked", () => {
    const useSearchCab = () => ({
      data: [{ id: "group-2", name: "CAB Approval" }],
      isFetching: false,
      isError: false,
    });
    const onChange = vi.fn();
    render(
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Groups"
        values={[]}
        onChange={onChange}
        useSearch={useSearchCab}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
      />,
    );
    const input = screen.getByRole("combobox", { name: "Groups" });

    act(() => input.focus());
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: "cab" } });
    fireEvent.click(screen.getByRole("option", { name: "CAB Approval" }));

    expect(onChange).toHaveBeenCalledWith(["group-2"]);
    expect(input).toHaveValue("");
  });
});

describe("AsyncEntityMultiSelect — removing a chip", () => {
  // Regression: removing a chip reaches the picker only as a selection change
  // and a "reset", and "reset" is ignored to keep typed text, so the text
  // stayed after the chip was removed.
  it("clears what is typed when a chip is removed", () => {
    const onChange = vi.fn();
    const { container } = render(
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Watch list"
        values={["group-1"]}
        onChange={onChange}
        useSearch={useSearch}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
        knownLabels={{ "group-1": "Choreo SRE Team" }}
      />,
    );
    const input = screen.getByRole("combobox", { name: "Watch list" });

    act(() => input.focus());
    fireEvent.change(input, { target: { value: "cab" } });
    expect(input).toHaveValue("cab");

    const deleteIcon = container.querySelector(".MuiChip-deleteIcon");
    expect(deleteIcon).not.toBeNull();
    fireEvent.click(deleteIcon as Element);

    expect(onChange).toHaveBeenCalledWith([]);
    expect(input).toHaveValue("");
  });
});

describe("AsyncEntityMultiSelect — label precedence", () => {
  // Regression: the name cached at mount (or when a value was picked) beat a
  // newer name from the caller's lookup, so a renamed group kept its old name.
  it("shows the caller's current knownLabels name over the one cached earlier", () => {
    const { rerender } = render(picker({ "group-1": "Platform Ops" }));
    expect(screen.getByText("Platform Ops")).toBeInTheDocument();

    rerender(picker({ "group-1": "Platform Support" }));

    expect(screen.getByText("Platform Support")).toBeInTheDocument();
    expect(screen.queryByText("Platform Ops")).not.toBeInTheDocument();
  });
});

describe("AsyncEntityMultiSelect — paged search", () => {
  const items: Item[] = [
    { id: "a", name: "Alpha" },
    { id: "b", name: "Beta" },
  ];

  function pagedPicker(paging: { hasNextPage: boolean; isFetchingNextPage?: boolean }, fetchNextPage = vi.fn()) {
    const useSearchPaged = () => ({
      data: items,
      isFetching: false,
      isError: false,
      isFetchingNextPage: false,
      ...paging,
      fetchNextPage,
    });
    render(
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Service"
        values={[]}
        onChange={() => {}}
        useSearch={useSearchPaged}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
      />,
    );
    const input = screen.getByRole("combobox");
    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    return screen.getByRole("listbox");
  }

  // jsdom has no layout, so the listbox's scroll geometry is set by hand.
  function scrollTo(listbox: HTMLElement, scrollTop: number) {
    Object.defineProperty(listbox, "scrollHeight", { configurable: true, value: 1000 });
    Object.defineProperty(listbox, "clientHeight", { configurable: true, value: 280 });
    listbox.scrollTop = scrollTop;
    fireEvent.scroll(listbox);
  }

  it("loads the next page when the list is scrolled to its last option", () => {
    const fetchNextPage = vi.fn();
    const listbox = pagedPicker({ hasNextPage: true }, fetchNextPage);

    scrollTo(listbox, 0);
    expect(fetchNextPage).not.toHaveBeenCalled();

    scrollTo(listbox, 720);
    expect(fetchNextPage).toHaveBeenCalledTimes(1);
  });

  it("does not load another page when there is none, or one is already on its way", () => {
    const fetchNextPage = vi.fn();
    scrollTo(pagedPicker({ hasNextPage: false }, fetchNextPage), 720);
    expect(fetchNextPage).not.toHaveBeenCalled();
  });

  it("does not ask again while the next page is still loading", () => {
    const fetchNextPage = vi.fn();
    scrollTo(pagedPicker({ hasNextPage: true, isFetchingNextPage: true }, fetchNextPage), 720);
    expect(fetchNextPage).not.toHaveBeenCalled();
  });
});

// Autocomplete scrolls its list back to the top when the number of options
// changes and nothing is highlighted, which is how a list scrolled by its
// scrollbar looks. Each appended page would otherwise send the user back to the
// first option.
describe("AsyncEntityMultiSelect — scroll position across pages", () => {
  const first: Item[] = Array.from({ length: 20 }, (_, i) => ({ id: `s${i}`, name: `Service ${i}` }));
  const more: Item[] = [...first, ...Array.from({ length: 20 }, (_, i) => ({ id: `s${20 + i}`, name: `Service ${20 + i}` }))];

  const make = (rows: Item[]) => {
    const useSearchRows = () => ({
      data: rows,
      isFetching: false,
      isError: false,
      hasNextPage: true,
      isFetchingNextPage: false,
      fetchNextPage: vi.fn(),
    });
    return (
      <AsyncEntityMultiSelect<Item>
        id="test-multi"
        label="Service"
        values={[]}
        onChange={() => {}}
        useSearch={useSearchRows}
        getId={(i) => i.id}
        getLabel={(i) => i.name}
      />
    );
  };

  function scrollTo(listbox: HTMLElement, scrollTop: number) {
    Object.defineProperty(listbox, "scrollHeight", { configurable: true, value: 1000 });
    Object.defineProperty(listbox, "clientHeight", { configurable: true, value: 280 });
    listbox.scrollTop = scrollTop;
    fireEvent.scroll(listbox);
  }

  it("keeps the list where it was when the next page is appended", () => {
    const { rerender } = render(make(first));
    const input = screen.getByRole("combobox");
    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    const listbox = screen.getByRole("listbox");

    scrollTo(listbox, 720);
    rerender(make(more));

    expect(screen.getAllByRole("option")).toHaveLength(40);
    expect(listbox.scrollTop).toBe(720);
  });

  it("goes back to the top when the search term changes, as a new list should", () => {
    const { rerender } = render(make(first));
    const input = screen.getByRole("combobox");
    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    const listbox = screen.getByRole("listbox");

    scrollTo(listbox, 720);
    vi.useFakeTimers();
    try {
      fireEvent.change(input, { target: { value: "choreo" } });
      // The picker searches 300ms after the last keystroke.
      act(() => {
        vi.advanceTimersByTime(300);
      });
      rerender(make(more.slice(0, 5)));
    } finally {
      vi.useRealTimers();
    }

    expect(listbox.scrollTop).toBe(0);
  });
});

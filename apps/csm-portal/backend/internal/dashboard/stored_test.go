// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
)

type fakeStore struct {
	records []entity.SystemDashboard
	err     error
	calls   int
	// block, when set, is what a call waits on before answering.
	block func(ctx context.Context, call int) error
}

func (f *fakeStore) ListSystemDashboards(ctx context.Context) ([]entity.SystemDashboard, error) {
	f.calls++
	if f.block != nil {
		if err := f.block(ctx, f.calls); err != nil {
			return nil, err
		}
	}
	return f.records, f.err
}

func storedRecord(key, definition string) entity.SystemDashboard {
	return entity.SystemDashboard{Key: key, IsSystem: true, Definition: definition}
}

func storedNamed(id, name string) entity.SystemDashboard {
	return storedRecord(id, fmt.Sprintf(`{"id":%q,"displayName":%q,"widgets":[]}`, id, name))
}

func TestRegistryList_OrdersByDisplayNameThenID(t *testing.T) {
	r := NewSystemRegistry(&fakeStore{records: []entity.SystemDashboard{
		storedNamed("c", "beta"), storedNamed("b", "Alpha"), storedNamed("a", "Alpha"),
	}}, nil, nil)
	got, err := r.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var ids string
	for _, d := range got {
		ids += d.ID
	}
	if ids != "abc" {
		t.Errorf("order = %q, want abc", ids)
	}
}

func TestRegistryList_FailedReadIsAnErrorAndIsNotCached(t *testing.T) {
	store := &fakeStore{err: errors.New("down")}
	r := NewSystemRegistry(store, nil, nil)
	if got, err := r.List(context.Background()); err == nil {
		t.Fatalf("List = %v, want an error", got)
	}
	store.err, store.records = nil, []entity.SystemDashboard{storedNamed("a", "A")}
	if got, err := r.List(context.Background()); err != nil || len(got) != 1 {
		t.Fatalf("after recovery List = %v, %v", got, err)
	}
}

func TestRegistryList_CachesBriefly(t *testing.T) {
	store := &fakeStore{records: []entity.SystemDashboard{storedNamed("a", "A")}}
	r := NewSystemRegistry(store, nil, nil)
	for range 3 {
		if _, err := r.List(context.Background()); err != nil {
			t.Fatalf("List: %v", err)
		}
	}
	if store.calls != 1 {
		t.Fatalf("store read %d times, want 1", store.calls)
	}
	r.fetchedAt = time.Now().Add(-listCacheTTL)
	if _, err := r.List(context.Background()); err != nil || store.calls != 2 {
		t.Fatalf("after expiry: calls = %d, err = %v; want 2", store.calls, err)
	}
}

// A read that never returns must not hold up the other requests.
func TestRegistryList_ASlowReadDoesNotStallOthers(t *testing.T) {
	entered := make(chan struct{})
	store := &fakeStore{records: []entity.SystemDashboard{storedNamed("a", "A")}}
	store.block = func(ctx context.Context, call int) error {
		if call == 1 {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	r := NewSystemRegistry(store, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := r.List(ctx)
		first <- err
	}()
	<-entered

	if got, err := r.List(context.Background()); err != nil || len(got) != 1 {
		t.Fatalf("second request = %v, %v", got, err)
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request err = %v", err)
	}
	if got, err := r.List(context.Background()); err != nil || len(got) != 1 {
		t.Fatalf("after the cancelled read = %v, %v", got, err)
	}
}

func TestRegistryList_LeavesOutRowsThatCannotBeServed(t *testing.T) {
	r := NewSystemRegistry(&fakeStore{records: []entity.SystemDashboard{
		storedNamed("good", "Good"),
		storedRecord("not-json", `{`),
		storedRecord("wrong-widget-key", `{"id":"w","displayName":"W","widgets":[{"widgetId":"x","displayName":"X","resourceType":"case","shape":"count","gridWidth":3}]}`),
		storedRecord("unexpanded-section", `{"id":"s","displayName":"S","includeSections":[{"section":"my-work"}],"widgets":[]}`),
		storedRecord("unexpanded-preset", `{"id":"p","displayName":"P","widgets":[{"id":"x","displayName":"X","resourceType":"case","shape":"count","gridWidth":3,"query":{"filters":[{"preset":"open"}]}}]}`),
		storedRecord("same-id", `{"id":"good","displayName":"Again","widgets":[]}`),
	}}, nil, nil)
	got, err := r.List(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "good" {
		t.Fatalf("List = %+v, %v; want only the good row", got, err)
	}
}

func TestRegistryList_EveryRowUnservableIsAnError(t *testing.T) {
	r := NewSystemRegistry(&fakeStore{records: []entity.SystemDashboard{storedRecord("bad", `{`)}}, nil, nil)
	if got, err := r.List(context.Background()); err == nil {
		t.Fatalf("List = %+v, want an error", got)
	}
}

func TestRegistryList_NoRowsIsEmpty(t *testing.T) {
	got, err := NewSystemRegistry(&fakeStore{}, nil, nil).List(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("List = %#v, %v; want empty", got, err)
	}
}

func TestDecodeStored_KeepsMetadataAndAddsTheTypeFilterOnce(t *testing.T) {
	const def = `{"displayName":"D","restricted":true,"defaultForTeamKeys":["team-a"],"widgets":[` +
		`{"id":"bare","displayName":"B","resourceType":"case","shape":"count","gridWidth":3},` +
		`{"id":"typed","displayName":"T","resourceType":"case","shape":"count","gridWidth":3,` +
		`"query":{"filters":[{"field":"type","op":"in","values":["case"]}]}}]}`
	d, err := DecodeStored("the-key", def, nil, nil)
	if err != nil {
		t.Fatalf("DecodeStored: %v", err)
	}
	if d.ID != "the-key" || !d.Restricted || len(d.DefaultForTeamKeys) != 1 {
		t.Errorf("dashboard = %+v", d)
	}
	for _, w := range d.Widgets {
		filters, _ := w.Query["filters"].([]any)
		if len(filters) != 1 || !isImpliedTypeFilter(filters[0], ResourceCase) {
			t.Errorf("widget %q filters = %#v, want exactly the type filter", w.ID, filters)
		}
	}
}

func TestNilRegistry_ServesNothing(t *testing.T) {
	var r *Registry
	got, ok, err := r.Get(context.Background(), "anything")
	if err != nil || ok {
		t.Fatalf("(*Registry)(nil).Get = %+v, %v, %v", got, ok, err)
	}
}

func TestDecodeStored_ExpandsSharedPresetsAndSections(t *testing.T) {
	presets := map[string]map[string]any{"openOnly": {"field": "state", "op": "in", "values": []any{"open"}}}
	sections := map[string]SharedSection{"mine": {DisplayName: "My Work", Widgets: []WidgetTemplate{{
		ID: "queue", DisplayName: "Queue", ResourceType: "case", Shape: "count", GridWidth: 4,
		Query: map[string]any{"filters": []any{map[string]any{"preset": "openOnly"}}},
	}}}}
	def := `{"displayName":"D","type":"cs","includeSections":[{"section":"mine"}],"widgets":[]}`

	d, err := DecodeStored("the-key", def, presets, sections)
	if err != nil {
		t.Fatalf("DecodeStored: %v", err)
	}
	if len(d.Widgets) != 1 || d.Widgets[0].Section != "My Work" {
		t.Fatalf("section not expanded: %+v", d.Widgets)
	}
	filters, _ := d.Widgets[0].Query["filters"].([]any)
	if len(filters) == 0 || filters[0].(map[string]any)["field"] != "state" {
		t.Fatalf("preset not expanded: %v", filters)
	}
	if _, ok := sections["mine"].Widgets[0].Query["filters"].([]any)[0].(map[string]any)["preset"]; !ok {
		t.Fatal("the catalogue was edited in place")
	}
	if _, err := DecodeStored("the-key", def, presets, nil); err == nil {
		t.Fatal("expected an unknown section to be rejected")
	}
}

// Run with -race: the catalogue is shared by concurrent reads, so expanding it
// must not write to it.
func TestDecodeStored_ConcurrentExpansionLeavesTheCatalogueAlone(t *testing.T) {
	var sections map[string]SharedSection
	raw := `{"mine":{"displayName":"Mine","widgets":[
		{"id":"a","displayName":"A","resourceType":"case","shape":"count","gridWidth":4,
		 "filters":{"filters":[{"field":"state","op":"in","values":["open"]}]}},
		{"id":"b","displayName":"B","resourceType":"case","shape":"count","gridWidth":4,
		 "query":{},"distinctBy":{"field":"account"}}]}}`
	if err := json.Unmarshal([]byte(raw), &sections); err != nil {
		t.Fatal(err)
	}
	def := `{"displayName":"D","type":"cs","includeSections":[{"section":"mine",
		"extraFilters":[{"field":"severity","op":"in","values":["s1"]}]}],"widgets":[]}`

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := DecodeStored("k", def, nil, sections)
			if err != nil {
				t.Error(err)
				return
			}
			filters, _ := d.Widgets[0].Query["filters"].([]any)
			if len(filters) != 3 {
				t.Errorf("want the widget's own, the extra and the type filter, got %v", filters)
			}
		}()
	}
	wg.Wait()
}

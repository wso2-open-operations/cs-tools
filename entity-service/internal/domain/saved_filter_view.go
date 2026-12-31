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

package domain

// SavedFilterListKey identifies which CSM list a filter belongs to.
// The frontend owns the query-string codec per list; this service only
// isolates stores so filters never leak across lists.
type SavedFilterListKey string

const (
	SavedFilterListKeyCases          SavedFilterListKey = "cases"
	SavedFilterListKeyIncidents      SavedFilterListKey = "incidents"
	SavedFilterListKeyChangeRequests SavedFilterListKey = "change_requests"
	SavedFilterListKeyProblems       SavedFilterListKey = "problems"
)

// MaxSavedFilterViews is the cap per (user, list_key), matching the
// previous localStorage client.
const MaxSavedFilterViews = 50

// SavedFilterMoveDirection is up/down in display order (filter_position 0 is first).
type SavedFilterMoveDirection string

const (
	SavedFilterMoveUp   SavedFilterMoveDirection = "up"
	SavedFilterMoveDown SavedFilterMoveDirection = "down"
)

// SavedFilterView is a named bookmark of a list URL query string. qs is
// opaque — the frontend already serializes/parses it; this service must not
// interpret filter fields.
type SavedFilterView struct {
	Name string `json:"name"`
	Qs   string `json:"qs"`
}

// SavedFilterViewList is the ordered list of filters for one list_key
// (array order is display order; filter_position 0 is first).
type SavedFilterViewList struct {
	Views []SavedFilterView `json:"views"`
}

// SaveSavedFilterViewRequest is PATCH /users/me/saved-filter-views. Same-name
// overwrite is case-insensitive; a new name is inserted at the front.
type SaveSavedFilterViewRequest struct {
	ListKey SavedFilterListKey `json:"listKey"`
	Name    string             `json:"name"`
	Qs      string             `json:"qs"`
}

// ReorderSavedFilterViewRequest is POST /users/me/saved-filter-views/reorder.
// Direction moves one slot. Position, when set, is the 0-based target index
// and takes precedence so a drag can jump several slots in one request.
type ReorderSavedFilterViewRequest struct {
	ListKey   SavedFilterListKey       `json:"listKey"`
	Name      string                   `json:"name"`
	Direction SavedFilterMoveDirection `json:"direction,omitempty"`
	Position  *int                     `json:"position,omitempty"`
}

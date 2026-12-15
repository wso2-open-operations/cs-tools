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

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
)

// maxPublicMessageFetches caps how many external-communication lookups run at once
// while one search page is being assembled.
const maxPublicMessageFetches = 5

// entityOutageClient abstracts the entity service outage operations used by
// OutageHandler. Read-only and M2M-safe: entity-service serves outages from
// Postgres and needs no forwarded end-user identity for them.
type entityOutageClient interface {
	SearchOutages(ctx context.Context, body []byte) ([]byte, error)
	GetOutage(ctx context.Context, id string) ([]byte, error)
	SearchOutageCommunications(ctx context.Context, id string, body []byte) ([]byte, error)
}

// OutageHandler serves outage reads for consumers that show them to tenants (a
// status dashboard). Unlike the other handlers here it does not pass
// entity-service's body through: it returns an allow-listed view, so that
// internal fields (who created or changed an outage, the linked incident's
// subject, notification flags, internal communications) never leave this
// service. Everything in the view comes from fields entity-service already
// returns. See AccountHandler's doc comment: there is no end-user identity
// checked here — Choreo's API Manager gateway is the trust boundary.
type OutageHandler struct {
	entity entityOutageClient
}

// NewOutageHandler creates an OutageHandler backed by the given entity client.
func NewOutageHandler(entity entityOutageClient) *OutageHandler {
	return &OutageHandler{entity: entity}
}

// outageRef is a service offering as the dashboard needs it.
type outageRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// outageWorkItem is the linked incident, by number only. Its subject is often an
// alert name and is not for tenants.
type outageWorkItem struct {
	ID     string `json:"id"`
	Number string `json:"number"`
}

// outagePublicMessage is the newest customer-facing (external) communication.
type outagePublicMessage struct {
	Body      string `json:"body"`
	CreatedOn string `json:"createdOn"`
}

// outageView is the allow-listed outage returned to callers.
type outageView struct {
	ID                       string               `json:"id"`
	Number                   string               `json:"number"`
	Type                     *string              `json:"type"`
	Impact                   *string              `json:"impact"`
	Status                   *string              `json:"status"`
	Begin                    string               `json:"begin"`
	End                      *string              `json:"end"`
	UpdatedOn                string               `json:"updatedOn"`
	Name                     string               `json:"name"`
	Public                   bool                 `json:"public"`
	PublicMessage            *outagePublicMessage `json:"publicMessage"`
	ServiceOffering          *outageRef           `json:"serviceOffering"`
	AffectedServiceOfferings []outageRef          `json:"affectedServiceOfferings"`
	WorkItem                 *outageWorkItem      `json:"workItem"`
}

// upstreamOutage is the part of entity-service's outage that this service reads.
// Decoding into it drops every other field.
type upstreamOutage struct {
	ID                         string          `json:"id"`
	Number                     string          `json:"number"`
	Type                       *string         `json:"type"`
	Status                     *string         `json:"status"`
	Begin                      string          `json:"begin"`
	End                        *string         `json:"end"`
	ShortDescription           string          `json:"shortDescription"`
	ConfigurationItem          *outageRef      `json:"configurationItem"`
	Incident                   *outageWorkItem `json:"incident"`
	AffectedConfigurationItems []outageRef     `json:"affectedConfigurationItems"`
	PublishesToStatusPage      bool            `json:"publishesToStatusPage"`
	Impact                     *string         `json:"impact"`
	UpdatedOn                  string          `json:"updatedOn"`
}

func (u upstreamOutage) view() outageView {
	affected := make([]outageRef, 0, len(u.AffectedConfigurationItems))
	for _, a := range u.AffectedConfigurationItems {
		affected = append(affected, outageRef{ID: a.ID, Name: a.Name})
	}
	v := outageView{
		ID: u.ID, Number: u.Number, Type: u.Type, Impact: u.Impact, Status: u.Status,
		Begin: u.Begin, End: u.End, UpdatedOn: u.UpdatedOn, Name: u.ShortDescription,
		Public: u.PublishesToStatusPage, AffectedServiceOfferings: affected,
	}
	if u.ConfigurationItem != nil {
		v.ServiceOffering = &outageRef{ID: u.ConfigurationItem.ID, Name: u.ConfigurationItem.Name}
	}
	if u.Incident != nil {
		v.WorkItem = &outageWorkItem{ID: u.Incident.ID, Number: u.Incident.Number}
	}
	return v
}

// SearchOutages handles POST /outages/search. The request body is forwarded
// as-is (`{}` when empty), so filters, sorting and paging are entity-service's;
// entity-service applies a six-month begin lookback when no beginFrom is given
// and reports it. Only the response is reshaped, to outageView.
func (h *OutageHandler) SearchOutages(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	// Entity-service's outage search decodes its body strictly, so an empty one
	// is a 400 there even though its spec calls the body optional. Send `{}`.
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	} else if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	raw, err := h.entity.SearchOutages(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchOutages failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search outages.")
		return
	}

	var up struct {
		Outages            []upstreamOutage `json:"outages"`
		Total              int              `json:"total"`
		Limit              int              `json:"limit"`
		Offset             int              `json:"offset"`
		AppliedBeginFrom   string           `json:"appliedBeginFrom"`
		BeginFromDefaulted bool             `json:"beginFromDefaulted"`
	}
	if err := json.Unmarshal(raw, &up); err != nil {
		slog.ErrorContext(r.Context(), "entity SearchOutages returned an unreadable body")
		writeError(w, http.StatusInternalServerError, "Failed to search outages.")
		return
	}

	views := make([]outageView, len(up.Outages))
	for i, o := range up.Outages {
		views[i] = o.view()
	}
	if err := h.attachPublicMessages(r.Context(), views); err != nil {
		slog.ErrorContext(r.Context(), "entity SearchOutageCommunications failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search outages.")
		return
	}

	writeView(w, map[string]any{
		"outages":            views,
		"total":              up.Total,
		"limit":              up.Limit,
		"offset":             up.Offset,
		"appliedBeginFrom":   up.AppliedBeginFrom,
		"beginFromDefaulted": up.BeginFromDefaulted,
	})
}

// GetOutage handles GET /outages/{id}.
func (h *OutageHandler) GetOutage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	raw, err := h.entity.GetOutage(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetOutage failed", "outageID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve outage.")
		return
	}

	var up upstreamOutage
	if err := json.Unmarshal(raw, &up); err != nil {
		slog.ErrorContext(r.Context(), "entity GetOutage returned an unreadable body", "outageID", id)
		writeError(w, http.StatusInternalServerError, "Failed to retrieve outage.")
		return
	}

	views := []outageView{up.view()}
	if err := h.attachPublicMessages(r.Context(), views); err != nil {
		slog.ErrorContext(r.Context(), "entity SearchOutageCommunications failed", "outageID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve outage.")
		return
	}
	writeView(w, views[0])
}

// attachPublicMessages sets PublicMessage on each public outage to its newest
// external communication. A non-public outage is skipped on purpose: its
// communications are not customer-facing, and it saves a call. Any failure fails
// the whole read, since a missing message would show tenants an empty update.
func (h *OutageHandler) attachPublicMessages(ctx context.Context, views []outageView) error {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		slots    = make(chan struct{}, maxPublicMessageFetches)
	)
	for i := range views {
		if !views[i].Public {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func(v *outageView) {
			defer wg.Done()
			defer func() { <-slots }()
			msg, err := h.latestExternalMessage(ctx, v.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			v.PublicMessage = msg
		}(&views[i])
	}
	wg.Wait()
	return firstErr
}

// latestExternalMessage returns the newest external communication of an outage,
// or nil when it has none. Entity-service lists them newest first.
func (h *OutageHandler) latestExternalMessage(ctx context.Context, outageID string) (*outagePublicMessage, error) {
	raw, err := h.entity.SearchOutageCommunications(ctx, outageID,
		[]byte(`{"channels":["external"],"pagination":{"limit":1}}`))
	if err != nil {
		return nil, err
	}
	var up struct {
		Communications []struct {
			Body      string `json:"body"`
			CreatedOn string `json:"createdOn"`
		} `json:"communications"`
	}
	if err := json.Unmarshal(raw, &up); err != nil {
		return nil, err
	}
	if len(up.Communications) == 0 {
		return nil, nil
	}
	c := up.Communications[0]
	return &outagePublicMessage{Body: c.Body, CreatedOn: c.CreatedOn}, nil
}

func writeView(w http.ResponseWriter, v any) {
	out, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to encode outage.")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

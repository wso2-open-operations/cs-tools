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
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// entityApprovalClient is the entity-service calls the approvals screens need.
type entityApprovalClient interface {
	CreateApprovalRequest(ctx context.Context, body []byte) ([]byte, error)
	GetApprovalRequest(ctx context.Context, id string) ([]byte, error)
	SearchApprovalRequests(ctx context.Context, body []byte) ([]byte, error)
	ApproveApprovalRequest(ctx context.Context, id string, body []byte) ([]byte, error)
	RejectApprovalRequest(ctx context.Context, id string, body []byte) ([]byte, error)
	CancelApprovalRequest(ctx context.Context, id string) ([]byte, error)
}

// Approval request vocabulary this backend validates before forwarding.
const (
	approvalTypeBanner       = "banner"
	approvalTypeAnnouncement = "announcement"
	// approvalTypeAnnouncementUpdate is a follow-up on a published announcement.
	approvalTypeAnnouncementUpdate = "announcement_update"

	maxApprovalTitleRunes   = 200
	maxApprovalSummaryRunes = 2000
	maxApprovalNoteRunes    = 2000
	maxApprovalPageLimit    = 50
)

var approvalStatuses = map[string]struct{}{
	"pending": {}, "approved": {}, "rejected": {}, "cancelled": {},
}

// ApprovalRequestHandler proxies approval requests (portal banners and customer
// announcements waiting for sign-off). Who may decide is the route's
// PermApproveRequest; that the requester cannot decide their own request is
// entity-service's rule.
type ApprovalRequestHandler struct {
	entity    entityApprovalClient
	approvers *ApproverEmailResolver
}

// NewApprovalRequestHandler creates an ApprovalRequestHandler. approvers may be
// nil: a request is then created with no notification recipients.
func NewApprovalRequestHandler(entity entityApprovalClient, approvers *ApproverEmailResolver) *ApprovalRequestHandler {
	return &ApprovalRequestHandler{entity: entity, approvers: approvers}
}

// ListApprovalRequests handles GET /approval-requests. Query: status (one or
// more, comma separated or repeated), entityType, entityId, limit, offset.
func (h *ApprovalRequestHandler) ListApprovalRequests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	q := r.URL.Query()
	req := map[string]any{}

	var statuses []string
	for _, raw := range q["status"] {
		for _, s := range strings.Split(raw, ",") {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if _, ok := approvalStatuses[s]; !ok {
				writeError(w, http.StatusBadRequest, "status must be pending, approved, rejected or cancelled.")
				return
			}
			statuses = append(statuses, s)
		}
	}
	if len(statuses) > 0 {
		req["statuses"] = statuses
	}
	if t := strings.TrimSpace(q.Get("entityType")); t != "" {
		if t != approvalTypeBanner && t != approvalTypeAnnouncement && t != approvalTypeAnnouncementUpdate {
			writeError(w, http.StatusBadRequest, "entityType must be banner, announcement or announcement_update.")
			return
		}
		req["entityType"] = t
	}
	if id := strings.TrimSpace(q.Get("entityId")); id != "" {
		if !uuidRe.MatchString(id) {
			writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
			return
		}
		req["entityId"] = id
	}
	for _, name := range []string{"limit", "offset"} {
		raw := strings.TrimSpace(q.Get(name))
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || (name == "limit" && (n < 1 || n > maxApprovalPageLimit)) {
			writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
			return
		}
		req[name] = n
	}

	result, err := h.entity.SearchApprovalRequests(r.Context(), mustJSON(req))
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchApprovalRequests failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to load approval requests.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// GetApprovalRequest handles GET /approval-requests/{id}.
func (h *ApprovalRequestHandler) GetApprovalRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, id, ok := h.callerAndID(w, r)
	if !ok {
		return
	}
	result, err := h.entity.GetApprovalRequest(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetApprovalRequest failed", "userID", user.UserID, "id", id, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to load the approval request.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// CreateApprovalRequest handles POST /approval-requests: asking for approval of
// a banner. Announcements open their request when they are submitted, so any
// other entityType is a 400. The approvers to email are resolved here, from the
// identity provider, and sent as notifyEmails; a lookup that fails only means no
// emails.
func (h *ApprovalRequestHandler) CreateApprovalRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	var req struct {
		EntityType string `json:"entityType"`
		EntityID   string `json:"entityId"`
		Title      string `json:"title"`
		Summary    string `json:"summary"`
		// ExtraRecipients are people the requester also wants emailed (Cc), beyond
		// the approvers (To): company addresses only. SendEmail false sends no
		// email; Message is an optional note (HTML) to the approvers.
		ExtraRecipients []string `json:"extraRecipients"`
		SendEmail       *bool    `json:"sendEmail"`
		Message         string   `json:"message"`
	}
	if !readStrictJSON(w, r, &req) {
		return
	}
	extra, extraErr := cleanExtraRecipients(req.ExtraRecipients)
	if extraErr != "" {
		writeError(w, http.StatusBadRequest, extraErr)
		return
	}
	message, msgErr := cleanApprovalMessage(req.Message)
	if msgErr != "" {
		writeError(w, http.StatusBadRequest, msgErr)
		return
	}
	if req.EntityType != approvalTypeBanner {
		writeError(w, http.StatusBadRequest, "Only a banner can be sent for approval here; an announcement is sent for approval when it is submitted.")
		return
	}
	if !uuidRe.MatchString(req.EntityID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Summary = strings.TrimSpace(req.Summary)
	if utf8.RuneCountInString(req.Title) > maxApprovalTitleRunes || utf8.RuneCountInString(req.Summary) > maxApprovalSummaryRunes {
		writeError(w, http.StatusBadRequest, "The title or summary is too long.")
		return
	}

	email := resolveApprovalEmail(r.Context(), h.approvers, user.Email, req.SendEmail, extra, message)
	body := mustJSON(struct {
		EntityType string `json:"entityType"`
		EntityID   string `json:"entityId"`
		Title      string `json:"title,omitempty"`
		Summary    string `json:"summary,omitempty"`
		approvalEmailFields
	}{req.EntityType, req.EntityID, req.Title, req.Summary, email})

	result, err := h.entity.CreateApprovalRequest(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateApprovalRequest failed", "userID", user.UserID, "err", err)
		mapUpstreamError(w, err, "Failed to send the banner for approval.")
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

// ApproveApprovalRequest handles POST /approval-requests/{id}/approve. The body
// may carry a note.
func (h *ApprovalRequestHandler) ApproveApprovalRequest(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, false)
}

// RejectApprovalRequest handles POST /approval-requests/{id}/reject. The body
// must carry a note.
func (h *ApprovalRequestHandler) RejectApprovalRequest(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, true)
}

func (h *ApprovalRequestHandler) decide(w http.ResponseWriter, r *http.Request, reject bool) {
	w.Header().Set("Cache-Control", "no-store")
	user, id, ok := h.callerAndID(w, r)
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	// An approve may be sent with no body at all (ContentLength is -1 for a
	// chunked body, so the body itself is peeked at rather than its length).
	if reject || !bodyIsEmpty(r) {
		if !readStrictJSON(w, r, &req) {
			return
		}
	}
	req.Note = strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(req.Note) > maxApprovalNoteRunes {
		writeError(w, http.StatusBadRequest, "The note is too long.")
		return
	}
	if reject && req.Note == "" {
		writeError(w, http.StatusBadRequest, "A reason is needed to reject a request.")
		return
	}
	body := mustJSON(struct {
		Note string `json:"note,omitempty"`
	}{req.Note})

	op, call, fallback := "ApproveApprovalRequest", h.entity.ApproveApprovalRequest, "Failed to approve the request."
	if reject {
		op, call, fallback = "RejectApprovalRequest", h.entity.RejectApprovalRequest, "Failed to reject the request."
	}
	result, err := call(r.Context(), id, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity "+op+" failed", "userID", user.UserID, "id", id, "err", err)
		mapUpstreamError(w, err, fallback)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// CancelApprovalRequest handles POST /approval-requests/{id}/cancel. Only the
// requester may cancel, which entity-service decides.
func (h *ApprovalRequestHandler) CancelApprovalRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, id, ok := h.callerAndID(w, r)
	if !ok {
		return
	}
	result, err := h.entity.CancelApprovalRequest(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CancelApprovalRequest failed", "userID", user.UserID, "id", id, "err", err)
		mapUpstreamError(w, err, "Failed to cancel the request.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *ApprovalRequestHandler) callerAndID(w http.ResponseWriter, r *http.Request) (*middleware.UserInfo, string, bool) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return nil, "", false
	}
	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return nil, "", false
	}
	return user, id, true
}

// maxExtraRecipients bounds the people a requester can add beyond the approvers.
// A request sent again starts from the list saved on the last one, approvers
// included, so the bound is entity-service's whole-list limit; it cuts the
// merged list there, approvers first.
const maxExtraRecipients = 70

// companyEmailDomains are the only domains an added recipient may have.
var companyEmailDomains = []string{"@wso2.com", "@choreolabs.com"}

// cleanExtraRecipients checks the addresses a requester added: plain addresses
// in a company domain, each once, at most maxExtraRecipients. The second value
// is the message to show when one is refused, empty when all are fine.
func cleanExtraRecipients(in []string) ([]string, string) {
	if len(in) > maxExtraRecipients {
		return nil, "You can add at most " + strconv.Itoa(maxExtraRecipients) + " more people."
	}
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range in {
		a := strings.TrimSpace(raw)
		addr, err := mail.ParseAddress(a)
		if err != nil || addr.Address != a || addr.Name != "" {
			return nil, "\"" + a + "\" is not a valid email address."
		}
		lower := strings.ToLower(a)
		ok := false
		for _, d := range companyEmailDomains {
			if strings.HasSuffix(lower, d) {
				ok = true
			}
		}
		if !ok {
			return nil, "Only @wso2.com and @choreolabs.com addresses can be added."
		}
		if !seen[lower] {
			seen[lower] = true
			out = append(out, a)
		}
	}
	return out, ""
}

// maxApprovalMessageRunes bounds the requester's note to the approvers (HTML,
// so it is generous); entity-service enforces the same limit.
const maxApprovalMessageRunes = 20000

// cleanApprovalMessage trims the requester's note and refuses one that is too
// long. The second value is the message to show, empty when the note is fine.
func cleanApprovalMessage(raw string) (string, string) {
	m := strings.TrimSpace(raw)
	if utf8.RuneCountInString(m) > maxApprovalMessageRunes {
		return "", "The message is too long."
	}
	return m, ""
}

// approvalEmailFields are the request email's fields on the body sent to
// entity-service: whether to send it, the approvers (To), the people the
// requester added (Cc) and the note.
type approvalEmailFields struct {
	SendEmail    bool     `json:"sendEmail"`
	NotifyEmails []string `json:"notifyEmails"`
	CCEmails     []string `json:"ccEmails"`
	Message      string   `json:"message,omitempty"`
}

// resolveApprovalEmail works out who the request email goes to. Sending is the
// default. With it off nobody is looked up or named and no note is kept. With it
// on the approvers are resolved from the identity provider (To) and the people
// the requester added are Cc, each address once and never the requester.
func resolveApprovalEmail(ctx context.Context, approvers *ApproverEmailResolver, requester string, send *bool, extra []string, message string) approvalEmailFields {
	if send != nil && !*send {
		return approvalEmailFields{SendEmail: false, NotifyEmails: []string{}, CCEmails: []string{}}
	}
	to := mergeRecipients(approvers.Resolve(ctx, requester), nil, requester)
	cc := mergeRecipients(to, extra, requester)[len(to):]
	return approvalEmailFields{SendEmail: true, NotifyEmails: notifyEmailsOrEmpty(to), CCEmails: notifyEmailsOrEmpty(cc), Message: message}
}

// mergeRecipients adds the extra recipients after the resolved approvers, each
// address once (ignoring case) and never the requester.
func mergeRecipients(resolved, extra []string, requester string) []string {
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(requester)): true}
	out := make([]string, 0, len(resolved)+len(extra))
	for _, list := range [][]string{resolved, extra} {
		for _, e := range list {
			k := strings.ToLower(strings.TrimSpace(e))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

// notifyEmailsOrEmpty makes the list a JSON array even when nobody was found.
func notifyEmailsOrEmpty(emails []string) []string {
	if emails == nil {
		return []string{}
	}
	return emails
}

// bodyIsEmpty reports whether the request carries no body at all, leaving the
// body readable for whoever reads it next.
func bodyIsEmpty(r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
	if err != nil {
		// Hand the failed read on to whoever reads next instead of replaying
		// the partial bytes as a complete body.
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), &failedReader{err: err}))
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	// An oversize body is never "empty", however much of it is whitespace: the
	// next read refuses it with 413.
	if len(raw) > maxRequestBodyBytes {
		return false
	}
	return len(bytes.TrimSpace(raw)) == 0
}

// failedReader returns err on every read.
type failedReader struct{ err error }

func (f *failedReader) Read([]byte) (int, error) { return 0, f.err }

// readStrictJSON reads one JSON object into dst: unknown fields, trailing data
// and an oversize body are refused with the matching status.
func readStrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return false
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return false
	}
	return true
}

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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

const (
	maxProductDiscussionCommentChars = 60000

	msgPDWriteSignedIn           = "A signed-in user is required to act on a product discussion."
	msgPDCommentInvalid          = "A comment of 1 to 60000 characters is required."
	msgPDKeyInvalid              = "The Idempotency-Key must be 1 to 200 characters."
	msgPDKeyReused               = "This idempotency key was already used for a different request."
	msgPDLinkInactive            = "The GitHub issue is no longer linked to this product discussion."
	msgPDNotWaitingOnCS          = "The discussion is not waiting on customer support."
	msgPDCommandPending          = "A request of this kind is already waiting to be delivered to GitHub."
	msgPDNoTrackingBoard         = "No project board is configured for this issue's repository."
	msgPDAlreadyClosed           = "The GitHub issue is already closed."
	msgPDCommandNotFailed        = "Only a failed request can be retried."
	msgPDUnsupportedStatus       = "Only WAITING_ON_PRODUCT_TEAM can be set."
	msgPDNotClosed               = "The GitHub issue is not closed."
	msgPDDiscussionClosed        = "This discussion is closed."
	msgPDStatePending            = "A close of this discussion is already waiting to be delivered to GitHub."
	productDiscussionCommentNote = "(CS) wrote:"
)

// ProductDiscussionWriteService queues the portal's write actions on a product discussion
// for delivery to GitHub (the worker, ProductDiscussionCommandWorker, delivers them).
// Every method is for internal callers only, and none changes the issue's stored
// board or GitHub state: that changes only when GitHub confirms it through the
// webhook or the reconciliation.
//
// Each method returns replay true when the Idempotency-Key matched an earlier
// request on the item: the first command is returned and nothing new is queued.
type ProductDiscussionWriteService interface {
	AddComment(ctx context.Context, workItemID, key string, req domain.AddProductDiscussionCommentRequest) (resp domain.AddProductDiscussionCommentResponse, replay bool, err error)
	SetBoardStatus(ctx context.Context, workItemID, key string, req domain.SetProductDiscussionBoardStatusRequest) (cmd domain.GitHubCommand, replay bool, err error)
	Close(ctx context.Context, workItemID, key string) (cmd domain.GitHubCommand, replay bool, err error)
	Retry(ctx context.Context, workItemID, commandID string) (domain.GitHubCommand, error)
}

type productDiscussionWriteService struct {
	repo   repository.GitHubCommandRepository
	access AccessService
}

// NewProductDiscussionWriteService constructs a ProductDiscussionWriteService.
func NewProductDiscussionWriteService(repo repository.GitHubCommandRepository, access AccessService) ProductDiscussionWriteService {
	return &productDiscussionWriteService{repo: repo, access: access}
}

// productDiscussionCommentBody is the text sent to GitHub for a portal comment (P6).
//
// The name is made safe here too, because the attribution line is only removed again
// when it has the shape stripPortalAttribution looks for: a bold, non-empty name on
// one line with no "*". A name that is empty once cleaned (callers pass the e-mail when
// no display name is known, and that is not cleaned) becomes "CS".
func productDiscussionCommentBody(displayName, text string) string {
	displayName = strings.Join(strings.Fields(strings.NewReplacer("*", "", "\r", " ", "\n", " ", "\t", " ").Replace(displayName)), " ")
	if displayName == "" {
		displayName = "CS"
	}
	return "**" + displayName + "** " + productDiscussionCommentNote + "\n\n" + text
}

// portalAttributionRE is the first paragraph productDiscussionCommentBody puts in front of
// a portal comment: a bold name (cleanDisplayName leaves no "*" in it), the note, and
// a blank line. Either line ending is accepted, as GitHub may return CRLF.
var portalAttributionRE = regexp.MustCompile(`^\*\*([^*\r\n]+)\*\* ` + regexp.QuoteMeta(productDiscussionCommentNote) + `\r?\n\r?\n`)

// stripPortalAttribution removes the attribution line productDiscussionCommentBody
// wrote, returning the user's own text. The display name is not stored with the
// command, so the line is recognised by its shape: it is removed only when the body
// starts with the full attribution paragraph (bold name, the note, a blank line);
// any other body, including user text that itself starts with bold text, is
// returned unchanged.
func stripPortalAttribution(body string) string {
	m := portalAttributionRE.FindStringSubmatchIndex(body)
	if m == nil || strings.TrimSpace(body[m[2]:m[3]]) == "" {
		return body
	}
	return body[m[1]:]
}

// cleanDisplayName makes a name safe inside the bold attribution line: one line,
// no emphasis, mention or link markup.
func cleanDisplayName(name string) string {
	name = strings.NewReplacer("*", "", "_", "", "`", "", "@", "", "[", "", "]", "", "<", "", ">", "",
		"\r", " ", "\n", " ", "\t", " ").Replace(name)
	return strings.Join(strings.Fields(name), " ")
}

func (s *productDiscussionWriteService) caller(ctx context.Context, workItemID, key string) (email string, cleanKey string, err error) {
	if err := RequireInternalCaller(ctx, s.access, productWorkItemForbidden); err != nil {
		return "", "", err
	}
	if !validate.IsUUID(workItemID) {
		return "", "", &apierror.ValidationError{Msg: fmt.Sprintf("id contains invalid UUID: %q", workItemID)}
	}
	email = strings.TrimSpace(auth.IdentityFromContext(ctx).UserEmail)
	if email == "" {
		return "", "", &apierror.ValidationError{Msg: msgPDWriteSignedIn}
	}
	cleanKey = strings.TrimSpace(key)
	if cleanKey != "" && utf8.RuneCountInString(cleanKey) > maxIdempotencyKeyChars {
		return "", "", &apierror.ValidationError{Msg: msgPDKeyInvalid}
	}
	return email, cleanKey, nil
}

// link reads the issue's link, 404 for a work item that is not a product discussion.
func (s *productDiscussionWriteService) link(ctx context.Context, workItemID string) (*repository.CommandLink, error) {
	l, err := s.repo.LinkForCommand(ctx, workItemID)
	if errors.Is(err, repository.ErrProductDiscussionLinkNotFound) {
		return nil, &apierror.NotFoundError{Msg: msgProductDiscussionNotFound}
	}
	return l, err
}

func conflict(msg, code string) error { return &apierror.ConflictError{Msg: msg, Code: code} }

// replayOf returns the command an Idempotency-Key was used for, when it is one
// of the given kind and was queued by the same caller; a key used for another kind
// or by another user is refused. The caller compares the payload.
func (s *productDiscussionWriteService) replayOf(ctx context.Context, workItemID, key, kind, email string) (*repository.GitHubCommand, error) {
	prev, err := s.repo.FindCommandByKey(ctx, workItemID, key)
	if err != nil || prev == nil {
		return nil, err
	}
	if prev.Kind != kind || !sameRequester(prev.RequestedBy, email) {
		return nil, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	return prev, nil
}

// sameRequester reports whether an earlier command was queued by this caller.
func sameRequester(requestedBy, email string) bool {
	return strings.EqualFold(strings.TrimSpace(requestedBy), email)
}

// displayName is the name the attribution line carries: the user's cleaned name, or
// the email when none is known.
func (s *productDiscussionWriteService) displayName(ctx context.Context, email string) string {
	n, err := s.repo.UserDisplayName(ctx, email)
	if err != nil {
		// A name is a nicety: the email names the author just as well.
		slog.WarnContext(ctx, "product discussion comment: reading the user's name failed; using the email", "err", err)
	}
	if n = cleanDisplayName(n); n != "" {
		return n
	}
	return email
}

// sameComment reports whether an earlier ADD_COMMENT carries the same text. Until it is
// delivered the payload keeps the user's text (rows queued before that, only the GitHub
// body); a delivered one keeps only the hash of the GitHub body, so the body this caller
// would send now is hashed and compared (a name changed since then reads as different).
// A payload with none of these cannot be compared and is taken as the same.
func (s *productDiscussionWriteService) sameComment(ctx context.Context, prev repository.GitHubCommand, email, text string) bool {
	var p struct {
		Body       string `json:"body"`
		Text       string `json:"text"`
		BodySha256 string `json:"bodySha256"`
	}
	_ = json.Unmarshal(prev.Payload, &p)
	switch {
	case p.Text != "":
		return p.Text == text
	case p.Body != "":
		return strings.TrimSpace(stripPortalAttribution(strings.ReplaceAll(p.Body, "\r\n", "\n"))) == text
	case p.BodySha256 != "":
		return p.BodySha256 == repository.CommentBodyHash(productDiscussionCommentBody(s.displayName(ctx, email), text))
	}
	return true
}

func (s *productDiscussionWriteService) AddComment(ctx context.Context, workItemID, key string, req domain.AddProductDiscussionCommentRequest) (domain.AddProductDiscussionCommentResponse, bool, error) {
	var zero domain.AddProductDiscussionCommentResponse
	email, key, err := s.caller(ctx, workItemID, key)
	if err != nil {
		return zero, false, err
	}
	// The key is required here: ADD_COMMENT has no pending-kind unique index, so a client
	// retry without one (an answer lost to a timeout or a closed tab) would queue, and post,
	// the comment a second time. Moves and closes are deduplicated by their indexes.
	if key == "" {
		return zero, false, &apierror.ValidationError{Msg: msgPDKeyInvalid}
	}
	text := strings.TrimSpace(req.Body)
	if n := utf8.RuneCountInString(text); n < 1 || n > maxProductDiscussionCommentChars {
		return zero, false, &apierror.ValidationError{Msg: msgPDCommentInvalid}
	}
	l, err := s.link(ctx, workItemID)
	if err != nil {
		return zero, false, err
	}
	prev, err := s.replayOf(ctx, workItemID, key, repository.CommandAddComment, email)
	if err != nil {
		return zero, false, err
	}
	if prev != nil && !s.sameComment(ctx, *prev, email, text) {
		return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	if prev == nil && l.LinkState != "ACTIVE" {
		return zero, false, conflict(msgPDLinkInactive, apierror.CodeLinkInactive)
	}
	if prev == nil && strings.EqualFold(l.GitHubState, domain.ProductDiscussionStateClosed) {
		return zero, false, conflict(msgPDDiscussionClosed, apierror.CodeDiscussionClosed)
	}
	name := email
	if prev == nil {
		name = s.displayName(ctx, email)
	}
	res, err := s.repo.InsertPortalComment(ctx, repository.PortalCommentInput{
		WorkItemID: workItemID, Text: text, GitHubBody: productDiscussionCommentBody(name, text),
		IdempotencyKey: key, RequestedBy: email,
	})
	if errors.Is(err, repository.ErrIdempotencyKeyReused) {
		return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	if err != nil {
		return zero, false, err
	}
	// A key found only now (a request racing this one) is checked like a replay.
	if res.Existed && (!sameRequester(res.Command.RequestedBy, email) || !s.sameComment(ctx, res.Command, email, text)) {
		return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	return domain.AddProductDiscussionCommentResponse{PendingComment: res.Command.PendingComment(), Command: res.Command.Domain()}, res.Existed, nil
}

// checkMove is the state a move to WOW needs.
func checkMove(l *repository.CommandLink) error {
	switch {
	case l.LinkState != "ACTIVE":
		return conflict(msgPDLinkInactive, apierror.CodeLinkInactive)
	case l.BoardStatus == nil || *l.BoardStatus != "WAITING_ON_CS":
		return conflict(msgPDNotWaitingOnCS, apierror.CodeNotWaitingOnCS)
	case l.BoardProjectNumber == nil:
		return conflict(msgPDNoTrackingBoard, apierror.CodeNoTrackingBoard)
	}
	return nil
}

// checkClose is the state a close needs.
func checkClose(l *repository.CommandLink) error {
	switch {
	case l.LinkState != "ACTIVE":
		return conflict(msgPDLinkInactive, apierror.CodeLinkInactive)
	case strings.EqualFold(l.GitHubState, domain.ProductDiscussionStateClosed):
		return conflict(msgPDAlreadyClosed, apierror.CodeAlreadyClosed)
	}
	return nil
}

// checkReopen is the state a re-open needs.
func checkReopen(l *repository.CommandLink) error {
	switch {
	case l.LinkState != "ACTIVE":
		return conflict(msgPDLinkInactive, apierror.CodeLinkInactive)
	case !strings.EqualFold(l.GitHubState, domain.ProductDiscussionStateClosed):
		return conflict(msgPDNotClosed, apierror.CodeNotClosed)
	}
	return nil
}

// setStatePayloadState is the lowercase state a SET_STATE payload asks for; "closed"
// when the payload is empty, unparseable or has none (old rows always meant close).
func setStatePayloadState(payload []byte) string { return repository.SetStatePayloadState(payload) }

// commandExpected is what a move, close or re-open expects GitHub to look like when it is
// delivered: the link's GitHub state and board column as stored now, and the board the
// column was read on. The worker compares the live column with it, only on that same board,
// and gives way to a newer change made on GitHub.
func commandExpected(l *repository.CommandLink) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"githubState": l.GitHubState, "boardStatusRaw": l.BoardStatusRaw, "boardProjectNumber": l.BoardProjectNumber})
	return b
}

// insert queues a move or close; ErrCommandPending is the 409 command_pending.
func (s *productDiscussionWriteService) insert(ctx context.Context, in repository.NewGitHubCommand) (domain.GitHubCommand, bool, error) {
	c, existed, err := s.repo.InsertCommand(ctx, in)
	if errors.Is(err, repository.ErrCommandPending) {
		return domain.GitHubCommand{}, false, conflict(msgPDCommandPending, apierror.CodeCommandPending)
	}
	if errors.Is(err, repository.ErrIdempotencyKeyReused) {
		return domain.GitHubCommand{}, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	if err != nil {
		return domain.GitHubCommand{}, false, err
	}
	return c.Domain(), existed, nil
}

func (s *productDiscussionWriteService) SetBoardStatus(ctx context.Context, workItemID, key string, req domain.SetProductDiscussionBoardStatusRequest) (domain.GitHubCommand, bool, error) {
	var zero domain.GitHubCommand
	email, key, err := s.caller(ctx, workItemID, key)
	if err != nil {
		return zero, false, err
	}
	if strings.TrimSpace(req.Status) != domain.ProductDiscussionBoardStatusWaitingOnProductTeam {
		return zero, false, &apierror.ValidationError{Msg: msgPDUnsupportedStatus, Code: apierror.CodeUnsupportedStatus}
	}
	l, err := s.link(ctx, workItemID)
	if err != nil {
		return zero, false, err
	}
	prev, err := s.replayOf(ctx, workItemID, key, repository.CommandSetBoardStatus, email)
	if err != nil {
		return zero, false, err
	}
	if prev != nil {
		if !sameBoardStatus(prev.Domain(), domain.ProductDiscussionBoardStatusWaitingOnProductTeam) {
			return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
		}
		return prev.Domain(), true, nil
	}
	if err := checkMove(l); err != nil {
		return zero, false, err
	}
	payload, _ := json.Marshal(map[string]string{"status": domain.ProductDiscussionBoardStatusWaitingOnProductTeam, "rawStatus": "WOW"})
	cmd, existed, err := s.insert(ctx, repository.NewGitHubCommand{
		WorkItemID: workItemID, Kind: repository.CommandSetBoardStatus, Payload: payload, IdempotencyKey: key, RequestedBy: email,
		Expected: commandExpected(l),
	})
	if err == nil && existed && (!sameRequester(cmd.RequestedBy, email) || !sameBoardStatus(cmd, domain.ProductDiscussionBoardStatusWaitingOnProductTeam)) {
		return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	return cmd, existed, err
}

// sameBoardStatus reports whether an earlier move asked for the same column.
func sameBoardStatus(c domain.GitHubCommand, status string) bool {
	return c.TargetStatus != nil && *c.TargetStatus == status
}

func (s *productDiscussionWriteService) Close(ctx context.Context, workItemID, key string) (domain.GitHubCommand, bool, error) {
	var zero domain.GitHubCommand
	email, key, err := s.caller(ctx, workItemID, key)
	if err != nil {
		return zero, false, err
	}
	l, err := s.link(ctx, workItemID)
	if err != nil {
		return zero, false, err
	}
	prev, err := s.replayOf(ctx, workItemID, key, repository.CommandSetState, email)
	if err != nil {
		return zero, false, err
	}
	if prev != nil {
		if setStatePayloadState(prev.Payload) != "closed" {
			return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
		}
		return prev.Domain(), true, nil
	}
	if err := checkClose(l); err != nil {
		return zero, false, err
	}
	payload, _ := json.Marshal(map[string]string{"state": "closed", "stateReason": "completed"})
	c, existed, err := s.repo.InsertCommand(ctx, repository.NewGitHubCommand{
		WorkItemID: workItemID, Kind: repository.CommandSetState, Payload: payload, IdempotencyKey: key, RequestedBy: email,
		Expected: commandExpected(l),
	})
	switch {
	case errors.Is(err, repository.ErrCommandPending):
		return zero, false, conflict(msgPDStatePending, apierror.CodeCommandPending)
	case errors.Is(err, repository.ErrIdempotencyKeyReused):
		return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	case err != nil:
		return zero, false, err
	}
	if existed && (setStatePayloadState(c.Payload) != "closed" || !sameRequester(c.RequestedBy, email)) {
		return zero, false, conflict(msgPDKeyReused, apierror.CodeIdempotencyKeyReused)
	}
	return c.Domain(), existed, nil
}

func (s *productDiscussionWriteService) Retry(ctx context.Context, workItemID, commandID string) (domain.GitHubCommand, error) {
	var zero domain.GitHubCommand
	if _, _, err := s.caller(ctx, workItemID, ""); err != nil {
		return zero, err
	}
	if !validate.IsUUID(commandID) {
		return zero, &apierror.NotFoundError{Msg: "command not found"}
	}
	l, err := s.link(ctx, workItemID)
	if err != nil {
		return zero, err
	}
	cmd, err := s.repo.Get(ctx, commandID)
	if err != nil {
		return zero, err
	}
	if cmd == nil || cmd.WorkItemID != workItemID {
		return zero, &apierror.NotFoundError{Msg: "command not found"}
	}
	if cmd.Status != repository.CommandFailed {
		return zero, conflict(msgPDCommandNotFailed, apierror.CodeCommandNotFailed)
	}
	switch cmd.Kind {
	case repository.CommandAddComment:
		if l.LinkState != "ACTIVE" {
			return zero, conflict(msgPDLinkInactive, apierror.CodeLinkInactive)
		}
	case repository.CommandSetBoardStatus:
		err = checkMove(l)
	case repository.CommandSetState:
		if setStatePayloadState(cmd.Payload) == "open" {
			err = checkReopen(l)
		} else {
			err = checkClose(l)
		}
	}
	if err != nil {
		return zero, err
	}
	out, err := s.repo.Retry(ctx, workItemID, commandID)
	switch {
	case errors.Is(err, repository.ErrCommandNotFound):
		return zero, &apierror.NotFoundError{Msg: "command not found"}
	case errors.Is(err, repository.ErrCommandNotFailed):
		return zero, conflict(msgPDCommandNotFailed, apierror.CodeCommandNotFailed)
	case errors.Is(err, repository.ErrCommandPending):
		return zero, conflict(msgPDCommandPending, apierror.CodeCommandPending)
	case err != nil:
		return zero, err
	}
	return out.Domain(), nil
}

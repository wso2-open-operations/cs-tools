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
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// smeGitIssueStateRecorder keeps what GitHub's webhooks say about each issue
// in an SME team's repository (open or closed, its author, its assignees)
// and about its items on project boards (still on the board, and each
// single-select field's value, such as Status). csm-notification-service
// reads it back through GET /sme-git-issues/status to stop the P0 Git issue
// calls once the issue is assigned and In Progress, or closed, with no
// GitHub token of its own.
//
// Board events come from an organization webhook (GitHub sends
// projects_v2_item to no repository webhook), which sends every board in the
// organization; the repository keeps only items of an issue it already has.
//
// It runs in front of everything else on the webhook and hands every
// delivery on unchanged. A write that fails fails the delivery before the
// rest runs, so it shows as failed on GitHub and a redelivery records it;
// every write is safe to repeat.
type smeGitIssueStateRecorder struct {
	GithubSyncService
	repo repository.SMEGitIssueStateRepository
}

// WithSMEGitIssueStateRecorder puts the recorder in front of svc. Without a
// repository svc is returned as it is.
func WithSMEGitIssueStateRecorder(svc GithubSyncService, repo repository.SMEGitIssueStateRepository) GithubSyncService {
	if svc == nil || repo == nil {
		return svc
	}
	return &smeGitIssueStateRecorder{GithubSyncService: svc, repo: repo}
}

// HandleWebhook implements GithubSyncService.
func (r *smeGitIssueStateRecorder) HandleWebhook(ctx context.Context, d Delivery) (Outcome, error) {
	if o, ok := observeSMEGitIssue(d); ok {
		if _, err := r.repo.Record(ctx, o); err != nil {
			return Outcome{}, fmt.Errorf("sme git issue: the issue's state was not recorded: %w", err)
		}
	}
	if b, ok := observeSMEGitIssueBoardItem(ctx, d); ok {
		if _, err := r.repo.RecordBoard(ctx, b); err != nil {
			return Outcome{}, fmt.Errorf("sme git issue: the board item was not recorded: %w", err)
		}
	}
	return r.GithubSyncService.HandleWebhook(ctx, d)
}

// observeSMEGitIssue reads an issues or issue_comment delivery; ok is false
// for anything else. A comment delivery is read for the issue it carries.
func observeSMEGitIssue(d Delivery) (repository.SMEGitIssueObservation, bool) {
	if d.Event != "issues" && d.Event != "issue_comment" {
		return repository.SMEGitIssueObservation{}, false
	}
	p := d.Payload
	owner, name := p.Repository.Owner.Login, p.Repository.Name
	if owner == "" || name == "" || p.Issue.Number <= 0 {
		return repository.SMEGitIssueObservation{}, false
	}
	o := repository.SMEGitIssueObservation{
		Repository:  owner + "/" + name,
		Number:      p.Issue.Number,
		NodeID:      p.Issue.NodeID,
		AuthorLogin: p.Issue.User.Login,
		State:       strings.ToLower(p.Issue.State),
		UpdatedAt:   p.Issue.UpdatedAt,
	}
	if o.State != "closed" {
		o.State = "open"
	}
	for _, a := range p.Issue.Assignees {
		if a.Login != "" {
			o.Assignees = append(o.Assignees, a.Login)
		}
	}
	return o, true
}

// boardItemRemoved maps a projects_v2_item action onto the item's place on
// its board; an action not listed (edited, reordered) does not move it.
var boardItemRemoved = map[string]bool{
	"deleted": true, "archived": true,
	"restored": false, "created": false, "converted": false,
}

// observeSMEGitIssueBoardItem reads a projects_v2_item delivery about an
// issue's item, or a draft item's field edit; ok is false when it has nothing
// to record: another kind of item, a reorder, a draft's move, or an edit that
// is not a single-select field's value.
//
// A draft item's Status edits are recorded (held under the item) so that a
// draft set "In Progress" and then converted to an issue keeps its Status:
// the conversion (Converted) moves them to the issue. An edit to a field not
// named Status is passed on as RenameOnly: GitHub sends no event when a field
// is renamed, so this is how a renamed Status field stops counting.
func observeSMEGitIssueBoardItem(ctx context.Context, d Delivery) (repository.SMEGitIssueBoardObservation, bool) {
	item := d.Payload.ProjectsV2Item
	if d.Event != "projects_v2_item" || item == nil || item.NodeID == "" {
		return repository.SMEGitIssueBoardObservation{}, false
	}
	draft := strings.EqualFold(item.ContentType, "DraftIssue")
	if !draft && (item.ContentNodeID == "" || !strings.EqualFold(item.ContentType, "Issue")) {
		return repository.SMEGitIssueBoardObservation{}, false
	}
	b := repository.SMEGitIssueBoardObservation{
		ItemNodeID:    item.NodeID,
		IssueNodeID:   item.ContentNodeID,
		ProjectNodeID: item.ProjectNodeID,
		UpdatedAt:     item.UpdatedAt,
		Draft:         draft,
	}
	if draft {
		// Only a draft's field edits matter; it is not on any issue's
		// board place until converted.
		b.IssueNodeID = ""
	} else if removed, ok := boardItemRemoved[d.Payload.Action]; ok {
		b.Removed = &removed
		b.Converted = d.Payload.Action == "converted"
		return b, true
	}
	if d.Payload.Action != "edited" || d.Payload.Changes == nil || d.Payload.Changes.FieldValue == nil {
		return repository.SMEGitIssueBoardObservation{}, false
	}
	fv := d.Payload.Changes.FieldValue
	value, ok := singleSelectValue(fv)
	if !ok {
		if fv.FieldNodeID != "" && len(fv.To) == 0 && strings.EqualFold(fv.FieldType, "single_select") {
			// The stop check depends on GitHub sending the new value; say so
			// if it ever stops. Ids only.
			slog.WarnContext(ctx, "sme git issue: board edit carried no value",
				"delivery", d.ID, "item", item.NodeID, "field", fv.FieldNodeID)
		}
		return repository.SMEGitIssueBoardObservation{}, false
	}
	// Only the Status field takes the issue, so another field set to an
	// option called "In Progress" never stops the calls.
	name := strings.TrimSpace(fv.FieldName)
	if name == "" {
		// GitHub has always sent the field's name; without it the stop check
		// cannot tell Status apart, so say so if it ever stops. Ids only.
		slog.WarnContext(ctx, "sme git issue: board edit carried no field name",
			"delivery", d.ID, "item", item.NodeID, "field", fv.FieldNodeID)
		return repository.SMEGitIssueBoardObservation{}, false
	}
	b.Field = &repository.SMEGitIssueBoardFieldChange{FieldNodeID: fv.FieldNodeID, FieldName: fv.FieldName, Value: value,
		RenameOnly: !strings.EqualFold(name, smeGitIssueStatusFieldName)}
	return b, true
}

// smeGitIssueStatusFieldName is the project board field whose "In Progress"
// option takes an issue; matched ignoring case and surrounding spaces.
const smeGitIssueStatusFieldName = "Status"

// singleSelectValue is the option name a single-select field moved to: an
// option object's name, a plain name, or "" when the field was cleared (null).
// ok is false for another field type, a missing field id or a missing value.
// With no field type, only an option object is taken as a single select.
func singleSelectValue(fv *ProjectsV2FieldValueChange) (string, bool) {
	if fv.FieldNodeID == "" || len(fv.To) == 0 {
		return "", false
	}
	typed := strings.EqualFold(fv.FieldType, "single_select")
	if fv.FieldType != "" && !typed {
		return "", false
	}
	raw := strings.TrimSpace(string(fv.To))
	if raw == "null" {
		return "", typed
	}
	var option struct {
		Name *string `json:"name"`
	}
	if strings.HasPrefix(raw, "{") {
		if err := json.Unmarshal(fv.To, &option); err != nil || option.Name == nil {
			return "", false
		}
		return *option.Name, true
	}
	var name string
	if typed && json.Unmarshal(fv.To, &name) == nil {
		return name, true
	}
	return "", false
}

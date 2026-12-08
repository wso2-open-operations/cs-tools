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
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The product SME teams of the P0 Git issue calls, and their members. Only a
// member can be made a team's lead (SetLead), and a lead is not taken off the
// team until they are removed as a lead.

var (
	// smeTeamKeyRe is a Team Schedule team key, as the portal checks it.
	smeTeamKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	// smeRepositoryRe is GitHub's owner/repo.
	smeRepositoryRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
)

func smeTeamName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return "", &apierror.ValidationError{Msg: "name is required"}
	}
	if utf8.RuneCountInString(n) > 255 {
		return "", &apierror.ValidationError{Msg: "name is longer than 255 characters"}
	}
	return n, nil
}

func smeRepository(repo string) (string, error) {
	r := strings.TrimSpace(repo)
	if !smeRepositoryRe.MatchString(r) {
		return "", &apierror.ValidationError{Msg: "repository must be owner/repo, as GitHub names it"}
	}
	return r, nil
}

func (s *smeGitIssueAlertService) CreateTeam(ctx context.Context, req domain.CreateSMEGitIssueTeamRequest) (domain.SMEGitIssueTeam, error) {
	actor, err := s.requireEditor(ctx)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if req.Name, err = smeTeamName(req.Name); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	req.Key = strings.ToLower(strings.TrimSpace(req.Key))
	if !smeTeamKeyRe.MatchString(req.Key) {
		return domain.SMEGitIssueTeam{}, &apierror.ValidationError{Msg: "key must be lower-case letters, digits, - or _, starting with a letter or digit (at most 64)"}
	}
	if req.Repository, err = smeRepository(req.Repository); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if err := s.repo.CreateTeam(ctx, actor, req); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	return s.repo.GetTeam(ctx, req.Key)
}

func (s *smeGitIssueAlertService) UpdateTeam(ctx context.Context, teamKey string, req domain.UpdateSMEGitIssueTeamRequest) (domain.SMEGitIssueTeam, error) {
	actor, err := s.requireEditor(ctx)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if teamKey, err = smeTeamKey(teamKey); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if req.Name == nil && req.Repository == nil {
		return domain.SMEGitIssueTeam{}, &apierror.ValidationError{Msg: "give a name, a repository, or both"}
	}
	if req.Name != nil {
		n, err := smeTeamName(*req.Name)
		if err != nil {
			return domain.SMEGitIssueTeam{}, err
		}
		req.Name = &n
	}
	if req.Repository != nil {
		r, err := smeRepository(*req.Repository)
		if err != nil {
			return domain.SMEGitIssueTeam{}, err
		}
		req.Repository = &r
	}
	if err := s.repo.UpdateTeam(ctx, actor, teamKey, req.Name, req.Repository); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	return s.repo.GetTeam(ctx, teamKey)
}

// memberArgs checks the caller and the path of a member change.
func (s *smeGitIssueAlertService) memberArgs(ctx context.Context, teamKey, userID string) (actor, key string, err error) {
	if actor, err = s.requireEditor(ctx); err != nil {
		return "", "", err
	}
	if err = validateUUIDs("userId", []string{userID}); err != nil {
		return "", "", err
	}
	if key, err = smeTeamKey(teamKey); err != nil {
		return "", "", err
	}
	return actor, key, nil
}

func (s *smeGitIssueAlertService) AddMember(ctx context.Context, teamKey, userID string) (domain.SMEGitIssueTeam, error) {
	actor, key, err := s.memberArgs(ctx, teamKey, userID)
	if err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	if err := s.repo.UpsertMember(ctx, actor, key, userID); err != nil {
		return domain.SMEGitIssueTeam{}, err
	}
	return s.repo.GetTeam(ctx, key)
}

func (s *smeGitIssueAlertService) RemoveMember(ctx context.Context, teamKey, userID string) error {
	actor, key, err := s.memberArgs(ctx, teamKey, userID)
	if err != nil {
		return err
	}
	removed, isLead, err := s.repo.DeleteMember(ctx, actor, key, userID)
	switch {
	case err != nil:
		return err
	case isLead:
		return &apierror.ConflictError{Code: "sme_member_is_lead", Msg: "That person is an SME lead of this team: remove them as a lead first."}
	case !removed:
		return &apierror.NotFoundError{Msg: "that person is not a member of this team"}
	}
	return nil
}

// isSMEMember: whether the user is one of the team's members.
func isSMEMember(team domain.SMEGitIssueTeam, userID string) bool {
	for _, m := range team.Members {
		if strings.EqualFold(m.UserID, userID) {
			return true
		}
	}
	return false
}

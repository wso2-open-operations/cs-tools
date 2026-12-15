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
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// ABTAlertRuleService manages ABT case alert spaces: Google Chat spaces that
// get one CRE ABT's cases (or every ABT's) for the alerts they tick.
// whoIsAsking decides who may manage them; csm-notification-service reads them
// through Runtime.
type ABTAlertRuleService interface {
	List(ctx context.Context) (domain.ABTAlertRulesResponse, error)
	Create(ctx context.Context, req domain.SaveABTAlertRuleRequest) (domain.ABTAlertRule, error)
	Update(ctx context.Context, ruleID string, req domain.SaveABTAlertRuleRequest) (domain.ABTAlertRule, error)
	Delete(ctx context.Context, ruleID string) error
	SendTestCard(ctx context.Context, ruleID string) (domain.ABTAlertTestCardResponse, error)
	Runtime(ctx context.Context) (domain.ABTAlertRuntime, error)
}

// ABTAlertRuleConfig is the deployment's settings for the service.
type ABTAlertRuleConfig struct {
	AdminRoles []string // AUTH_ADMIN_ROLES
	// RuntimeClientIDs (CASE_ALERTS_RUNTIME_CLIENT_IDS, shared with Case
	// Alerts) are the service clients that may read the spaces with their
	// URLs. Empty lets none (see Runtime).
	RuntimeClientIDs []string
}

// abtAlertAllTeamsName names a space that gets every ABT's cases;
// abtAlertNoTeamName one that gets the cases whose account has no ABT.
const (
	abtAlertAllTeamsName = "All ABT teams"
	abtAlertNoTeamName   = "No ABT assigned"
)

var abtAlertSeverities = []string{"S0", "S1", "S2", "S3", "S4"}

type abtAlertRuleService struct {
	repo     repository.ABTAlertRuleRepository
	people   repository.PagingChainRepository
	access   AccessService
	cfg      ABTAlertRuleConfig
	poster   chatPoster
	runtimes map[string]bool
	now      func() time.Time
}

// NewABTAlertRuleService constructs the service.
func NewABTAlertRuleService(repo repository.ABTAlertRuleRepository, people repository.PagingChainRepository,
	access AccessService, cfg ABTAlertRuleConfig) ABTAlertRuleService {
	runtimes := map[string]bool{}
	for _, id := range cfg.RuntimeClientIDs {
		if id = strings.TrimSpace(id); id != "" {
			runtimes[id] = true
		}
	}
	return &abtAlertRuleService{repo: repo, people: people, access: access, cfg: cfg,
		poster: newHTTPChatPoster(), runtimes: runtimes, now: time.Now}
}

// abtCaller is who is asking. leadOf is nil for a manager of every space;
// for an ABT's Team lead who is not one, it holds the keys (lower case) of the
// teams they are Team lead of, and they manage only the spaces of those that
// are CRE ABTs. teams holds the CRE ABTs when whoIsAsking already read them,
// so a request reads them once.
type abtCaller struct {
	email  string
	leadOf map[string]bool
	teams  *abtTeams
}

// managesEverySpace reports whether the caller manages every space: every
// ABT's, the every-ABT ones and the no-ABT ones.
func (c abtCaller) managesEverySpace() bool { return c.leadOf == nil }

// mayManage reports whether the caller may manage a space of this scope:
// every scope for a manager of every space; for an ABT's Team lead, only an
// ABT they lead that is a CRE ABT in abts.
func (c abtCaller) mayManage(teamKey string, noABT bool, abts abtTeams) bool {
	if c.managesEverySpace() {
		return true
	}
	if noABT || teamKey == "" {
		return false
	}
	_, isABT := abts.byKey[teamKey]
	return isABT && c.leadOf[strings.ToLower(teamKey)]
}

// errABTNotYourSpace refuses an ABT's Team lead a space of another scope.
var errABTNotYourSpace = &apierror.ForbiddenError{Msg: "an ABT's Team lead can manage only the spaces of the ABTs " +
	"they lead, not every ABT's, No ABT's or another ABT's"}

// spaceManager decides whether a caller who is not a CRE alert-settings
// manager manages ABT spaces. The America lead and the Americas team's Team
// leads manage every space (leadOf nil). The Team lead (role lead) of a CRE
// ABT manages only that ABT's spaces (leadOf set). The America lead role
// counts only on the Americas team: the Case Paging screen can give it on any
// CRE team. Roles are matched exactly, as authorityOf matches them; team keys
// ignore case. It returns the CRE ABTs when it read them.
func (s *abtAlertRuleService) spaceManager(
	ctx context.Context, who repository.PagingCaller,
) (ok bool, leadOf map[string]bool, teams *abtTeams, err error) {
	leads, americaLeadOf := map[string]bool{}, map[string]bool{}
	for _, m := range who.Memberships {
		switch m.Role {
		case memberRoleLead:
			leads[strings.ToLower(m.TeamKey)] = true
		case memberRoleAmerica:
			americaLeadOf[strings.ToLower(m.TeamKey)] = true
		}
	}
	if len(leads) == 0 && len(americaLeadOf) == 0 {
		return false, nil, nil, nil
	}
	americas, err := s.repo.AmericasTeamKeys(ctx)
	if err != nil {
		return false, nil, nil, err
	}
	for _, k := range americas {
		if k = strings.ToLower(k); leads[k] || americaLeadOf[k] {
			return true, nil, nil, nil
		}
	}
	if len(leads) == 0 {
		return false, nil, nil, nil
	}
	t, err := s.abtTeams(ctx)
	if err != nil {
		return false, nil, nil, err
	}
	for _, abt := range t.list {
		if leads[strings.ToLower(abt.Key)] {
			return true, leads, &t, nil
		}
	}
	return false, nil, nil, nil
}

// whoIsAsking returns the caller when they may manage ABT case alert spaces.
// A CRE alert-settings manager (the admin roles, then
// pagingAuthority.managesCREAlerts, shared with Case Alerts), the America lead
// and the Americas team's Team leads manage every space; the Team lead of a
// CRE ABT manages that ABT's (abtCaller.mayManage).
func (s *abtAlertRuleService) whoIsAsking(ctx context.Context) (abtCaller, error) {
	if err := RequireInternalCaller(ctx, s.access,
		"the ABT case alert spaces are only available to internal staff"); err != nil {
		return abtCaller{}, err
	}
	id := auth.IdentityFromContext(ctx)
	if id.UserEmail == "" {
		return abtCaller{}, &apierror.ForbiddenError{
			Msg: "the ABT case alert spaces need a user token, not a service credential"}
	}
	if holdsAnyRole(id.Roles, s.cfg.AdminRoles) {
		return abtCaller{email: id.UserEmail}, nil
	}
	who, err := s.people.CallerAuthority(ctx, id.UserEmail)
	if err != nil {
		return abtCaller{}, err
	}
	a := authorityOf(who)
	if a.managesCREAlerts() {
		return abtCaller{email: id.UserEmail}, nil
	}
	ok, leadOf, teams, err := s.spaceManager(ctx, who)
	if err != nil {
		return abtCaller{}, err
	}
	if ok {
		return abtCaller{email: id.UserEmail, leadOf: leadOf, teams: teams}, nil
	}
	return abtCaller{}, errNotABTManager
}

// errNotABTManager refuses a caller who manages no ABT case alert space.
var errNotABTManager = &apierror.ForbiddenError{Msg: "only a CRE rota admin, the CRE or CS head, " +
	"an ABT's or the Americas team's Team lead, the America lead, or an admin can see the ABT case alert spaces"}

// abtTeams is the CRE ABTs, in name order and by key.
type abtTeams struct {
	list  []domain.ABTAlertTeam
	byKey map[string]domain.ABTAlertTeam
}

// teamsFor returns the CRE ABTs, read once per request: whoIsAsking's copy
// when it has one.
func (s *abtAlertRuleService) teamsFor(ctx context.Context, c abtCaller) (abtTeams, error) {
	if c.teams != nil {
		return *c.teams, nil
	}
	return s.abtTeams(ctx)
}

func (s *abtAlertRuleService) abtTeams(ctx context.Context) (abtTeams, error) {
	rows, err := s.repo.ABTTeams(ctx)
	if err != nil {
		return abtTeams{}, err
	}
	return newABTTeams(rows), nil
}

func newABTTeams(rows []domain.ABTAlertTeam) abtTeams {
	t := abtTeams{list: rows, byKey: map[string]domain.ABTAlertTeam{}}
	for _, r := range rows {
		t.byKey[r.Key] = r
	}
	return t
}

func ruleView(r repository.ABTAlertRuleRow) domain.ABTAlertRule {
	v := domain.ABTAlertRule{
		ID: r.ID, NoABT: r.NoABT, Options: optionViews(r.Options),
		WebhookSetAt: r.WebhookSetAt, LastTestAt: r.LastTestAt,
		UpdatedBy: r.UpdatedBy, UpdatedOn: r.UpdatedOn,
	}
	if r.TeamKey != "" && !r.NoABT {
		v.Team = &domain.ABTAlertTeam{Key: r.TeamKey, Name: r.TeamName}
	}
	if r.WebhookHint != nil && *r.WebhookHint != "" {
		v.HasWebhook, v.WebhookHint = true, *r.WebhookHint
	}
	if r.WebhookSetBy != nil {
		v.WebhookSetBy = *r.WebhookSetBy
	}
	if r.LastTestStatus != nil {
		v.LastTestStatus = *r.LastTestStatus
	}
	return v
}

func optionViews(rows []domain.ABTAlertOption) []domain.ABTAlertOption {
	out := make([]domain.ABTAlertOption, 0, len(rows))
	for _, o := range rows {
		out = append(out, domain.ABTAlertOption{
			Kind: o.Kind, Severities: nonNilList(o.Severities), SLALevels: nonNilList(o.SLALevels),
		})
	}
	return out
}

func nonNilList[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// spaceName names a space in its test card and in the alert service's logs.
func spaceName(r repository.ABTAlertRuleRow) string {
	if r.NoABT {
		return abtAlertNoTeamName
	}
	if r.TeamKey == "" {
		return abtAlertAllTeamsName
	}
	return r.TeamName
}

// List implements ABTAlertRuleService.
func (s *abtAlertRuleService) List(ctx context.Context) (domain.ABTAlertRulesResponse, error) {
	c, err := s.whoIsAsking(ctx)
	if errors.Is(err, errNotABTManager) {
		// An empty answer, as Case Alerts gives, not a refusal per page view.
		return domain.ABTAlertRulesResponse{Rules: []domain.ABTAlertRule{}, ABTTeams: []domain.ABTAlertTeam{}}, nil
	}
	if err != nil {
		return domain.ABTAlertRulesResponse{}, err
	}
	teams, err := s.teamsFor(ctx, c)
	if err != nil {
		return domain.ABTAlertRulesResponse{}, err
	}
	rows, err := s.repo.ListRules(ctx)
	if err != nil {
		return domain.ABTAlertRulesResponse{}, err
	}
	// Every space is listed; an ABT's Team lead may change only their ABTs'
	// and is offered only those to add a space for.
	out := domain.ABTAlertRulesResponse{
		CanView: true, Rules: []domain.ABTAlertRule{}, ABTTeams: []domain.ABTAlertTeam{},
		CanManageEveryABT: c.managesEverySpace(),
	}
	for _, t := range teams.list {
		if c.mayManage(t.Key, false, teams) {
			out.ABTTeams = append(out.ABTTeams, t)
		}
	}
	for _, r := range rows {
		v := ruleView(r)
		v.CanEdit = c.mayManage(r.TeamKey, r.NoABT, teams)
		out.Rules = append(out.Rules, v)
	}
	return out, nil
}

// normalizeRuleWrite validates a space's fields and puts its options and
// their lists in a fixed, de-duplicated order. The saved team (savedTeam, ""
// for a new space) passes even if it is no longer a CRE ABT, so the space can
// still be edited.
func normalizeRuleWrite(
	w repository.ABTAlertRuleWrite, teams abtTeams, savedTeam string,
) (repository.ABTAlertRuleWrite, error) {
	// A no-ABT space has no team; the request checks keep the two apart.
	if w.NoABT && w.TeamKey != "" {
		return w, errABTScopeConflict
	}
	// "" is every ABT; blanks are a mistake, not that choice.
	raw := w.TeamKey
	w.TeamKey = strings.TrimSpace(w.TeamKey)
	if raw != "" && w.TeamKey == "" {
		return w, &apierror.ValidationError{Msg: `teamKey must be a CRE ABT, or "" for every ABT; it is blank`}
	}
	if _, ok := teams.byKey[w.TeamKey]; !w.NoABT && w.TeamKey != "" && w.TeamKey != savedTeam && !ok {
		return w, &apierror.ValidationError{Msg: "teamKey must be a CRE ABT, or empty for every ABT"}
	}
	byKind := map[string]domain.ABTAlertOption{}
	for _, o := range w.Options {
		kind := strings.ToLower(strings.TrimSpace(o.Kind))
		if !slices.Contains(domain.ABTAlertKinds, kind) {
			return w, &apierror.ValidationError{
				Msg: "an option's kind may only be one of " + strings.Join(domain.ABTAlertKinds, ", ")}
		}
		if _, dup := byKind[kind]; dup {
			return w, &apierror.ValidationError{Msg: fmt.Sprintf("%s is listed twice", kind)}
		}
		opt, err := normalizeOption(kind, o)
		if err != nil {
			return w, err
		}
		byKind[kind] = opt
	}
	if len(byKind) == 0 {
		return w, &apierror.ValidationError{Msg: "pick at least one alert"}
	}
	w.Options = nil
	for _, kind := range domain.ABTAlertKinds {
		if o, ok := byKind[kind]; ok {
			w.Options = append(w.Options, o)
		}
	}
	return w, nil
}

// abtTeamGone turns a team reclassified after the service checked it (the
// repository re-checks it in the write's transaction) into the same 400 the
// service's own check gives.
func abtTeamGone(err error) error {
	if errors.Is(err, repository.ErrABTTeamNotABT) {
		return &apierror.ValidationError{Msg: "teamKey must be a CRE ABT, or empty for every ABT"}
	}
	return err
}

// errABTSpaceChanged refuses a change whose expectedUpdatedOn is not the space's
// updatedOn: someone else saved it after the editor opened it.
var errABTSpaceChanged = &apierror.ConflictError{Msg: "This space was changed by someone else after you opened it; " +
	"reopen it to see the latest and make your change again."}

// errABTScopeConflict refuses a space that is both no ABT and a team's.
var errABTScopeConflict = &apierror.ValidationError{
	Msg: "noAbt true cannot be sent with a teamKey: a space is for one ABT, every ABT, or no ABT"}

// checkABTScope refuses a request whose scope fields contradict each other:
// noAbt true with a non-empty teamKey.
func checkABTScope(req domain.SaveABTAlertRuleRequest) error {
	if req.NoABT != nil && *req.NoABT && req.TeamKey != nil && *req.TeamKey != "" {
		return errABTScopeConflict
	}
	return nil
}

// isSLALevel reports whether level is a checkpoint an SLA alert may pick.
func isSLALevel(level int) bool {
	return level >= domain.ABTAlertSLALevelMin && level <= domain.ABTAlertSLALevelMax &&
		level%domain.ABTAlertSLALevelStep == 0
}

// normalizeOption checks that only case alerts carry severities and that an
// SLA alert, and only an SLA alert, carries one to three SLA levels,
// de-duplicated and in ascending order.
func normalizeOption(kind string, o domain.ABTAlertOption) (domain.ABTAlertOption, error) {
	out := domain.ABTAlertOption{Kind: kind, Severities: []string{}, SLALevels: []int{}}
	if len(o.Severities) > 0 && !strings.HasPrefix(kind, "case_") {
		return out, &apierror.ValidationError{Msg: kind + " takes no severities"}
	}
	sevs, err := pickKnown(kind+" severities", o.Severities, abtAlertSeverities, strings.ToUpper)
	if err != nil {
		return out, err
	}
	out.Severities = sevs
	isSLA := strings.HasSuffix(kind, "_sla")
	if !isSLA && len(o.SLALevels) > 0 {
		return out, &apierror.ValidationError{Msg: kind + " takes no SLA levels"}
	}
	for _, level := range o.SLALevels {
		if slices.Contains(out.SLALevels, level) {
			continue
		}
		if !isSLALevel(level) {
			return out, &apierror.ValidationError{Msg: fmt.Sprintf("SLA levels may only be multiples of %d from %d to %d",
				domain.ABTAlertSLALevelStep, domain.ABTAlertSLALevelMin, domain.ABTAlertSLALevelMax)}
		}
		out.SLALevels = append(out.SLALevels, level)
	}
	if len(out.SLALevels) > domain.ABTAlertMaxSLALevels {
		return out, &apierror.ValidationError{
			Msg: fmt.Sprintf("%s may have at most %d SLA levels", kind, domain.ABTAlertMaxSLALevels)}
	}
	slices.Sort(out.SLALevels)
	if isSLA && len(out.SLALevels) == 0 {
		return out, &apierror.ValidationError{Msg: kind + " needs at least one SLA level"}
	}
	return out, nil
}

// pickKnown returns the values of got that are in known, normalized by norm,
// de-duplicated and in known's order; an unknown value is an error.
func pickKnown(field string, got, known []string, norm func(string) string) ([]string, error) {
	seen := map[string]bool{}
	for _, v := range got {
		v = norm(strings.TrimSpace(v))
		if !slices.Contains(known, v) {
			return nil, &apierror.ValidationError{Msg: fmt.Sprintf("%s may only contain %s", field, strings.Join(known, ", "))}
		}
		seen[v] = true
	}
	out := []string{}
	for _, k := range known {
		if seen[k] {
			out = append(out, k)
		}
	}
	return out, nil
}

// Create implements ABTAlertRuleService.
func (s *abtAlertRuleService) Create(
	ctx context.Context, req domain.SaveABTAlertRuleRequest,
) (domain.ABTAlertRule, error) {
	c, err := s.whoIsAsking(ctx)
	if err != nil {
		return domain.ABTAlertRule{}, err
	}
	actor := c.email
	teams, err := s.teamsFor(ctx, c)
	if err != nil {
		return domain.ABTAlertRule{}, err
	}
	if err := checkABTScope(req); err != nil {
		return domain.ABTAlertRule{}, err
	}
	// Every ABT is a choice, never the default for a missing team.
	var w repository.ABTAlertRuleWrite
	switch {
	case req.NoABT != nil && *req.NoABT:
		w.NoABT = true
	case req.TeamKey != nil:
		w.TeamKey = *req.TeamKey
	default:
		return domain.ABTAlertRule{}, &apierror.ValidationError{
			Msg: `teamKey or noAbt is required: an ABT's key, "" for every ABT, or noAbt true for cases with no ABT`}
	}
	if req.Options != nil {
		w.Options = *req.Options
	}
	if w, err = normalizeRuleWrite(w, teams, ""); err != nil {
		return domain.ABTAlertRule{}, err
	}
	if !c.mayManage(w.TeamKey, w.NoABT, teams) {
		return domain.ABTAlertRule{}, errABTNotYourSpace
	}
	webhook, hint, err := parseABTChatWebhook(derefString(req.WebhookURL))
	if err != nil {
		return domain.ABTAlertRule{}, err
	}
	saved, err := s.repo.CreateRule(ctx, actor, w, webhook, hint)
	if err != nil {
		return domain.ABTAlertRule{}, abtTeamGone(err)
	}
	slog.InfoContext(ctx, "abt alert spaces: space created", "ruleId", saved.ID, "teamKey", w.TeamKey, "noAbt", w.NoABT)
	return editableView(saved), nil
}

// abtWebhookHintMax is abt_alert_rule.webhook_hint's length (VARCHAR(64),
// counted in characters).
const abtWebhookHintMax = 64

// parseABTChatWebhook is parseChatWebhook with a hint that fits the column:
// a space id may be up to 64 characters, which with "spaces/" and the token's
// tail would not, and a save refused by the database after the URL passed
// would fail as a 500. The URL itself is kept whole.
func parseABTChatWebhook(raw string) (string, string, error) {
	webhook, hint, err := parseChatWebhook(raw)
	if err != nil {
		return "", "", &apierror.ValidationError{Msg: err.Error()}
	}
	return webhook, fitABTWebhookHint(hint), nil
}

// fitABTWebhookHint shortens a "spaces/<space> · …<tail>" hint to
// abtWebhookHintMax characters by cutting the space id and marking the cut
// with "…"; the token's tail, which tells two URLs of one space apart, stays.
func fitABTWebhookHint(hint string) string {
	hint = strings.ToValidUTF8(hint, "")
	if utf8.RuneCountInString(hint) <= abtWebhookHintMax {
		return hint
	}
	const sep = " · …"
	space, tail, ok := strings.Cut(hint, sep)
	if !ok {
		return string([]rune(hint)[:abtWebhookHintMax-1]) + "…"
	}
	keep := abtWebhookHintMax - utf8.RuneCountInString(sep+tail) - 1
	if keep < 0 {
		keep = 0
	}
	return string([]rune(space)[:keep]) + "…" + sep + tail
}

// editableView is a space as returned to the manager who just saved it, who
// may edit it.
func editableView(r repository.ABTAlertRuleRow) domain.ABTAlertRule {
	v := ruleView(r)
	v.CanEdit = true
	return v
}

// Update implements ABTAlertRuleService. Absent fields keep their value as
// it is when the change is written (merged under the row lock, so a
// concurrent change to another field is kept); an absent or blank webhook
// keeps the saved URL.
func (s *abtAlertRuleService) Update(
	ctx context.Context, ruleID string, req domain.SaveABTAlertRuleRequest,
) (domain.ABTAlertRule, error) {
	c, err := s.whoIsAsking(ctx)
	if err != nil {
		return domain.ABTAlertRule{}, err
	}
	actor := c.email
	if err := validateUUIDs("ruleId", []string{ruleID}); err != nil {
		return domain.ABTAlertRule{}, err
	}
	if err := checkABTScope(req); err != nil {
		return domain.ABTAlertRule{}, err
	}
	// noAbt false alone says what the space is not, not which scope it moves to.
	if req.NoABT != nil && !*req.NoABT && req.TeamKey == nil {
		return domain.ABTAlertRule{}, &apierror.ValidationError{
			Msg: `noAbt false needs a teamKey: an ABT's key, or "" for every ABT`}
	}
	// A change with nothing in it would still stamp who changed the space.
	if req.TeamKey == nil && req.NoABT == nil && req.Options == nil && strings.TrimSpace(derefString(req.WebhookURL)) == "" {
		return domain.ABTAlertRule{}, &apierror.ValidationError{Msg: "nothing to change: send teamKey, noAbt, options or webhookUrl"}
	}
	var webhook, hint string
	if url := strings.TrimSpace(derefString(req.WebhookURL)); url != "" {
		if webhook, hint, err = parseABTChatWebhook(url); err != nil {
			return domain.ABTAlertRule{}, err
		}
	}
	// The ABTs come from the write's own transaction, read after the space's
	// lock: a list read before it could still offer a team reclassified
	// while this change waited.
	merge := func(cur repository.ABTAlertRuleRow, abts []domain.ABTAlertTeam) (repository.ABTAlertRuleWrite, error) {
		teams := newABTTeams(abts)
		// An ABT's Team lead may change only their ABT's space, checked on the
		// space as it is under its lock: a move committed meanwhile is seen.
		if !c.mayManage(cur.TeamKey, cur.NoABT, teams) {
			return repository.ABTAlertRuleWrite{}, errABTNotYourSpace
		}
		// Checked on the row under its lock, so a change committed after the
		// editor opened the space is never overwritten unseen.
		if req.ExpectedUpdatedOn != nil && !cur.UpdatedOn.Equal(*req.ExpectedUpdatedOn) {
			return repository.ABTAlertRuleWrite{}, errABTSpaceChanged
		}
		w := repository.ABTAlertRuleWrite{TeamKey: cur.TeamKey, NoABT: cur.NoABT, Options: cur.Options}
		switch {
		case req.NoABT != nil && *req.NoABT:
			w.TeamKey, w.NoABT = "", true
		case req.TeamKey != nil:
			w.TeamKey, w.NoABT = *req.TeamKey, false
		}
		if req.Options != nil {
			w.Options = *req.Options
		}
		w, err := normalizeRuleWrite(w, teams, cur.TeamKey)
		if err != nil {
			return w, err
		}
		// Nor may they move it to another ABT, every ABT or no ABT.
		if !c.mayManage(w.TeamKey, w.NoABT, teams) {
			return repository.ABTAlertRuleWrite{}, errABTNotYourSpace
		}
		return w, nil
	}
	saved, err := s.repo.UpdateRule(ctx, actor, ruleID, merge, webhook, hint)
	if err != nil {
		return domain.ABTAlertRule{}, abtTeamGone(err)
	}
	if saved == nil {
		return domain.ABTAlertRule{}, &apierror.NotFoundError{Msg: "no such ABT case alert space"}
	}
	slog.InfoContext(ctx, "abt alert spaces: space changed",
		"ruleId", saved.ID, "teamKey", saved.TeamKey, "noAbt", saved.NoABT, "webhookChanged", webhook != "")
	return editableView(*saved), nil
}

// Delete implements ABTAlertRuleService. It takes no expectedUpdatedOn, and a
// space that is not there is a 404 from the delete itself. A manager of every
// space deletes without a read; an ABT's Team lead's delete checks the space's
// team under its row lock, in the delete's own transaction.
func (s *abtAlertRuleService) Delete(ctx context.Context, ruleID string) error {
	c, err := s.whoIsAsking(ctx)
	if err != nil {
		return err
	}
	if err := validateUUIDs("ruleId", []string{ruleID}); err != nil {
		return err
	}
	var check repository.ABTAlertRuleCheck
	if !c.managesEverySpace() {
		teams, err := s.teamsFor(ctx, c)
		if err != nil {
			return err
		}
		check = func(cur repository.ABTAlertRuleRow) error {
			if !c.mayManage(cur.TeamKey, cur.NoABT, teams) {
				return errABTNotYourSpace
			}
			return nil
		}
	}
	found, err := s.repo.DeleteRule(ctx, c.email, ruleID, check)
	if err != nil {
		return err
	}
	if !found {
		return &apierror.NotFoundError{Msg: "no such ABT case alert space"}
	}
	slog.InfoContext(ctx, "abt alert spaces: space deleted", "ruleId", ruleID)
	return nil
}

// SendTestCard implements ABTAlertRuleService. It shares Case Alerts' rooms'
// two-minute cooldown per space and records whether Google Chat took the card,
// only while the space still has the URL the card went to (409 otherwise). A
// URL saved between the read and the claim sends nothing (409, no cooldown).
func (s *abtAlertRuleService) SendTestCard(
	ctx context.Context, ruleID string,
) (domain.ABTAlertTestCardResponse, error) {
	c, err := s.whoIsAsking(ctx)
	if err != nil {
		return domain.ABTAlertTestCardResponse{}, err
	}
	actor := c.email
	if err := validateUUIDs("ruleId", []string{ruleID}); err != nil {
		return domain.ABTAlertTestCardResponse{}, err
	}
	// The card's ABT name and the URL it goes to come from one read, so a
	// change made meanwhile cannot send the old ABT's name to the new URL.
	webhook, err := s.repo.Webhook(ctx, ruleID)
	if err != nil {
		return domain.ABTAlertTestCardResponse{}, err
	}
	if webhook.Space == nil {
		return domain.ABTAlertTestCardResponse{}, &apierror.NotFoundError{Msg: "no such ABT case alert space"}
	}
	r := *webhook.Space
	if !c.managesEverySpace() {
		teams, err := s.teamsFor(ctx, c)
		if err != nil {
			return domain.ABTAlertTestCardResponse{}, err
		}
		if !c.mayManage(r.TeamKey, r.NoABT, teams) {
			return domain.ABTAlertTestCardResponse{}, errABTNotYourSpace
		}
	}
	if webhook.URL == "" {
		return domain.ABTAlertTestCardResponse{}, &apierror.ConflictError{Msg: "this space has no webhook URL saved to test"}
	}
	now := s.now().UTC().Truncate(time.Second)
	if r.LastTestAt != nil && now.Sub(*r.LastTestAt) < caseAlertTestCooldown {
		return domain.ABTAlertTestCardResponse{}, caseAlertCooldownError(now, *r.LastTestAt)
	}
	// The wait is per URL too (its hash, never the URL): several spaces with
	// one URL, or a space removed and added again, share it.
	urlHash := sha256.Sum256([]byte(webhook.URL))
	claim, err := s.repo.ClaimTest(ctx, actor, r.ID, webhook.SetAt, urlHash[:], now, now.Add(-caseAlertTestCooldown))
	if err != nil {
		return domain.ABTAlertTestCardResponse{}, err
	}
	switch claim {
	case repository.ABTTestClaimed:
	case repository.ABTTestWebhookChanged:
		// Nothing sent and no cooldown started: the card would have gone to
		// the URL just replaced.
		return domain.ABTAlertTestCardResponse{}, &apierror.ConflictError{
			Msg: "the webhook URL changed while the test was starting, so no card was sent; try again"}
	case repository.ABTTestNoSpace:
		return domain.ABTAlertTestCardResponse{}, &apierror.NotFoundError{Msg: "no such ABT case alert space"}
	default:
		return domain.ABTAlertTestCardResponse{},
			&apierror.TooManyRequestsError{Msg: "a test card was sent less than two minutes ago"}
	}
	text := fmt.Sprintf("Test card for the ABT case alerts of %s, sent from CSM Portal by %s. No action needed.",
		spaceName(r), actor)
	status := caseAlertTestDelivered
	if perr := s.poster.Post(ctx, webhook.URL, text); perr != nil {
		status = caseAlertTestFailed
		// perr never carries the URL (httpChatPoster).
		slog.WarnContext(ctx, "abt alert spaces: test card not delivered", "ruleId", r.ID, "reason", perr.Error())
	}
	recorded, err := s.repo.RecordTest(ctx, actor, r.ID, webhook.SetAt, status, now)
	if err != nil {
		return domain.ABTAlertTestCardResponse{}, err
	}
	if !recorded {
		// The card went to a URL that has since been replaced (or the space
		// removed), or a later test has claimed the space: this result says
		// nothing about the saved URL's latest test. The claim keeps its
		// time, so the two-minute wait still applies.
		slog.InfoContext(ctx, "abt alert spaces: test result not recorded, the space changed while sending",
			"ruleId", r.ID, "status", status)
		return domain.ABTAlertTestCardResponse{}, &apierror.ConflictError{Msg: "the webhook URL changed, or another " +
			"test was sent, while this test card was sending, so its result was not saved"}
	}
	slog.InfoContext(ctx, "abt alert spaces: test card sent", "ruleId", r.ID, "status", status)
	return domain.ABTAlertTestCardResponse{LastTestStatus: status, LastTestAt: now}, nil
}

// Runtime implements ABTAlertRuleService for csm-notification-service. An
// every-ABT space is expanded at read time, so a new ABT is included; a no-ABT
// space has no teams and is matched by csm-notification-service on cases with
// no ABT.
func (s *abtAlertRuleService) Runtime(ctx context.Context) (domain.ABTAlertRuntime, error) {
	if err := RequireInternalCaller(ctx, s.access,
		"the ABT case alert spaces are only for internal services"); err != nil {
		return domain.ABTAlertRuntime{}, err
	}
	id := auth.IdentityFromContext(ctx)
	if id.UserEmail != "" {
		return domain.ABTAlertRuntime{}, &apierror.ForbiddenError{Msg: "the ABT case alert spaces with their " +
			"webhook URLs are read by csm-notification-service, not by a person"}
	}
	// Unlike Case Alerts' runtime read, an empty list lets nobody in: these
	// are every space's webhook URLs, so a deployment that never named its
	// reader must not hand them to any internal client.
	if id.ClientID == "" || !s.runtimes[id.ClientID] {
		return domain.ABTAlertRuntime{}, &apierror.ForbiddenError{
			Msg: "this client may not read the ABT case alert spaces (CASE_ALERTS_RUNTIME_CLIENT_IDS must name it)"}
	}
	snap, err := s.repo.RuntimeSnapshot(ctx)
	if err != nil {
		return domain.ABTAlertRuntime{}, err
	}
	teams := newABTTeams(snap.Teams)
	every := []string{}
	for _, t := range teams.list {
		every = append(every, t.Name)
	}
	out := domain.ABTAlertRuntime{Rules: []domain.ABTAlertRuntimeRule{}}
	// A space whose team is no longer a CRE ABT stays in the list for a
	// manager to fix, but gets no cards.
	var notABT []string
	for _, r := range snap.Rules {
		url := snap.Webhooks[r.ID]
		names := []string{r.TeamName}
		switch {
		case r.NoABT:
			names = []string{}
		case r.TeamKey == "":
			names = every
		default:
			if _, ok := teams.byKey[r.TeamKey]; !ok {
				notABT = append(notABT, r.ID)
				continue
			}
		}
		if url == "" {
			slog.WarnContext(ctx, "abt alert spaces: space left out of the runtime read: no webhook URL stored",
				"ruleId", r.ID)
			continue
		}
		// An every-ABT space with no ABT to expand to gets nothing; a no-ABT
		// space has no teams by design.
		if len(names) == 0 && !r.NoABT {
			continue
		}
		out.Rules = append(out.Rules, domain.ABTAlertRuntimeRule{
			ID: r.ID, Name: spaceName(r), Teams: names, NoABT: r.NoABT, Options: optionViews(r.Options), WebhookURL: url,
		})
	}
	if len(notABT) > 0 {
		slog.WarnContext(ctx, "abt alert spaces: spaces left out of the runtime read: their team is no longer a CRE ABT",
			"ruleIds", notABT)
	}
	return out, nil
}

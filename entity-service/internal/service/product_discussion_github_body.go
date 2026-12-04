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
	"slices"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The GitHub issue body and labels of a case's product discussion. Moved (copied; the
// portal backend keeps its own until its flag-off path is removed) from
// apps/csm-portal/backend/internal/handler/case_github_issue.go. Two label
// changes: Patch adds Type/Patch only (the extra "patch" label is gone) and
// onboarding adds Affected/Onboarding, the label names the product teams use.
const (
	regressionLabel          = "regression"
	originLabel              = "Origin/CS"
	patchIssueTypeLabel      = "Type/Patch"
	discussionIssueTypeLabel = "Type/Discussion"
	incidentIssueTypeLabel   = "Type/Incident"
	hotfixLabel              = "Require/Hotfix"
	migrationLabel           = "Affected/Migration"
	onboardingLabel          = "Affected/Onboarding"

	featureIssueTypeLabel = "Type/Feature"

	priorityImmediateLabel = "Priority/Immediate(P0)"
	priorityHighLabel      = "Priority/High(P1)"
	priorityMediumLabel    = "Priority/Medium(P2)"
	priorityLowLabel       = "Priority/Low(P3)"
)

// issueInfoBlankValue stands in for a footer value that is not known: the word the
// earlier Git issues carry there, so the block reads the same as theirs.
const issueInfoBlankValue = "undefined"

// productDiscussionFooterContext is what the issue body's info block needs beyond the
// request itself. A field left "" is written as "undefined", never dropped.
type productDiscussionFooterContext struct {
	// Product is "<abbreviation>-<version>" of the case's deployed product,
	// else its display name, else the catalogue name; the builder falls back to
	// the repository mapping's label when it is empty.
	Product    string
	Number     string
	InternalID string
	// Team is the ABT team: the account's CRE team, else the case's assigned team.
	Team string
	// OpenedBy is the engineer filing the issue (the caller's email).
	OpenedBy string
}

// buildProductDiscussionBody is the caller's own description, then the optional
// sections the engineer filled in, in productDiscussionSections' order
// (Reproducing Steps, Business Use Case, Priority Justification, the Hotfix
// Required line with its Hotfix Reason, Related Internal Issue(s), Related Git
// Issue(s)), then the info block as the footer: always the same
// seven lines (Product, Update level, WSO2 case id, Case number, Public Git
// Issue, ABT Team, Opened by), in this order and spelling, as the issues filed
// before the portal moved to the engineering service carry it. A value that is
// not known is written as "undefined", never dropped, so the block keeps one shape
// whatever the engineer filled in and whatever the case holds. The block goes
// last so the issue opens with what the engineer wrote, and so the Git
// Internals dashboard, which reads the last "ABT Team"/"Opened by" line of a
// body as the automated footer, is not overridden by a line quoted inside the
// description. Workflows in the product repositories parse these lines, so
// their spelling and order must not change. The request is scoped to its issue
// type first (see scopedProductRequest).
func buildProductDiscussionBody(req domain.CreateProductWorkItemRequest, productLabel string, caseCtx productDiscussionFooterContext) string {
	req = scopedProductRequest(req)
	var info strings.Builder
	line := func(label, value string) {
		// Fields rather than TrimSpace: the block is parsed line by line downstream, so a
		// value holding a newline must not start a line of its own.
		if value = strings.Join(strings.Fields(value), " "); value == "" {
			value = issueInfoBlankValue
		}
		if info.Len() > 0 {
			info.WriteString("\n")
		}
		info.WriteString(label + " : " + value)
	}
	// The deployed product's own label carries the version; the repository
	// mapping's label (e.g. "product/is") is a GitHub label, not a product name,
	// and is only the last resort when the case has no product label at all.
	product := caseCtx.Product
	if product == "" {
		product = productLabel
	}
	line("Product", product)
	line("Update level", req.UpdateLevel)
	line("WSO2 case id", caseCtx.InternalID)
	line("Case number", caseCtx.Number)
	line("Public Git Issue", req.PublicIssueURL)
	line("ABT Team", caseCtx.Team)
	line("Opened by", caseCtx.OpenedBy)

	sections := append([]string{strings.TrimSpace(req.Description)}, productDiscussionSections(req)...)
	sections = append(sections, info.String())
	return joinProductDiscussionSections(sections)
}

// scopedProductRequest is the request with the fields of the other issue type
// cleared, so they reach neither the body nor the labels: a Feature Request
// carries no priority, justification, reproducing steps, hotfix, regression or
// related internal issues, and a Discussion no business use case or related
// Git issues. Any other type (Type/Patch, or none) is left as sent.
func scopedProductRequest(req domain.CreateProductWorkItemRequest) domain.CreateProductWorkItemRequest {
	switch strings.TrimSpace(req.IssueTypeLabel) {
	case featureIssueTypeLabel:
		req.PriorityLevel = ""
		req.PriorityJustification = ""
		req.ReproducingSteps = ""
		req.HotFixRequired = false
		req.HotFixReason = ""
		req.Regression = false
		req.RelatedInternalIssues = ""
	case discussionIssueTypeLabel:
		req.BusinessUseCase = ""
		req.RelatedGitIssues = ""
	}
	return req
}

// productPriorityJustification is the request's justification when its priority
// is P0, P1 or P2, "" otherwise, collapsed to one line.
func productPriorityJustification(req domain.CreateProductWorkItemRequest) string {
	switch githubPriorityLabel(req.PriorityLevel) {
	case priorityImmediateLabel, priorityHighLabel, priorityMediumLabel:
		return strings.Join(strings.Fields(req.PriorityJustification), " ")
	}
	return ""
}

// productHotFixReason is the hotfix reason when a hotfix is required, "" otherwise.
func productHotFixReason(req domain.CreateProductWorkItemRequest) string {
	if !req.HotFixRequired {
		return ""
	}
	return strings.TrimSpace(req.HotFixReason)
}

// productDiscussionSections are the optional sections the engineer filled in, in
// body order. A section left empty is not in the list.
func productDiscussionSections(req domain.CreateProductWorkItemRequest) []string {
	var sections []string
	labelled := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			sections = append(sections, label+" :\n"+value)
		}
	}
	labelled("Reproducing Steps", req.ReproducingSteps)
	labelled("Business Use Case", req.BusinessUseCase)
	if j := productPriorityJustification(req); j != "" {
		sections = append(sections, "Priority Justification : "+j)
	}
	if req.HotFixRequired {
		hotfix := "Hotfix Required : Yes"
		if r := productHotFixReason(req); r != "" {
			hotfix += "\nHotfix Reason : " + r
		}
		sections = append(sections, hotfix)
	}
	labelled("Related Internal Issue(s)", req.RelatedInternalIssues)
	labelled("Related Git Issue(s)", req.RelatedGitIssues)
	return sections
}

func joinProductDiscussionSections(sections []string) string {
	return strings.TrimSpace(strings.Join(slices.DeleteFunc(sections, func(s string) bool { return s == "" }), "\n\n"))
}

// footerLine renders one info block line the way buildProductDiscussionBody does, so
// the adoption search matches exactly what a create wrote.
func footerLine(label, value string) string {
	if value = strings.Join(strings.Fields(value), " "); value == "" {
		value = issueInfoBlankValue
	}
	return label + " : " + value
}

// githubPriorityLabel maps the dialog's priority onto the GitHub label names
// of the Internal Issue Handling Policy (P0 to P3). Bare Priority/Immediate
// (etc.) is rewritten to the (Pn) form; anything else is left as written
// (trimmed).
func githubPriorityLabel(level string) string {
	switch strings.TrimSpace(level) {
	case "Priority/Immediate", priorityImmediateLabel:
		return priorityImmediateLabel
	case "Priority/High", priorityHighLabel:
		return priorityHighLabel
	case "Priority/Medium", priorityMediumLabel:
		return priorityMediumLabel
	case "Priority/Low", priorityLowLabel:
		return priorityLowLabel
	default:
		return strings.TrimSpace(level)
	}
}

// buildProductDiscussionLabels applies the sheet's rules. Origin/CS and the product
// label always go on. Patch adds Type/Patch only. Discussion adds
// Type/Incident and the (P0)-(P3) priority label. Feature adds Type/Feature
// only, no priority label. The switches add Require/Hotfix,
// regression, and Affected/Migration. An in-progress project adds
// Affected/Onboarding.
func buildProductDiscussionLabels(productLabel string, req domain.CreateProductWorkItemRequest) []string {
	req = scopedProductRequest(req)
	var labels []string
	seen := make(map[string]bool)
	add := func(l string) {
		l = strings.TrimSpace(l)
		if l == "" || seen[strings.ToLower(l)] {
			return
		}
		seen[strings.ToLower(l)] = true
		labels = append(labels, l)
	}
	add(originLabel)
	add(productLabel)
	switch strings.TrimSpace(req.IssueTypeLabel) {
	case patchIssueTypeLabel:
		add(patchIssueTypeLabel)
	case featureIssueTypeLabel:
		add(featureIssueTypeLabel)
	case discussionIssueTypeLabel:
		add(incidentIssueTypeLabel)
		add(githubPriorityLabel(req.PriorityLevel))
	}
	if req.HotFixRequired {
		add(hotfixLabel)
	}
	if req.Regression {
		add(regressionLabel)
	}
	if strings.EqualFold(strings.TrimSpace(req.Reason), "migration") {
		add(migrationLabel)
	}
	if req.OnboardingInProgress {
		add(onboardingLabel)
	}
	return labels
}

// productDiscussionPriority maps a priority label to the stored priority. The
// number in a "(Pn)" form wins over the name (Critical(P0), High(P1) and
// High(P2) are P0, P1 and P2). Without a number: Priority/Immediate* -> P0,
// Priority/Critical* and Priority/Highest* -> P1, Priority/High* -> P2,
// Priority/Medium* and Priority/Normal* -> P3, Priority/Low* -> P3. An unknown
// label is recorded as sent (trimmed), and starts no clock; an empty one is "".
func productDiscussionPriority(level string) string {
	trimmed := strings.TrimSpace(level)
	l := strings.ToLower(strings.ReplaceAll(trimmed, " ", ""))
	switch {
	case strings.Contains(l, "(p0)"):
		return "P0"
	case strings.Contains(l, "(p1)"):
		return "P1"
	case strings.Contains(l, "(p2)"):
		return "P2"
	case strings.Contains(l, "(p3)"):
		return "P3"
	case strings.HasPrefix(l, "priority/immediate"):
		return "P0"
	case strings.HasPrefix(l, "priority/critical"), strings.HasPrefix(l, "priority/highest"):
		return "P1"
	case strings.HasPrefix(l, "priority/high"):
		return "P2"
	case strings.HasPrefix(l, "priority/medium"), strings.HasPrefix(l, "priority/normal"), strings.HasPrefix(l, "priority/low"):
		return "P3"
	}
	return trimmed
}

// ProductDiscussionFooterInfo is what the footer block of an issue body says about
// the issue, as buildProductDiscussionBody writes it. A field is "" when the footer
// has no such line or its value is "undefined".
type ProductDiscussionFooterInfo struct {
	// CaseID and CaseNumber are the "WSO2 case id" and "Case number" lines: the
	// case the issue was raised from (backfill matches issues to cases by them).
	CaseID         string
	CaseNumber     string
	OpenedBy       string
	ABTTeam        string
	PublicIssueURL string
}

// ParseProductDiscussionFooter reads the "Label : value" footer lines of an issue
// body. Each label is taken from its LAST occurrence (the footer is at the end,
// and an earlier line may be the reporter's own text), so a last "undefined"
// means none even when an earlier line had a value. A line is split at its first
// " : ", so a value may contain one; CRLF bodies are handled. Other labels are
// ignored. It never fails: a body with no footer gives the zero value.
func ParseProductDiscussionFooter(body string) ProductDiscussionFooterInfo {
	var info ProductDiscussionFooterInfo
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimRight(raw, "\r")
		label, value, ok := strings.Cut(line, " : ")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.EqualFold(value, issueInfoBlankValue) {
			value = ""
		}
		switch strings.ToLower(strings.TrimSpace(label)) {
		case "wso2 case id":
			info.CaseID = value
		case "case number":
			info.CaseNumber = value
		case "opened by":
			info.OpenedBy = value
		case "abt team":
			info.ABTTeam = value
		case "public git issue":
			info.PublicIssueURL = value
		}
	}
	return info
}

// ParseProductDiscussionInfo reads the seven info block lines buildProductDiscussionBody
// writes (Product, Update level, WSO2 case id, Case number, Public Git Issue, ABT
// Team, Opened by) out of an issue body, for the portal's Overview. Labels are
// matched exactly (case-sensitive) after trimming the whitespace around them; a
// line is split at its first " : " (as ParseProductDiscussionFooter does, so prose such
// as "Product: x" is not a footer line), so a value may contain a colon (a URL). Each label
// takes its LAST occurrence (the footer is at the end; an earlier line may be
// the reporter's own text), and a last value that is empty or "undefined" is
// nil. It returns nil when the body has no such line at all. It is separate from
// ParseProductDiscussionFooter, which backfill and the manual link depend on and which
// matches labels case-insensitively.
func ParseProductDiscussionInfo(body string) *domain.ProductDiscussionInfo {
	var info domain.ProductDiscussionInfo
	found := false
	for _, raw := range strings.Split(body, "\n") {
		label, value, ok := strings.Cut(strings.TrimRight(raw, "\r"), " : ")
		if !ok {
			continue
		}
		var dst **string
		switch strings.TrimSpace(label) {
		case "Product":
			dst = &info.Product
		case "Update level":
			dst = &info.UpdateLevel
		case "WSO2 case id":
			dst = &info.WSO2CaseID
		case "Case number":
			dst = &info.CaseNumber
		case "Public Git Issue":
			dst = &info.PublicGitIssue
		case "ABT Team":
			dst = &info.ABTTeam
		case "Opened by":
			dst = &info.OpenedBy
		default:
			continue
		}
		found = true
		if value = strings.TrimSpace(value); value == "" || value == issueInfoBlankValue {
			*dst = nil
			continue
		}
		v := value
		*dst = &v
	}
	if !found {
		return nil
	}
	return &info
}

// issuePriorityFromLabels is the product discussion priority (P0/P1/P2/P3) named by an
// issue's Priority/... label, "" when there is none. An unrecognised
// priority label is kept as written, as productDiscussionPriority does.
func issuePriorityFromLabels(labels []string) string {
	for _, l := range labels {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(l)), "priority/") {
			return productDiscussionPriority(l)
		}
	}
	return ""
}

// issueCategoryFromLabels is the issue's Type/... label ("Type/Discussion"), the
// category the create path stores; "" when it has none.
func issueCategoryFromLabels(labels []string) string {
	for _, l := range labels {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(l)), "type/") {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

// isPatchIssue reports whether the labels mark a patch issue, which is not
// tracked (patches have no work item yet): Type/Patch or the legacy "patch".
func isPatchIssue(labels []string) bool {
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if strings.EqualFold(l, patchIssueTypeLabel) || strings.EqualFold(l, "patch") {
			return true
		}
	}
	return false
}

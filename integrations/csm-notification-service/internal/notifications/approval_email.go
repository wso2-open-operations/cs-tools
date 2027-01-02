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

package notifications

import (
	"strconv"
	"strings"
)

// ApprovalEmailData fills the approval request email (sent to approvers) and
// the decision email (sent to the requester).
type ApprovalEmailData struct {
	// TypeLabel is what is being approved, e.g. "Banner" or "Announcement".
	TypeLabel string
	Title     string
	// Note is an optional row.
	Note string
	// Audience is, for an announcement, who it will be sent to (the criteria
	// chosen and how many projects they resolve to). Optional.
	Audience string
	// Projects are, for an announcement sent to specific projects, the ones
	// chosen, each linked; ProjectsMore counts any beyond those named.
	Projects     []ApprovalProjectLink
	ProjectsMore int
	// Requester is who asked, on the approvers' email.
	Requester string
	// GreetingNames are the first names the approval request email greets, in the
	// order of its To list. Empty, or any name missing, gives a general greeting.
	GreetingNames []string
	// Message is the requester's note to the approvers: HTML, sanitised here.
	Message string
	// Creator is who created the banner or wrote the announcement (a name or an
	// email), shown as a row and copied on the email. Optional.
	Creator string
	// Decision ("approved"/"rejected") and DecidedBy fill the requester's email.
	Decision  string
	DecidedBy string
	Link      string
	// UpdateText, when set, is the follow-up an announcement update asks to post
	// to every case the announcement created (plain text).
	UpdateText string
	// SampleLink, when set, is an announcement's sample (its dry-run case).
	SampleLink string
	// PortalLinks, when set, are the portals a banner will appear on once it is
	// published, each linking to that portal's start page.
	PortalLinks []ApprovalPortalLink
	// IntendedFor, when non-empty, shows an "Expected sent to" row — see
	// RenderCommentAddedEmail's own doc comment for the convention.
	IntendedFor string
}

// ApprovalProjectLink is one project, by key, linked to its page in the portal.
type ApprovalProjectLink struct {
	Key string
	URL string
}

// ApprovalPortalLink is one portal's start page, labelled for the email.
type ApprovalPortalLink struct {
	Label string
	URL   string
}

func RenderApprovalRequestedEmail(d ApprovalEmailData) string {
	kind := strings.ToLower(d.TypeLabel)
	return renderApproval(approvalRequestedTemplate, d, approvalWording{
		Headline:    d.TypeLabel + " sent for your approval",
		Lead:        article(kind) + " " + kind + " has been sent for your approval by " + firstNonEmpty(d.Requester, "a colleague") + ". Please review it and approve or reject it in the CSM portal so it can go ahead.",
		ButtonLabel: "Review",
	})
}

func RenderApprovalDecidedEmail(d ApprovalEmailData) string {
	kind := strings.ToLower(d.TypeLabel)
	who := firstNonEmpty(d.DecidedBy, "An approver")
	w := approvalWording{ButtonLabel: "View"}
	if strings.EqualFold(strings.TrimSpace(d.Decision), "rejected") {
		w.Headline = "Changes were requested on your " + kind
		w.Lead = "Your " + kind + " has been reviewed by " + who + ", who asked for a few changes before it can go ahead."
		w.NextSteps = "Please read the note below and make the changes, then send it for approval again."
		if strings.TrimSpace(d.Note) == "" {
			w.NextSteps = "Please make the changes that were asked for, then send it for approval again."
		}
		if kind == "announcement" {
			w.NextSteps += " It is back in Drafted, so you can edit it."
		}
		if kind == "announcement update" {
			w.NextSteps = "Please read the note below, then write a new follow-up on the announcement."
		}
	} else {
		w.Headline = "Your " + kind + " was approved"
		w.Lead = "Good news! Your " + kind + " has been approved by " + who + "."
		switch kind {
		case "announcement":
			w.NextSteps = "It is ready to go. Anyone who can create announcements can now publish or schedule it."
		case "announcement update":
			w.NextSteps = "Anyone who can create announcements can now post it from the announcement, and it goes to every case the announcement created."
		case "banner":
			w.NextSteps = "You can now publish it from the Banners page."
		default:
			w.NextSteps = "You can now go ahead."
		}
	}
	return renderApproval(approvalDecidedTemplate, d, w)
}

// approvalWording is the sentences around an approval email's details box,
// worked out per email and escaped with the rest.
type approvalWording struct {
	Headline, Lead, NextSteps, ButtonLabel string
}

// article is "An" before a vowel sound, else "A".
func article(word string) string {
	if word != "" && strings.ContainsRune("aeiou", rune(word[0])) {
		return "An"
	}
	return "A"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func renderApproval(tmpl string, d ApprovalEmailData, w approvalWording) string {
	tmpl = applyOptionalBlock(tmpl, "INTENDED_FOR", d.IntendedFor)
	tmpl = applyOptionalBlock(tmpl, "NOTE", d.Note)
	message := approvalMessageHTML(d.Message)
	tmpl = applyOptionalBlock(tmpl, "MESSAGE", message)
	tmpl = applyOptionalBlock(tmpl, "CREATED_BY", d.Creator)
	tmpl = applyOptionalBlock(tmpl, "UPDATE_TEXT", d.UpdateText)
	tmpl = applyOptionalBlock(tmpl, "AUDIENCE", d.Audience)
	projects := approvalProjectsHTML(d.Projects, d.ProjectsMore)
	tmpl = applyOptionalBlock(tmpl, "PROJECTS", projects)
	tmpl = applyOptionalBlock(tmpl, "NEXT_STEPS", w.NextSteps)
	tmpl = applyOptionalBlock(tmpl, "SAMPLE", d.SampleLink)
	portalLinks := approvalPortalLinksHTML(d.PortalLinks)
	tmpl = applyOptionalBlock(tmpl, "PORTAL_LINKS", portalLinks)
	return strings.NewReplacer(
		"<!-- [INTENDED_FOR] -->", escapeHTML(d.IntendedFor),
		"<!-- [GREETING] -->", escapeHTML(approvalGreeting(d.GreetingNames)),
		"<!-- [MESSAGE_FROM] -->", escapeHTML(firstNonEmpty(d.Requester, "The requester")+" wrote:"),
		"<!-- [MESSAGE] -->", message,
		"<!-- [HEADLINE] -->", escapeHTML(w.Headline),
		"<!-- [LEAD] -->", escapeHTML(w.Lead),
		"<!-- [NEXT_STEPS] -->", escapeHTML(w.NextSteps),
		"<!-- [BUTTON_LABEL] -->", escapeHTML(w.ButtonLabel),
		"<!-- [TYPE_LABEL] -->", escapeHTML(d.TypeLabel),
		"<!-- [TITLE] -->", escapeHTML(d.Title),
		"<!-- [NOTE] -->", escapeHTML(d.Note),
		"<!-- [REQUESTER] -->", escapeHTML(d.Requester),
		"<!-- [CREATED_BY] -->", escapeHTML(d.Creator),
		"<!-- [UPDATE_TEXT] -->", escapeHTML(d.UpdateText),
		"<!-- [AUDIENCE] -->", escapeHTML(d.Audience),
		"<!-- [PROJECTS] -->", projects,
		"<!-- [DECISION] -->", escapeHTML(decisionLabel(d.Decision)),
		"<!-- [DECIDED_BY] -->", escapeHTML(d.DecidedBy),
		"<!-- [LINK] -->", escapeHTML(d.Link),
		"<!-- [SAMPLE_LINK] -->", escapeHTML(d.SampleLink),
		"<!-- [PORTAL_LINKS] -->", portalLinks,
	).Replace(tmpl)
}

// decisionLabel is the decision as a reader sees it.
func decisionLabel(decision string) string {
	switch strings.ToLower(strings.TrimSpace(decision)) {
	case "approved":
		return "Approved"
	case "rejected":
		return "Changes requested"
	}
	return decision
}

// approvalPortalLinksHTML is one sentence naming the portals a banner will
// appear on once published, each linked to that portal. Labels and URLs are
// escaped here, so the result is inserted as is.
func approvalPortalLinksHTML(links []ApprovalPortalLink) string {
	var parts []string
	for _, l := range links {
		if strings.TrimSpace(l.URL) == "" {
			continue
		}
		parts = append(parts, `the <a href="`+escapeHTML(l.URL)+`" target="_blank" style="color:#1B2A49;font-weight:700;">`+escapeHTML(l.Label)+`</a>`)
	}
	if len(parts) == 0 {
		return ""
	}
	return `<p style="margin:0 0 16px;font-family:Helvetica,Arial,sans-serif;font-size:14px;line-height:22px;color:#344054;">Once it is published, this banner will appear on ` +
		strings.Join(parts, " and ") + `.</p>`
}

// approvalProjectsHTML is the chosen projects' keys, each a link to the
// project, with how many more there are. Keys and URLs are escaped here, so the
// result is inserted as is. A project with no URL is shown as plain text.
func approvalProjectsHTML(projects []ApprovalProjectLink, more int) string {
	var parts []string
	for _, p := range projects {
		key := strings.TrimSpace(p.Key)
		if key == "" {
			continue
		}
		if strings.TrimSpace(p.URL) == "" {
			parts = append(parts, escapeHTML(key))
			continue
		}
		parts = append(parts, `<a href="`+escapeHTML(p.URL)+`" target="_blank" style="color:#1B2A49;font-weight:700;">`+escapeHTML(key)+`</a>`)
	}
	if len(parts) == 0 {
		return ""
	}
	out := strings.Join(parts, ", ")
	if more > 0 {
		out += " and " + strconv.Itoa(more) + " more"
	}
	return out
}

// maxGreetedApprovers is how many approvers an email greets by name; past it the
// greeting is "Hi all," rather than a line of names.
const maxGreetedApprovers = 6

// approvalGreeting is "Hi <name>/<name>," for the approvers' first names, or a
// general greeting when there are none, any is missing, or there are many.
func approvalGreeting(names []string) string {
	if len(names) == 0 {
		return "Hi,"
	}
	if len(names) > maxGreetedApprovers {
		return "Hi all,"
	}
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			if len(names) == 1 {
				return "Hi,"
			}
			return "Hi all,"
		}
	}
	return "Hi " + strings.Join(names, "/") + ","
}

// approvalMessageHTML is the requester's note made safe for the email: the
// comment editor's allow-list, with no images (an email has no room for a note's
// pictures), so nothing but formatted text and links gets through.
func approvalMessageHTML(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	out, _ := sanitizeRichText(raw, &inlineImageBudget{count: maxInlineImagesPerComment})
	return out
}

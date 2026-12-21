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

import "strings"

// ApprovalEmailData fills the approval request email (sent to approvers) and
// the decision email (sent to the requester).
type ApprovalEmailData struct {
	// TypeLabel is what is being approved, e.g. "Banner" or "Announcement".
	TypeLabel string
	Title     string
	// Summary and Note are optional rows.
	Summary string
	Note    string
	// Requester is who asked, on the approvers' email.
	Requester string
	// Decision ("approved"/"rejected") and DecidedBy fill the requester's email.
	Decision  string
	DecidedBy string
	Link      string
	// SampleLink, when set, is an announcement's sample (its dry-run case).
	SampleLink string
	// PortalLinks, when set, are the portals a banner shows on, each linking to
	// that portal's start page where the banner can be seen.
	PortalLinks []ApprovalPortalLink
	// IntendedFor, when non-empty, shows an "Expected sent to" row — see
	// RenderCommentAddedEmail's own doc comment for the convention.
	IntendedFor string
}

// RenderApprovalRequestedEmail fills in the email approvers get when something
// is put up for approval. Every value is escaped.
// ApprovalPortalLink is one portal's start page, labelled for the email.
type ApprovalPortalLink struct {
	Label string
	URL   string
}

func RenderApprovalRequestedEmail(d ApprovalEmailData) string {
	return renderApproval(approvalRequestedTemplate, d)
}

// RenderApprovalDecidedEmail fills in the email the requester gets once an
// approver has decided. Every value is escaped.
func RenderApprovalDecidedEmail(d ApprovalEmailData) string {
	return renderApproval(approvalDecidedTemplate, d)
}

func renderApproval(tmpl string, d ApprovalEmailData) string {
	tmpl = applyOptionalBlock(tmpl, "INTENDED_FOR", d.IntendedFor)
	tmpl = applyOptionalBlock(tmpl, "SUMMARY", d.Summary)
	tmpl = applyOptionalBlock(tmpl, "NOTE", d.Note)
	tmpl = applyOptionalBlock(tmpl, "SAMPLE", d.SampleLink)
	portalLinks := approvalPortalLinksHTML(d.PortalLinks)
	tmpl = applyOptionalBlock(tmpl, "PORTAL_LINKS", portalLinks)
	return strings.NewReplacer(
		"<!-- [INTENDED_FOR] -->", escapeHTML(d.IntendedFor),
		"<!-- [TYPE_LABEL] -->", escapeHTML(d.TypeLabel),
		"<!-- [TITLE] -->", escapeHTML(d.Title),
		"<!-- [SUMMARY] -->", escapeHTML(d.Summary),
		"<!-- [NOTE] -->", escapeHTML(d.Note),
		"<!-- [REQUESTER] -->", escapeHTML(d.Requester),
		"<!-- [DECISION] -->", escapeHTML(d.Decision),
		"<!-- [DECIDED_BY] -->", escapeHTML(d.DecidedBy),
		"<!-- [LINK] -->", escapeHTML(d.Link),
		"<!-- [SAMPLE_LINK] -->", escapeHTML(d.SampleLink),
		"<!-- [PORTAL_LINKS] -->", portalLinks,
	).Replace(tmpl)
}

// approvalPortalLinksHTML is one "View the banner in the <portal>" line per
// portal. Labels and URLs are escaped here, so the result is inserted as is.
func approvalPortalLinksHTML(links []ApprovalPortalLink) string {
	var b strings.Builder
	for _, l := range links {
		if strings.TrimSpace(l.URL) == "" {
			continue
		}
		b.WriteString(`<p style="margin:12px 0 0; font-size:13px; line-height:20px;"><a href="` + escapeHTML(l.URL) +
			`" target="_blank" style="color:rgb(71,96,146); font-weight:700; text-decoration:none;">View the banner in the ` +
			escapeHTML(l.Label) + `</a></p>`)
	}
	return b.String()
}

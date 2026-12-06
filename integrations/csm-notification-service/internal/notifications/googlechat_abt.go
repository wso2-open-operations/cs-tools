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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// SetABTAlertSpaces replaces the ABT case alert spaces with the full current
// set: each audience's webhook URLs, the first to try first. Only audiences
// under abtalerts.AudiencePrefix with a non-blank URL are kept; nil clears
// them.
func (c *GoogleChatClient) SetABTAlertSpaces(spaces map[string][]string) {
	kept := make(map[string][]string, len(spaces))
	for audience, urls := range spaces {
		audience = strings.TrimSpace(audience)
		if !strings.HasPrefix(audience, abtalerts.AudiencePrefix) {
			continue
		}
		for _, webhook := range urls {
			if strings.TrimSpace(webhook) != "" {
				kept[audience] = append(kept[audience], webhook)
			}
		}
	}
	c.mu.Lock()
	c.abtAlertSpaces = kept
	c.mu.Unlock()
}

// abtWebhooks returns an ABT space's webhook URLs, the first to try first.
func (c *GoogleChatClient) abtWebhooks(audience string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.abtAlertSpaces[strings.TrimSpace(audience)]
}

// abtHTTPClient posts ABT case alert cards and follows no redirect: the URL
// is typed by a person and only its first host is checked (abtalerts.NewSet),
// so a 3xx is returned as the space's answer, as entity-service's test card
// treats it.
var abtHTTPClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// ErrNoABTSpace is SendABTCaseAlert's answer for an audience with no webhook
// (its space was removed between the rules refresh's two steps): nothing was
// posted, and there is nothing to retry. Callers log it as skipped.
var ErrNoABTSpace = errors.New("no webhook for this abt space")

const (
	// abtRetryAfterDefault is the wait before retrying a 429 with no usable
	// Retry-After; abtRetryAfterCap the longest wait honoured.
	abtRetryAfterDefault = time.Second
	abtRetryAfterCap     = 5 * time.Second
	// abtRetryMinRequest is the time a retried post needs after its wait,
	// so a retry is not started only to hit the deadline.
	abtRetryMinRequest = 2 * time.Second
)

// abtRateLimitWait is how long to wait before retrying err once: only for a
// 429, Retry-After (or abtRetryAfterDefault) capped at abtRetryAfterCap, and
// only when ctx's deadline leaves room for the wait and a request.
func abtRateLimitWait(ctx context.Context, err error) (time.Duration, bool) {
	var apiErr *apierror.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		return 0, false
	}
	wait := apiErr.RetryAfter
	if wait <= 0 {
		wait = abtRetryAfterDefault
	}
	if wait > abtRetryAfterCap {
		return 0, false // longer than we can hold a post for; the card fails as rate limited
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait+abtRetryMinRequest {
		return 0, false
	}
	return wait, true
}

// sendToABTSpace posts msg through the space's first webhook, and through the
// next only when one rejects it for good (a revoked webhook of a space that
// has another): a timeout or 5xx is returned for the event to retry, since
// the card may have landed. A 429 is tried once more on the same webhook
// after its Retry-After (abtRateLimitWait), within ctx's deadline. Logs like
// sendCardToAudience, never a URL.
func (c *GoogleChatClient) sendToABTSpace(
	ctx context.Context, audience, number string, msg chatCardMessage,
) error {
	urls := c.abtWebhooks(audience)
	if len(urls) == 0 {
		return ErrNoABTSpace
	}
	var err error
	for i, webhook := range urls {
		err = c.postCardWith(ctx, abtHTTPClient, webhook, msg)
		if wait, ok := abtRateLimitWait(ctx, err); ok {
			// Rate limited: one more try on the same webhook after
			// Retry-After, only when the shared PostAll deadline leaves room.
			slog.WarnContext(ctx, "notifications: abt space rate limited the card, trying once more",
				"audience", audience, "number", number, "webhook", i+1, "retryAfter", wait)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
				err = c.postCardWith(ctx, abtHTTPClient, webhook, msg)
			}
		}
		if err == nil {
			slog.InfoContext(ctx, "notifications: google chat alert sent",
				"audience", audience, "number", number, "alertType", "abt-case-alert", "webhook", i+1)
			return nil
		}
		if !apierror.Permanent(err) || i == len(urls)-1 {
			break
		}
		slog.WarnContext(ctx, "notifications: abt space webhook rejected the card, trying the space's next webhook",
			"audience", audience, "number", number, "webhook", i+1, "err", apierror.StatusSummary(err))
	}
	// The caller logs the failure at error, with the space's name.
	slog.WarnContext(ctx, "notifications: google chat alert failed to send",
		"audience", audience, "number", number, "alertType", "abt-case-alert",
		"err", apierror.StatusSummary(err))
	return err
}

// ABTCaseAlert is one card for an ABT case alert rule's space. Heading and
// CaseNumber are required; an empty Team reads abtalerts.NoABTLabel, and any
// other empty field leaves its line out. Detail
// follows the heading ("was Awaiting Info"); with OldSeverityLabel set too,
// the severity line shows old → new.
type ABTCaseAlert struct {
	Heading          string
	HeadingColor     string
	Detail           string
	Team             string
	SeverityLabel    string
	SeverityColor    string
	OldSeverityLabel string
	OldSeverityColor string
	ProductName      string
	ProjectName      string
	CaseNumber       string
	WSO2CaseID       string
	CaseTitle        string
	CaseLink         string
}

// SendABTCaseAlert posts a to a rule audience, in SendCaseCreatedAlert's
// layout led by the heading. The team is shown because one space can mix
// several ABTs. No thread key, so each alert stands out as its own message.
func (c *GoogleChatClient) SendABTCaseAlert(ctx context.Context, audience string, a ABTCaseAlert) error {
	if a.CaseNumber == "" || a.Heading == "" {
		return fmt.Errorf("notifications: caseNumber and heading are required")
	}
	heading := caseAlertLine(`<b>%s</b>`, a.Heading)
	if a.HeadingColor != "" {
		heading = caseAlertLine(`<font color="%s"><b>%s</b></font>`, a.HeadingColor, a.Heading)
	}
	if a.Detail != "" {
		heading += caseAlertLine(` · %s`, a.Detail)
	}
	// Only a no-ABT rule takes a case with no team (abtalerts.Set.Match).
	team := a.Team
	if strings.TrimSpace(team) == "" {
		team = abtalerts.NoABTLabel
	}
	top := []string{heading, teamPart(team)}
	switch {
	case a.OldSeverityLabel != "" && a.SeverityLabel != "":
		top = append(top, caseAlertLine(`<font color="%s"><b>%s</b></font> → <font color="%s"><b>%s</b></font>`,
			a.OldSeverityColor, a.OldSeverityLabel, a.SeverityColor, a.SeverityLabel))
	case a.SeverityLabel != "":
		top = append(top, caseAlertLine(`<font color="%s"><b>%s</b></font>`, a.SeverityColor, a.SeverityLabel))
	}
	var about []string
	if a.ProductName != "" {
		about = append(about, caseAlertLine(`<b>%s</b>`, a.ProductName))
	}
	if a.ProjectName != "" {
		about = append(about, caseAlertLine(`%s`, a.ProjectName))
	}
	if len(about) > 0 {
		top = append(top, strings.Join(about, " · "))
	}
	// Only an absolute link: Google Chat draws a card holding a relative
	// "/cases/<id>" (CSM_PORTAL_WEB_BASE_URL unset) blank, and caseRefWidget
	// shows the bold reference without one.
	link := a.CaseLink
	if !isAbsoluteHTTPURL(link) {
		link = ""
	}
	ref := caseRefWidget(a.CaseNumber, a.WSO2CaseID, a.CaseTitle, link)
	msg := chatCardMessage{
		CardsV2: []chatCardWrapper{
			{
				CardID: "abt-case-alert",
				Card: chatCard{
					Sections: []chatCardSection{{Widgets: caseCardWidgets(top, ref)}},
				},
			},
		},
	}
	return c.sendToABTSpace(ctx, audience, a.CaseNumber, msg)
}

// ABTSLAAlert is the ABT card for an SLA tier: "<Clock> SLA at Risk" below
// 100%, "<Clock> SLA Violated" at 100% (the SLA card's colours), led by
// "Security Report · " for a security report. The SLA clock keeps no project,
// so the card shows the deployed product's display name and no project.
func ABTSLAAlert(
	clockType, tier string, securityReport bool,
	severity, team, product, caseNumber, wso2CaseID, caseTitle, caseLink string,
) ABTCaseAlert {
	heading := slaClockTypeLabel(clockType) + " SLA at Risk"
	if tier == "100" {
		heading = slaClockTypeLabel(clockType) + " SLA Violated"
	}
	if securityReport {
		heading = "Security Report · " + heading
	}
	a := ABTCaseAlert{
		Heading: heading, HeadingColor: slaBreachColor(tier), Detail: tier + "%",
		Team: team, ProductName: product, CaseNumber: caseNumber, WSO2CaseID: wso2CaseID,
		CaseTitle: truncateSLACardTitle(caseTitle), CaseLink: caseLink,
	}
	if severity != "" {
		a.SeverityLabel, a.SeverityColor = slaSeverityLabelAndColor(severity)
	}
	return a
}

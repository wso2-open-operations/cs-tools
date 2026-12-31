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

package sweep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/suspensionstate"
)

// Lean reads (ACP_LEAN_READS, only with ACP_SALES_ENTITY_READS=off).
//
// A run re-reads every listed project and then reads all its opportunities
// and invoices, although most projects have nothing to do. With lean reads
// the run lists the unpaid invoices and the links behind them once, and a
// project is read again only when it needs it (needsFullRead). A project that
// does need it goes through exactly the same reads and decisions as without
// lean reads, so nothing is ever sent, written or suspended from the listing
// or the snapshot. They only decide that there is nothing to do.
//
// So, with lean reads on:
//   - what is decided about a skipped project uses data from the start of the
//     run: a change made while the run is going is picked up by the next run;
//   - a read error that only a skipped project would have hit is not reported.

// maxLeanPages caps each of the two snapshot listings: 1,000 pages, each
// repeating one row of the one before, is about 49,000 rows. Reaching it makes
// the snapshot unusable.
const maxLeanPages = 1000

// leanRun is one run's snapshot and tally.
type leanRun struct {
	// unpaidProjects are the ids (lower case) of the projects with a link to
	// an opportunity that has an unpaid invoice.
	unpaidProjects map[string]bool
	invoices       int
	links          int
	read, notRead  int
}

// startLeanRun reads the snapshot. When it cannot be shown complete it logs
// one WARN and returns nil, and the run reads every project as without lean
// reads: a failure is never taken as "no invoices".
func startLeanRun(ctx context.Context, reader entityReader) *leanRun {
	lean, err := readUnpaidSnapshot(ctx, reader)
	if err != nil {
		slog.WarnContext(ctx, "acp: lean reads: the unpaid invoices could not be listed completely (is entity-service up to date?): this run reads every project in full", "err", err)
		return nil
	}
	return lean
}

// readUnpaidSnapshot lists every unpaid invoice, then every link whose
// opportunity has one. Only the links decide which projects are skipped; the
// invoices are counted and used to sanity check them. So a change between the
// two listings cannot hide a project that the links listing would have shown.
//
// A row with a null parent is left out: an invoice with no opportunity, and a
// link with no project, cannot be reached by the full path either, which goes
// from a listed project to its links (by project id), to their opportunities,
// to those opportunities' invoices (by opportunity id). A row without the
// parent field at all is not such a row and makes the listing unusable.
func readUnpaidSnapshot(ctx context.Context, reader entityReader) (*leanRun, error) {
	lean := &leanRun{unpaidProjects: map[string]bool{}}

	onOpportunity := 0
	var err error
	lean.invoices, err = listComplete("unpaid invoices", "invoices", "opportunity",
		func(page pagination) ([]byte, error) {
			body, err := json.Marshal(searchInvoicesRequest{Pagination: page, Unpaid: true})
			if err != nil {
				return nil, fmt.Errorf("build invoices request: %w", err)
			}
			return reader.SearchInvoices(ctx, body)
		},
		func(opportunityID string) {
			if opportunityID != "" {
				onOpportunity++
			}
		})
	if err != nil {
		return nil, err
	}

	lean.links, err = listComplete("links with an unpaid invoice", "links", "project",
		func(page pagination) ([]byte, error) {
			body, err := json.Marshal(searchProjectOpportunityLinksRequest{Pagination: page, HasUnpaidInvoice: true})
			if err != nil {
				return nil, fmt.Errorf("build links request: %w", err)
			}
			return reader.SearchProjectOpportunityLinks(ctx, body)
		},
		func(projectID string) {
			if projectID != "" {
				lean.unpaidProjects[strings.ToLower(projectID)] = true
			}
		})
	if err != nil {
		return nil, err
	}

	// Unpaid invoices on opportunities but not one link behind any of them is
	// far more likely a broken link listing than the truth.
	if onOpportunity > 0 && lean.links == 0 {
		return nil, fmt.Errorf("%d unpaid invoices have an opportunity but no link was listed", onOpportunity)
	}
	return lean, nil
}

// listComplete pages through one search, calls visit with each row's parent id
// ("" when the parent is null) and returns the number of distinct rows. It
// returns an error unless the listing can be shown complete.
//
// The pages are cut by offset while the data can change, so a row can move
// from a page not read yet to one already read and never be seen, with the
// total unchanged and no row listed twice. To rule that out, each page starts
// at the previous page's last row and must return that row first. The search
// orders by creation time and id, which a row keeps for life, and each page is
// one query: so if that row is still first, every row that sorted before it is
// on an earlier page and every row after it is still to come. Hence a row that
// matches the search for as long as the listing takes is always listed. A row
// that starts or stops matching meanwhile may or may not be, like any change
// made after the listing.
//
// The end is a page that is not full, never the total or hasMore alone: the
// service counts in a separate query, which can be older than the page. Those
// two, and the number of distinct rows, must still agree with the pages. The
// visit of a repeated row happens again, so visit must tolerate that.
func listComplete(what, listKey, parentKey string, fetch func(pagination) ([]byte, error), visit func(parentID string)) (int, error) {
	seen := map[string]bool{}
	total := 0
	anchor := "" // the previous page's last row id
	for offset, pages := 0, 0; ; pages++ {
		if pages >= maxLeanPages {
			return 0, fmt.Errorf("%s: still more pages after %d pages", what, maxLeanPages)
		}
		raw, err := fetch(pagination{Limit: pageSize, Offset: offset})
		if err != nil {
			return 0, fmt.Errorf("%s at offset %d: %w", what, offset, err)
		}
		var page map[string]json.RawMessage
		if err := json.Unmarshal(raw, &page); err != nil {
			return 0, fmt.Errorf("%s at offset %d: %w", what, offset, err)
		}
		var pageTotal *int
		var hasMore *bool
		var rows []map[string]json.RawMessage
		list, ok := page[listKey]
		if err := errors.Join(
			json.Unmarshal(orNull(page["total"]), &pageTotal),
			json.Unmarshal(orNull(page["hasMore"]), &hasMore),
			json.Unmarshal(orNull(list), &rows),
		); err != nil {
			return 0, fmt.Errorf("%s at offset %d: %w", what, offset, err)
		}
		if !ok || pageTotal == nil || hasMore == nil {
			return 0, fmt.Errorf("%s at offset %d: the response lacks %q, total or hasMore", what, offset, listKey)
		}
		if offset == 0 {
			total = *pageTotal
		} else if *pageTotal != total {
			return 0, fmt.Errorf("%s: the total changed from %d to %d between pages", what, total, *pageTotal)
		}
		if *hasMore != (offset+len(rows) < total) {
			return 0, fmt.Errorf("%s at offset %d: hasMore does not match the total", what, offset)
		}
		if offset > 0 && len(rows) == 0 {
			return 0, fmt.Errorf("%s: the listing moved between pages", what)
		}
		last := ""
		for i, row := range rows {
			var id string
			if err := json.Unmarshal(orNull(row["id"]), &id); err != nil || id == "" {
				return 0, fmt.Errorf("%s at offset %d: a row has no id", what, offset)
			}
			if offset > 0 && i == 0 {
				if id != anchor {
					return 0, fmt.Errorf("%s: the listing moved between pages", what)
				}
			} else if seen[id] {
				return 0, fmt.Errorf("%s at offset %d: a row was listed twice", what, offset)
			}
			seen[id] = true
			last = id
			parent, ok := row[parentKey]
			if !ok {
				return 0, fmt.Errorf("%s at offset %d: a row lacks %q", what, offset, parentKey)
			}
			var ref *entityRefDTO
			if err := json.Unmarshal(parent, &ref); err != nil {
				return 0, fmt.Errorf("%s at offset %d: %w", what, offset, err)
			}
			if ref == nil {
				visit("")
				continue
			}
			if ref.ID == "" {
				return 0, fmt.Errorf("%s at offset %d: a row's %q has no id", what, offset, parentKey)
			}
			visit(ref.ID)
		}
		if len(rows) < pageSize {
			break
		}
		anchor = last
		offset += len(rows) - 1
	}
	if len(seen) != total {
		return 0, fmt.Errorf("%s: listed %d rows of a reported %d", what, len(seen), total)
	}
	return len(seen), nil
}

// orNull gives an absent field as JSON null, which leaves the target unset.
func orNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`null`)
	}
	return raw
}

// needsFullRead reports whether the listed project has to be read again and
// taken through the full path, and counts the answer. It says no only when
// the full path could send, write or change nothing for it:
//
//   - it has no unpaid invoice (so the invoice track has nothing to notify or
//     suspend);
//   - nothing is recorded on the invoice track (so there is nothing to reset
//     to open, and no unreadable state to report);
//   - the end-date track, evaluated by the same code on the listed data, has
//     neither a cascade nor a reset, and no error.
//
// Anything it cannot tell from (no id, no end date, no override flag) is a
// yes. The listing carries the same fields as the re-read, only older: a
// change made after the listing is seen by the next run.
func (l *leanRun) needsFullRead(p project, now time.Time) bool {
	full := l.mustRead(p, now)
	if full {
		l.read++
	} else {
		l.notRead++
	}
	return full
}

func (l *leanRun) mustRead(p project, now time.Time) bool {
	if p.ID == "" || p.EndDate == nil || p.SuspensionProcessOverridden == nil {
		return true
	}
	if l.unpaidProjects[strings.ToLower(p.ID)] {
		return true
	}
	if suspensionstate.HasRecordedInvoiceEvent(p.SuspensionProcessState) {
		return true
	}
	// Only built, never run: a cascade's act is what reads and writes.
	cascade, err := buildSubscriptionCascade(nil, nil, nil, p, now)
	if err != nil || cascade != nil {
		return true
	}
	renewed, err := subscriptionRenewed(p, now)
	return err != nil || renewed
}

// log writes the run's one lean reads INFO: counts only.
func (l *leanRun) log(ctx context.Context) {
	slog.InfoContext(ctx, "acp: lean reads",
		"unpaidInvoices", l.invoices,
		"linksWithUnpaidInvoice", l.links,
		"projectsWithUnpaidInvoice", len(l.unpaidProjects),
		"projectsReadInFull", l.read,
		"projectsNotReadAgain", l.notRead)
}

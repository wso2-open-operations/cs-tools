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

package plgsignups

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/moesif"
)

// PlatformField is where a product's console events name the product, by display
// name ("Agent Manager", "Integration Platform", ...), so the product of an
// activation is read from it, not from the registration event's product fields.
const PlatformField = "metadata.platform"

// Defaults for the activation step. An event here is one that shows an
// organisation opened a product's console (the API Platform's is its admin console's
// landing page). PLG_MOESIF_SYNC_ACTIVATION_EVENTS replaces the list.
var (
	DefaultActivationEvents = []string{
		"amp.console.session.start",
		"apip.admin.landing-page-open",
		"integration-platform.console.session.start",
		"iam-platform.organization.overview-view",
		"identity-platform.organization.overview-view",
	}
	// DefaultPlatformProducts maps a metadata.platform value to the product key
	// entity-service knows (plg_cloud_product_key).
	DefaultPlatformProducts = map[string]string{
		"Agent Manager":        "agent-manager",
		"Integration Platform": "integration-platform",
		"Identity Platform":    "identity-platform",
		"API Platform":         "api-platform",
	}
)

// ParsePlatformProducts reads "Platform Name=product-key,Other Name=other-key".
func ParsePlatformProducts(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, key, ok := strings.Cut(part, "=")
		name, key = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(key))
		if !ok || name == "" || key == "" {
			return nil, errors.New("a platform mapping must read Platform Name=product-key")
		}
		out[name] = key
	}
	if len(out) == 0 {
		return nil, errors.New("no platform mapping given")
	}
	return out, nil
}

// activation is the first sight of an organisation in a product's console.
type activation struct {
	event
	reg Registration
}

// DefaultActivationSchedule runs the activation read weekly (Mondays 03:00 UTC). Activations are
// read over the whole trial, so a run reads everything since the last one many times over.
const DefaultActivationSchedule = "0 3 * * 1"

// DefaultActivationTrialDays is how long a registration's access to every product lasts.
const DefaultActivationTrialDays = 30

// ActivationOptions configure the activation task.
type ActivationOptions struct {
	// Events are the console events that show an organisation opened a product.
	Events []string
	// PlatformProducts maps an event's metadata.platform to a product key (see DefaultPlatformProducts).
	PlatformProducts map[string]string
	// TrialDays is the trial: registering gives access to every product for this long
	// (<= 0: DefaultActivationTrialDays), then access is read-only. The read looks back
	// this far, and entity-service ignores a console event later than the organisation's
	// registration plus this.
	TrialDays int
	// BackfillFrom, when set, reads from that date instead of TrialDays back, once, to
	// record activations from before the task ran. The read still gives each
	// organisation's earliest event, and entity-service still ignores one later than
	// that organisation's own trial, so it is safe to leave on or to repeat; it is only
	// a larger read. The zero time is off.
	BackfillFrom time.Time
	// MaxOrganisations bounds the organisations read per product (<= 0: 5000).
	MaxOrganisations int
	// BatchSize is the activations sent per ingest call (<= 0: 100).
	BatchSize int
}

// FirstSeenSearcher is the subset of *moesif.Client the activation step reads.
type FirstSeenSearcher interface {
	FirstSeen(ctx context.Context, q moesif.FirstSeenQuery) ([]moesif.FirstSeen, bool, error)
}

// Activate returns a registry.Task.Handler that adds a product to an organisation the first time its console
// is opened inside the window. It reads one row per organisation and product (the
// time of its earliest event), never every event, and entity-service leaves a
// product that is already marked as it is. The organisation must already be
// registered: entity-service never creates one from an activation (its entry
// product would be wrong) and answers "skipped" for an unknown company. No user is
// sent either, since whoever opened a console is not necessarily the owner.
func Activate(src FirstSeenSearcher, ent Entity, opts ActivationOptions, now func() time.Time) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if src == nil {
			return errors.New("plg activations: no Moesif reader for first-seen events")
		}
		return syncActivations(ctx, src, ent, opts, now().UTC())
	}
}

func syncActivations(ctx context.Context, src FirstSeenSearcher, ent Entity, opts ActivationOptions, to time.Time) error {
	trialDays := opts.TrialDays
	if trialDays <= 0 {
		trialDays = DefaultActivationTrialDays
	}
	// An activation can only happen during the trial, so that is how far back to look:
	// an organisation registered 20 days ago may open a console today for the first time.
	from := to.AddDate(0, 0, -trialDays)
	if !opts.BackfillFrom.IsZero() && opts.BackfillFrom.Before(from) {
		from = opts.BackfillFrom.UTC()
		slog.InfoContext(ctx, "plg activations: reading back to record earlier activations", "from", from.Format("2006-01-02"))
	}
	platforms := make(map[string]string, len(opts.PlatformProducts))
	for name, key := range opts.PlatformProducts {
		platforms[strings.ToLower(strings.TrimSpace(name))] = key
	}
	rows, truncated, err := src.FirstSeen(ctx, moesif.FirstSeenQuery{
		From:         from,
		To:           to,
		ActionField:  "action_name.raw",
		Actions:      opts.Events,
		GroupField:   PlatformField + ".raw",
		CompanyField: "company_id.raw",
		MaxCompanies: opts.MaxOrganisations,
	})
	if err != nil {
		return fmt.Errorf("plg activations: read Moesif events: %w", err)
	}

	type pair struct{ company, product string }
	first := map[pair]*activation{}
	unmapped := map[string]int{}
	for _, r := range rows {
		if r.Company == "" || r.At.IsZero() {
			continue
		}
		product, ok := platforms[strings.ToLower(strings.TrimSpace(r.Group))]
		if !ok {
			unmapped[r.Group]++
			continue
		}
		k := pair{r.Company, product}
		// Two platform spellings can map to one product: keep the earlier.
		if cur, seen := first[k]; seen && !r.At.Before(cur.at) {
			continue
		}
		e := event{
			id:        "activation:" + r.Company + ":" + product,
			companyID: r.Company, product: product, at: r.At,
		}
		first[k] = &activation{event: e, reg: Registration{
			CreatedOn:                formatTime(r.At),
			CompanyID:                r.Company,
			InitiatingProduct:        product,
			ExistingOrganizationOnly: true,
			ActivationTrialDays:      trialDays,
		}}
	}

	// A stable order, so a retried run sends the same batches.
	acts := make([]*activation, 0, len(first))
	for _, a := range first {
		acts = append(acts, a)
	}
	sort.Slice(acts, func(i, j int) bool {
		if !acts[i].at.Equal(acts[j].at) {
			return acts[i].at.Before(acts[j].at)
		}
		return acts[i].id < acts[j].id
	})

	batch := opts.BatchSize
	if batch <= 0 {
		batch = 100
	}
	// "updated" is a product the event added or one whose first console opening was recorded;
	// "unchanged" one already recorded at that time or earlier.
	activated, marked, skipped, expired := 0, 0, 0, 0
	var failures []Failure
	for start := 0; start < len(acts); start += batch {
		end := min(start+batch, len(acts))
		regs := make([]Registration, 0, end-start)
		for _, a := range acts[start:end] {
			regs = append(regs, a.reg)
		}
		results, err := ent.Ingest(ctx, regs)
		if err != nil {
			return fmt.Errorf("plg activations: ingest: %w", err)
		}
		if len(results) != len(regs) {
			return fmt.Errorf("plg activations: ingest answered %d results for %d activations", len(results), len(regs))
		}
		for i, r := range results {
			switch s := strings.ToLower(r.Status); {
			case s == "skipped":
				skipped++
			case s == "expired":
				expired++
			case s == "unchanged":
				marked++
			case successStatuses[s]:
				activated++
			default:
				failures = append(failures, failureFor(acts[start+i].event,
					fmt.Sprintf("entity-service rejected the activation (%s): %s", r.Status, r.Message)))
			}
		}
	}

	var recordErrs []error
	for _, f := range failures {
		if err := ent.RecordFailure(ctx, f); err != nil {
			recordErrs = append(recordErrs, err)
		}
	}
	slog.InfoContext(ctx, "plg activations: synced", "organisationsAndProducts", len(acts),
		"activated", activated, "alreadyMarked", marked, "skippedNotRegistered", skipped, "afterTheTrial", expired,
		"unmappedPlatforms", len(unmapped), "failed", len(failures), "unrecorded", len(recordErrs))
	if len(unmapped) > 0 {
		// Platform display names only: nothing about a person or an organisation.
		slog.WarnContext(ctx, "plg activations: events named a platform with no product mapping; set PLG_MOESIF_SYNC_PLATFORM_PRODUCTS",
			"platforms", unmapped)
	}
	if len(recordErrs) > 0 {
		return fmt.Errorf("plg activations: record %d of %d failures: %w", len(recordErrs), len(failures), errors.Join(recordErrs...))
	}
	if truncated {
		return errors.New("plg activations: the trial holds more organisations (or more platforms) than one run reads; " +
			"raise PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS or shorten PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS (or the backfill)")
	}
	return nil
}

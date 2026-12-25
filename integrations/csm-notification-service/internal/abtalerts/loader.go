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

package abtalerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

const (
	// LoadTimeout bounds one rules read from entity-service.
	LoadTimeout = 10 * time.Second
	// initialLoadAttempts and initialLoadBackoff retry the first load, so a
	// blip at startup does not leave every ABT card off for a whole interval.
	initialLoadAttempts = 4
	initialLoadBackoff  = 2 * time.Second
	maxInitialBackoff   = 30 * time.Second
)

// Loader keeps a Store loaded from entity-service on its own goroutine, apart
// from the team-space refresh and the startup path, so a slow or hung
// entity-service delays neither. A failed load keeps the rules already
// loaded.
type Loader struct {
	Store *Store
	// Fetch reads every saved rule (entity.CustomerEntityClient.GetABTAlertRules).
	Fetch func(ctx context.Context) ([]Rule, error)
	// SetSpaces hands the new set's webhooks to the Chat client
	// (GoogleChatClient.SetABTAlertSpaces); it runs before Store.Replace, so
	// a newly matched audience always resolves.
	SetSpaces func(map[string][]string)
	// Timeout bounds one Fetch; zero means LoadTimeout.
	Timeout time.Duration

	// lastSummary is the last load's summary, so an unchanged load logs
	// nothing. unavailable is the 404/403 status last warned about (0: none),
	// so a route not deployed or a client not allowed warns once per change.
	lastSummary string
	unavailable int
}

// Load reads the rules once and swaps them in. A 404 or 403 (route not
// deployed yet, or this client not allowed) warns once per change of state;
// any other failure logs an error. Not safe for concurrent use.
func (l *Loader) Load(ctx context.Context) error {
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = LoadTimeout
	}
	fetchCtx, cancel := context.WithTimeout(ctx, timeout)
	rules, err := l.Fetch(fetchCtx)
	cancel()
	if err != nil {
		if status := unavailableStatus(err); status != 0 {
			if status != l.unavailable {
				l.unavailable = status
				slog.Warn("notifications: abt case alert rules unavailable from entity-service "+
					"(route not deployed or this client not allowed); keeping the previous set",
					"err", apierror.StatusSummary(err))
			}
			return err
		}
		l.unavailable = 0
		// err names entity-service's path, never a webhook URL (the body,
		// which carries them, is never quoted).
		slog.Error("notifications: failed to refresh abt case alert rules from entity-service; "+
			"keeping the previous set", "err", err)
		return err
	}
	l.unavailable = 0
	set := NewSet(rules)
	if l.SetSpaces != nil {
		l.SetSpaces(set.Spaces())
	}
	l.Store.Replace(set)
	// Logged once per change: what loaded, and each rule left out.
	kept, spaces, custom, skipped := set.LoadSummary()
	if summary := fmt.Sprint(len(rules), kept, spaces, custom, skipped); summary != l.lastSummary {
		l.lastSummary = summary
		slog.Info("notifications: abt case alert rules loaded",
			"saved", len(rules), "kept", kept, "spaces", spaces,
			"customLevels", custom, "skipped", len(skipped))
		for _, why := range skipped {
			slog.Warn("notifications: abt case alert rule left out", "rule", why)
		}
	}
	return nil
}

// Run loads the rules, retrying the first load a few times with backoff
// (not on a 404/403, which a retry cannot fix), then every interval until
// ctx ends.
func (l *Loader) Run(ctx context.Context, interval time.Duration) {
	l.runInitial(ctx, initialLoadAttempts, initialLoadBackoff)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = l.Load(ctx) // logged inside
		}
	}
}

func (l *Loader) runInitial(ctx context.Context, attempts int, backoff time.Duration) {
	for attempt := 1; attempt <= attempts; attempt++ {
		err := l.Load(ctx)
		if err == nil || unavailableStatus(err) != 0 || attempt == attempts {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, maxInitialBackoff)
	}
}

// unavailableStatus is err's status when it is a 404 or 403, else 0.
func unavailableStatus(err error) int {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) &&
		(apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusForbidden) {
		return apiErr.StatusCode
	}
	return 0
}

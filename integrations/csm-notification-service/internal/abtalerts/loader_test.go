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
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// captureLogs sends slog's default logger to a buffer for the test.
func captureLogs(t *testing.T) func() string {
	t.Helper()
	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

var loaderRule = Rule{ID: "r1", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t",
	Options: []Option{{Kind: "case_new"}}}

// A load sets the spaces before the rules, logs once per change, and a
// failure keeps the rules already loaded.
func TestLoader_LoadKeepsThePreviousSetOnFailure(t *testing.T) {
	logs := captureLogs(t)
	var st Store
	var order []string
	fail := error(nil)
	l := &Loader{
		Store: &st,
		Fetch: func(context.Context) ([]Rule, error) { return []Rule{loaderRule}, fail },
		SetSpaces: func(spaces map[string][]string) {
			order = append(order, "spaces")
			if len(order) == 1 && st.Match(Alert{Team: "Draco", Kind: KindCaseNew}) != nil {
				t.Error("rules swapped in before their spaces")
			}
		},
	}
	for range 2 {
		if err := l.Load(context.Background()); err != nil {
			t.Fatalf("Load: %v", err)
		}
	}
	if n := strings.Count(logs(), "abt case alert rules loaded"); n != 1 {
		t.Errorf("loaded logged %d times for an unchanged set, want 1", n)
	}
	fail = errors.New("entity-service down")
	if err := l.Load(context.Background()); err == nil {
		t.Fatal("a failed fetch returned nil")
	}
	if got := st.Match(Alert{Team: "Draco", Kind: KindCaseNew}); len(got) != 1 {
		t.Errorf("after a failed load Match = %v, want the previous rule", got)
	}
	if !strings.Contains(logs(), "level=ERROR") {
		t.Error("a non-404/403 failure was not logged at error")
	}
}

// A 404 or 403 (route not deployed, client not allowed) warns once per change
// of state, not an error every refresh; another failure in between, or a
// success, starts the count again.
func TestLoader_UnavailableWarnsOncePerChange(t *testing.T) {
	logs := captureLogs(t)
	var st Store
	var err error
	l := &Loader{Store: &st, Fetch: func(context.Context) ([]Rule, error) { return nil, err }}
	err = &apierror.Error{StatusCode: 404}
	for range 3 {
		_ = l.Load(context.Background())
	}
	err = &apierror.Error{StatusCode: 403}
	_ = l.Load(context.Background())
	_ = l.Load(context.Background())
	out := logs()
	if n := strings.Count(out, "abt case alert rules unavailable"); n != 2 {
		t.Errorf("unavailable warned %d times over 404,404,404,403,403; want 2", n)
	}
	if strings.Contains(out, "level=ERROR") {
		t.Error("a 404/403 was logged at error")
	}
	err = nil
	_ = l.Load(context.Background())
	err = &apierror.Error{StatusCode: 404}
	_ = l.Load(context.Background())
	if n := strings.Count(logs(), "abt case alert rules unavailable"); n != 3 {
		t.Errorf("after a success, a 404 warned %d times in all, want 3", n)
	}
}

// The first load is retried with backoff until it succeeds, but not on a
// 404/403, which a retry cannot fix.
func TestLoader_RetriesTheFirstLoad(t *testing.T) {
	captureLogs(t)
	var st Store
	calls := 0
	l := &Loader{Store: &st, Fetch: func(context.Context) ([]Rule, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("down")
		}
		return []Rule{loaderRule}, nil
	}}
	l.runInitial(context.Background(), 4, time.Millisecond)
	if calls != 3 || st.Match(Alert{Team: "Draco", Kind: KindCaseNew}) == nil {
		t.Errorf("calls = %d, loaded = %v; want 3 and loaded", calls, st.loaded.Load())
	}

	calls = 0
	l = &Loader{Store: &st, Fetch: func(context.Context) ([]Rule, error) {
		calls++
		return nil, &apierror.Error{StatusCode: 404}
	}}
	l.runInitial(context.Background(), 4, time.Millisecond)
	if calls != 1 {
		t.Errorf("a 404 was retried: %d calls, want 1", calls)
	}
}

// Each read is bounded by the loader's timeout.
func TestLoader_FetchIsBounded(t *testing.T) {
	captureLogs(t)
	var st Store
	l := &Loader{Store: &st, Timeout: 20 * time.Millisecond, Fetch: func(ctx context.Context) ([]Rule, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	start := time.Now()
	if err := l.Load(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the timeout", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Load took %v, want about its 20ms timeout", took)
	}
}

// Matching against a store that never loaded logs once, not per event; after
// a load it is quiet.
func TestStore_NotLoadedLogsOnce(t *testing.T) {
	logs := captureLogs(t)
	var st Store
	for range 5 {
		st.Match(Alert{Team: "Draco", Kind: KindCaseNew})
	}
	if n := strings.Count(logs(), "abt case alert rules not loaded yet; ABT cards skipped"); n != 1 {
		t.Errorf("not-loaded logged %d times over 5 matches, want 1", n)
	}
	st.lastNotLoadedLog.Store(1) // long ago: would log again if still unloaded
	st.Replace(NewSet(nil))
	st.Match(Alert{Team: "Draco", Kind: KindCaseNew})
	if n := strings.Count(logs(), "not loaded yet"); n != 1 {
		t.Errorf("not-loaded logged after a load (%d in all), want still 1", n)
	}
}

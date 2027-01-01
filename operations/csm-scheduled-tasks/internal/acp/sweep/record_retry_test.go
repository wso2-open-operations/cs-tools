// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/closure"
)

// shippedRecordRetryBackoff is the backoff before TestMain shortens it.
var shippedRecordRetryBackoff = recordRetryBackoff

// TestMain keeps the number of record retries and drops their waits.
func TestMain(m *testing.M) {
	recordRetryBackoff = make([]time.Duration, len(shippedRecordRetryBackoff))
	os.Exit(m.Run())
}

// recordWrites are the three places a sent notice is recorded.
var recordWrites = map[string]func(context.Context, projectUpdater, *json.RawMessage) error{
	"end date": func(ctx context.Context, u projectUpdater, h *json.RawMessage) error {
		return recordNoticeSent(ctx, u, "p1", h, closure.NoticeWindow15, true)
	},
	"invoice": func(ctx context.Context, u projectUpdater, h *json.RawMessage) error {
		return recordInvoiceNoticeSent(ctx, u, "p1", h, closure.NoticeWindow15, true)
	},
	"overdue warning": func(ctx context.Context, u projectUpdater, h *json.RawMessage) error {
		return recordNoticeSentWith(ctx, u, "p1", h, closure.NoticeWindow7, true, map[string]string{"k": "v"})
	},
}

// scriptedWriter is a Writer whose CSM answers each write with the next of
// errs, repeating the last, and counts the writes.
func scriptedWriter(calls *int, errs ...error) *Writer {
	return NewWriter(csmWriterFunc(func() error {
		err := errs[min(*calls, len(errs)-1)]
		*calls++
		return err
	}), nil)
}

func TestNoticeRecordRetries(t *testing.T) {
	if len(shippedRecordRetryBackoff) != 3 {
		t.Fatalf("retries = %d, want 3", len(shippedRecordRetryBackoff))
	}
	down := faultRefused(http.StatusServiceUnavailable)
	token := func(status int) error {
		return &url.Error{Op: "Patch", URL: "https://csm.example.com", Err: &oauth2.RetrieveError{Response: &http.Response{StatusCode: status}}}
	}
	for name, tc := range map[string]struct {
		errs      []error
		wantCalls int
		wantErr   bool
	}{
		"ok":                      {[]error{nil}, 1, false},
		"503 then ok":             {[]error{down, nil}, 2, false},
		"500 then ok":             {[]error{faultRefused(500), nil}, 2, false},
		"429 then ok":             {[]error{faultRefused(429), nil}, 2, false},
		"no response then ok":     {[]error{errFaultDown, nil}, 2, false},
		"token 503 then ok":       {[]error{token(503), nil}, 2, false},
		"ok on the last attempt":  {[]error{down, down, down, nil}, 4, false},
		"down throughout":         {[]error{down}, 4, true},
		"400":                     {[]error{faultRefused(400), nil}, 1, true},
		"401":                     {[]error{faultRefused(401), nil}, 1, true},
		"403":                     {[]error{faultRefused(403), nil}, 1, true},
		"404":                     {[]error{faultRefused(404), nil}, 1, true},
		"409":                     {[]error{faultRefused(409), nil}, 1, true},
		"422":                     {[]error{faultRefused(422), nil}, 1, true},
		"token refused":           {[]error{token(401), nil}, 1, true},
		"503 then a refusal ends": {[]error{down, faultRefused(422), nil}, 2, true},
	} {
		for place, write := range recordWrites {
			t.Run(fmt.Sprintf("%s/%s", place, name), func(t *testing.T) {
				calls := 0
				var history json.RawMessage
				err := write(context.Background(), scriptedWriter(&calls, tc.errs...), &history)
				if calls != tc.wantCalls || (err != nil) != tc.wantErr {
					t.Fatalf("calls=%d err=%v, want %d calls, error %v", calls, err, tc.wantCalls, tc.wantErr)
				}
				if (len(history) != 0) == tc.wantErr {
					t.Errorf("history = %s, want it moved on only when recorded", history)
				}
			})
		}
	}
}

// After the retries the error is still the one that stops the run.
func TestNoticeRecordRetriesUsedUpStillStopsTheRun(t *testing.T) {
	calls := 0
	var history json.RawMessage
	err := recordNoticeSent(context.Background(), scriptedWriter(&calls, faultRefused(503)), "p1", &history, closure.NoticeWindow15, true)
	var stops *writesFailingError
	if !errors.As(err, &stops) {
		t.Fatalf("err = %v, want a writesFailingError", err)
	}
}

func TestNoticeRecordRetryStopsWhenCancelled(t *testing.T) {
	saved := recordRetryBackoff
	t.Cleanup(func() { recordRetryBackoff = saved })
	recordRetryBackoff = []time.Duration{2 * time.Second, 2 * time.Second, 2 * time.Second}

	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	writer := NewWriter(csmWriterFunc(func() error {
		calls++
		cancel()
		return faultRefused(503)
	}), nil)
	var history json.RawMessage
	start := time.Now()
	err := recordNoticeSent(ctx, writer, "p1", &history, closure.NoticeWindow15, true)
	if err == nil || calls != 1 || time.Since(start) > time.Second {
		t.Errorf("calls=%d err=%v, want one write and an immediate error", calls, err)
	}
}

// A record that fails once and then succeeds leaves nothing for the next run
// to email again.
func TestFault_TransientRecordFailureSendsOnce(t *testing.T) {
	p := faultDue("p1", "Alpha")
	want := faultNormal(t, *p)
	csm := &lifeCSM{projects: []*lifeProject{p}, fail: faultOnce("patch", `"actionSendEmailNotification"`, faultRefused(503))}

	_, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := faultKind(did, "mail "); len(got) != len(faultKind(want, "mail ")) {
		t.Errorf("sent %v, want the usual notices", got)
	}
	_, again, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil || len(again) != 0 {
		t.Errorf("next run did %v err=%v, want nothing", again, err)
	}
}

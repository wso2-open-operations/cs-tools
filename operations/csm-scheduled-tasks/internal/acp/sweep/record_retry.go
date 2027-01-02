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
	"errors"
	"log/slog"
	"net/http"
	"time"

	"golang.org/x/oauth2"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
)

// recordRetryBackoff is the wait before each further attempt at a notice
// record, so its length is the number of retries. Tests shorten it.
var recordRetryBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// writeNoticeRecord writes the record of a notice, after the notice has gone
// out: a record that is lost means the next run emails it again. A failure
// that can pass (transientWrite) is retried; the write is the same body every
// time, so repeating one that did reach CSM changes nothing. The error
// returned is the last attempt's, so what happens after it is unchanged. A
// cancelled ctx ends the retries.
func writeNoticeRecord(ctx context.Context, updater projectUpdater, projectID string, body []byte) error {
	_, err := updater.UpdateProject(ctx, projectID, body)
	for i, wait := range recordRetryBackoff {
		if err == nil || !transientWrite(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		slog.WarnContext(ctx, "acp: recording a notice failed, trying again",
			"projectID", projectID, "retry", i+1, "err", err)
		_, err = updater.UpdateProject(ctx, projectID, body)
	}
	return err
}

// transientWrite reports whether a CSM write failure can pass on its own: no
// response, a 429 or a 5xx, from CSM or from the token endpoint. It starts
// from writesFailingError (Writer), which also covers 401 and 403; those are
// not retried.
func transientWrite(err error) bool {
	var failing *writesFailingError
	if !errors.As(err, &failing) {
		return false
	}
	status := 0
	var ae *apierror.Error
	var te *oauth2.RetrieveError
	switch {
	case errors.As(err, &ae):
		status = ae.StatusCode
	case errors.As(err, &te) && te.Response != nil:
		status = te.Response.StatusCode
	default:
		return true
	}
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

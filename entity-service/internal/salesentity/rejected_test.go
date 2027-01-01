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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package salesentity

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
)

func lockoutAgainst(t *testing.T, status int, body string) error {
	t.Helper()
	c := newWriteTestClient(t, func(mux *http.ServeMux) {
		mux.HandleFunc("/contacts/", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		})
	})
	return c.UpdateContactLockout(context.Background(), "003xx", false)
}

func TestMutateRejectionCarriesStatusAndOnlyKnownCodes(t *testing.T) {
	body := `{"message":"FIELD_CUSTOM_VALIDATION_EXCEPTION: Jane Doe jane.doe@example.com +15550100000 JANE_DOE"}`
	err := lockoutAgainst(t, http.StatusBadRequest, body)

	var rejected *RejectedError
	if !errors.As(err, &rejected) {
		t.Fatalf("error = %T %v, want *RejectedError", err, err)
	}
	if rejected.Status != http.StatusBadRequest || rejected.Reason != "FIELD_CUSTOM_VALIDATION_EXCEPTION" {
		t.Errorf("status %d reason %q", rejected.Status, rejected.Reason)
	}
	var downstream *apierror.DownstreamError
	if !errors.As(err, &downstream) {
		t.Error("a rejection must still be a DownstreamError to other callers")
	}
	for _, leaked := range []string{"Jane", "example.com", "5550100000", "JANE_DOE"} {
		if strings.Contains(rejected.Reason+err.Error(), leaked) {
			t.Errorf("%q leaked into %q / %q", leaked, rejected.Reason, err.Error())
		}
	}
}

func TestMutateRejectionWithNoKnownCodeIsUnrecognised(t *testing.T) {
	var rejected *RejectedError
	err := lockoutAgainst(t, http.StatusForbidden, "jane.doe@example.com")
	if !errors.As(err, &rejected) || rejected.Reason != "unrecognised" {
		t.Fatalf("error = %v, want an unrecognised rejection", err)
	}
}

func TestMutateNotFoundIsARejectionAndStillNotFound(t *testing.T) {
	err := lockoutAgainst(t, http.StatusNotFound, "")
	var rejected *RejectedError
	var notFound *apierror.NotFoundError
	if !errors.As(err, &rejected) || !errors.As(err, &notFound) {
		t.Fatalf("error = %T %v, want a rejection that is a NotFoundError", err, err)
	}
}

func TestMutateLockedRowIsNotARejection(t *testing.T) {
	// The lock code wins even when a wrapping code is in the same body.
	for _, body := range []string{
		`{"message":"UNABLE_TO_LOCK_ROW: unable to obtain exclusive access to this record"}`,
		`{"message":"CANNOT_INSERT_UPDATE_ACTIVATE_ENTITY: caused by UNABLE_TO_LOCK_ROW"}`,
	} {
		err := lockoutAgainst(t, http.StatusBadRequest, body)
		var rejected *RejectedError
		var downstream *apierror.DownstreamError
		if errors.As(err, &rejected) || !errors.As(err, &downstream) {
			t.Errorf("body %s: error = %T %v, want a retryable DownstreamError", body, err, err)
		}
	}
}

func TestMutateTransientStatusIsNotARejection(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway} {
		err := lockoutAgainst(t, status, "")
		var rejected *RejectedError
		if err == nil || errors.As(err, &rejected) {
			t.Errorf("status %d: error = %v, want a failure that is not a rejection", status, err)
		}
	}
}

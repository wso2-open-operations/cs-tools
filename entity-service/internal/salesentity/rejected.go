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
	"net/http"
	"slices"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
)

// RejectedError is a write that sales-entity-service refused with a 4xx which
// repeating the same request will not change. It unwraps to the apierror type
// the status has always mapped to, so callers that do not care see no change.
type RejectedError struct {
	// Status is the upstream HTTP status.
	Status int
	// Reason is safe to log: only known error codes found in the upstream
	// body, never any other part of it.
	Reason string
	cause  error
}

// Error implements the error interface.
func (e *RejectedError) Error() string { return e.cause.Error() }

// Unwrap returns the apierror type for the status.
func (e *RejectedError) Unwrap() error { return e.cause }

// transientErrorCodes are Salesforce errors that clear on a retry although
// they can arrive with a 4xx. A record lock held by another write is one.
var transientErrorCodes = []string{"UNABLE_TO_LOCK_ROW"}

// isTransientRefusal reports whether a 4xx asks the caller to try again.
func isTransientRefusal(status int, body []byte) bool {
	if status == http.StatusRequestTimeout || status == http.StatusTooManyRequests {
		return true
	}
	text := string(body)
	return slices.ContainsFunc(transientErrorCodes, func(code string) bool {
		return strings.Contains(text, code)
	})
}

// NewRejectedError builds the RejectedError for an upstream status and body.
func NewRejectedError(status int, body []byte, what string) *RejectedError {
	var cause error = &apierror.DownstreamError{Msg: msgSalesforceRejected}
	if status == http.StatusNotFound {
		cause = &apierror.NotFoundError{Msg: "salesentity: " + what + " not found"}
	}
	return &RejectedError{Status: status, Reason: rejectionReason(body), cause: cause}
}

// knownRejectionCodes are the Salesforce error codes that may be copied into a
// log. It is an allowlist because the rest of an error body can quote the
// record that was sent: names, addresses and phone numbers.
var knownRejectionCodes = []string{
	"CANNOT_INSERT_UPDATE_ACTIVATE_ENTITY",
	"DUPLICATES_DETECTED",
	"DUPLICATE_VALUE",
	"ENTITY_IS_DELETED",
	"FIELD_CUSTOM_VALIDATION_EXCEPTION",
	"FIELD_INTEGRITY_EXCEPTION",
	"INSUFFICIENT_ACCESS_ON_CROSS_REFERENCE_ENTITY",
	"INSUFFICIENT_ACCESS_OR_READONLY",
	"INVALID_CROSS_REFERENCE_KEY",
	"INVALID_EMAIL_ADDRESS",
	"INVALID_FIELD",
	"INVALID_OR_NULL_FOR_RESTRICTED_PICKLIST",
	"MALFORMED_ID",
	"REQUIRED_FIELD_MISSING",
	"STRING_TOO_LONG",
}

func rejectionReason(body []byte) string {
	text := string(body)
	found := slices.DeleteFunc(slices.Clone(knownRejectionCodes), func(code string) bool {
		return !strings.Contains(text, code)
	})
	if len(found) == 0 {
		return "unrecognised"
	}
	return strings.Join(found, ",")
}

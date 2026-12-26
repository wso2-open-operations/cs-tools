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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"reflect"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// sanitizeLog strips CR/LF characters from a string to prevent log injection.
// Apply to every user-derived operand before passing it to a log call.
var sanitizeLog = strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace

// logPath is the request path as it may appear in a log line: CR/LF stripped,
// and a contact's address (carried in the path by the deprecated email-keyed
// membership routes) replaced with {email}.
func logPath(r *http.Request) string {
	return sanitizeLog(middleware.RedactPath(r.Method, r.URL.Path))
}

// decodeRequest decodes a JSON request body into dst, enforcing unknown-field
// rejection, a 1 MiB body cap, and no trailing data after the JSON object.
// Returns false and writes the error response if decoding fails.
func decodeRequest[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	return decodeRequestWithLimit(w, r, dst, maxRequestBodySize, "request body too large")
}

// decodeOptionalRequest is decodeRequest for an endpoint whose body may be left
// out: an empty body (or one of only whitespace) leaves dst as it is and
// succeeds; anything else is decoded under decodeRequest's rules.
func decodeOptionalRequest[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		apierror.WriteJSON(w, http.StatusBadRequest, decodeErrMsg(err))
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			apierror.WriteJSON(w, http.StatusBadRequest, decodeErrMsg(err))
			return false
		}
		apierror.WriteJSON(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return false
	}
	return true
}

// decodeRequestWithLimit is the same as decodeRequest but allows the caller to
// override the default 1 MiB body cap and the message returned when that cap
// is exceeded. Use this for endpoints whose payload is legitimately larger
// than the generic JSON body (e.g. base64-encoded file uploads) instead of
// changing the default for every other endpoint.
func decodeRequestWithLimit[T any](w http.ResponseWriter, r *http.Request, dst *T, limit int64, tooLargeMsg string) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		apierror.WriteJSON(w, http.StatusBadRequest, decodeErrMsgWithLimit(err, tooLargeMsg))
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			apierror.WriteJSON(w, http.StatusBadRequest, decodeErrMsgWithLimit(err, tooLargeMsg))
			return false
		}
		apierror.WriteJSON(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return false
	}
	return true
}

// decodeErrMsg converts a JSON decode error into a human-readable message that
// is safe to return to the caller. Infrastructure details (e.g. raw Go type
// names) are replaced with user-friendly descriptions.
func decodeErrMsg(err error) string {
	return decodeErrMsgWithLimit(err, "request body too large")
}

// decodeErrMsgWithLimit behaves like decodeErrMsg but lets the caller supply
// an endpoint-specific message for the body-too-large case, so a handler with
// a raised size cap (see decodeRequestWithLimit) can tell the caller what the
// actual limit is instead of the generic message.
func decodeErrMsgWithLimit(err error, tooLargeMsg string) string {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		return tooLargeMsg
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return fmt.Sprintf("request body contains malformed JSON at position %d: %s", syntaxErr.Offset, syntaxErr.Error())
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		typeName := typeErr.Type.String()
		// Strip package prefix from named types (e.g. "domain.CaseResolutionCode" → "string").
		if typeErr.Type.Kind() == reflect.String {
			typeName = "string"
		} else if typeErr.Type.Kind() == reflect.Int || typeErr.Type.Kind() == reflect.Int64 {
			typeName = "integer"
		}
		return fmt.Sprintf("invalid value for field %q: expected %s", typeErr.Field, typeName)
	}
	// DisallowUnknownFields produces "json: unknown field "<name>"".
	msg := err.Error()
	if strings.HasPrefix(msg, "json: unknown field ") {
		field := strings.TrimPrefix(msg, "json: unknown field ")
		return fmt.Sprintf("unknown field %s in request body", field)
	}
	return "invalid request body"
}

// writeServiceError maps a service-layer error to the appropriate HTTP response.
// Full error details are logged server-side for debugging; the client always
// receives a safe, generic message — never raw infrastructure details.
func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var (
		ve  *apierror.ValidationError
		nfe *apierror.NotFoundError
		sue *apierror.ServiceUnavailableError
		ue  *apierror.UnauthorizedError
		fe  *apierror.ForbiddenError
		ce  *apierror.ConflictError
		ge  *apierror.GoneError
		tme *apierror.TooManyRequestsError
		de  *apierror.DownstreamError
	)
	switch {
	case errors.As(err, &ve):
		// 400 – caller-supplied input is invalid; the message is safe to return.
		// A refusal a client has to tell apart carries its machine-readable
		// errorCode (apierror/codes.go); without one the body has no errorCode key.
		log.Printf("Bad request: %s %s: %s", r.Method, logPath(r), sanitizeLog(ve.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSONWithCode(w, http.StatusBadRequest, ve.Msg, ve.Code)

	case errors.As(err, &ue):
		// 401 – caller is not authenticated.
		log.Printf("Unauthorized: %s %s: %s", r.Method, logPath(r), sanitizeLog(ue.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSON(w, http.StatusUnauthorized, ue.Msg)

	case errors.As(err, &fe):
		// 403 – caller is authenticated but not permitted. A refusal a client has to
		// tell apart carries its machine-readable errorCode (apierror/codes.go).
		log.Printf("Forbidden: %s %s: %s", r.Method, logPath(r), sanitizeLog(fe.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSONWithCode(w, http.StatusForbidden, fe.Msg, fe.Code)

	case repository.IsReadOnlyViolation(err):
		// 403 – a read-only view (an account owner's) reached a write the
		// request-level check did not catch; the database refused it.
		log.Printf("Forbidden: %s %s: write in a read-only view", r.Method, logPath(r)) // #nosec G706 -- path sanitized
		apierror.WriteJSON(w, http.StatusForbidden, "this view is read only")

	case errors.Is(err, repository.ErrNoCallerIdentity):
		// 403 – the scoped repository was reached with no resolved caller
		// identity. Fail closed with the same refusal the access service gives
		// a caller it cannot grant any scope to; never fall back to unrestricted.
		log.Printf("Forbidden: %s %s: %s", r.Method, logPath(r), sanitizeLog(err.Error())) // #nosec G706 -- path and message sanitized
		apierror.WriteJSON(w, http.StatusForbidden, "no access for this user")

	case errors.As(err, &nfe):
		// 404 – resource not found; message is safe to return.
		log.Printf("Not found: %s %s: %s", r.Method, logPath(r), sanitizeLog(nfe.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSONWithCode(w, http.StatusNotFound, nfe.Msg, nfe.Code)

	case errors.As(err, &ge):
		// 410 – the resource was removed on purpose; message is safe to return.
		log.Printf("Gone: %s %s: %s", r.Method, logPath(r), sanitizeLog(ge.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSONWithCode(w, http.StatusGone, ge.Msg, ge.Code)

	case errors.As(err, &ce):
		// 409 – request conflicts with the current state of the resource; message is safe to return.
		// A refusal a client has to tell apart carries its machine-readable errorCode (apierror/codes.go).
		log.Printf("Conflict: %s %s: %s", r.Method, logPath(r), sanitizeLog(ce.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSONWithCode(w, http.StatusConflict, ce.Msg, ce.Code)

	case errors.As(err, &tme):
		// 429 – the caller is repeating an operation inside its own cooldown;
		// the message names the wait, so it is safe (and useful) to return.
		log.Printf("Too many requests: %s %s: %s", r.Method, logPath(r), sanitizeLog(tme.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSON(w, http.StatusTooManyRequests, tme.Msg)

	case errors.As(err, &de):
		// 500 – a downstream dependency rejected the request with a status we do
		// not map more specifically, but supplied a reason. Keep the 500 and return
		// the reason: "internal server error" tells the caller nothing actionable
		// when the real cause is, say, an illegal state transition. Msg is already
		// a caller-safe extracted reason, not a raw body.
		log.Printf("Downstream error: %s %s", r.Method, logPath(r)) // #nosec G706 -- path sanitized
		apierror.WriteJSON(w, http.StatusInternalServerError, de.Msg)

	case errors.As(err, &sue):
		// 503 – downstream dependency unavailable; log details, return generic message.
		log.Printf("Service unavailable: %s %s: %s", r.Method, logPath(r), sanitizeLog(sue.Msg)) // #nosec G706 -- path and message sanitized
		apierror.WriteJSON(w, http.StatusServiceUnavailable, "service temporarily unavailable, please try again later")

	case errors.Is(err, context.DeadlineExceeded):
		// 408 – request timed out waiting for a downstream call or DB query.
		log.Printf("Request timeout: %s %s", r.Method, logPath(r)) // #nosec G706 -- path sanitized
		apierror.WriteJSON(w, http.StatusRequestTimeout, "request timed out")

	case errors.Is(err, context.Canceled):
		// Client closed the connection — log it and return nothing; the response is already gone.
		log.Printf("Request canceled: %s %s", r.Method, logPath(r)) // #nosec G706 -- path sanitized

	default:
		// 500 – unexpected infrastructure error (DB, network, etc.).
		// Log the full error for debugging; the client only receives the generic message.
		log.Printf("Internal error: %s %s: %s", r.Method, logPath(r), sanitizeLog(err.Error())) // #nosec G706 -- path and error sanitized
		apierror.WriteJSON(w, http.StatusInternalServerError, "internal server error")
	}
}

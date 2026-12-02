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

package productapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
)

// The filtered reads are POST .../search with a JSON body, like the
// integration API's searches; the plain reads stay GET and take no query
// parameters. The response bodies are the retired service's either way.

// maxSearchBodyBytes caps a search body, as the integration API caps its own.
const maxSearchBodyBytes = 1 << 20

const (
	errMsgInvalidBody  = "Invalid request payload."
	errMsgBodyTooLarge = "Request body too large."
)

// tagFilters is the inclusion / exclusion part of a search body: listing tags
// to keep or drop (legacy ProductService.shouldInclude; see legacyShouldInclude).
type tagFilters struct {
	Inclusion []string `json:"inclusion"`
	Exclusion []string `json:"exclusion"`
}

// normalizeTags trims each tag and drops empty ones; nil when none is left, so
// an empty list means "no filter", as an empty query value did in legacy.
func normalizeTags(in []string) []string {
	var out []string
	for _, t := range in {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// errMsgSearchIsPost is the body of a GET on a search path.
const errMsgSearchIsPost = "This search takes POST with a JSON body."

// searchIsPost answers a GET on a search path with 405 and Allow: POST.
func searchIsPost(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	writeError(w, http.StatusMethodNotAllowed, errMsgSearchIsPost)
}

// requiredFieldMessage is the 400 body for a missing required field.
func requiredFieldMessage(name string) string {
	return "The '" + name + "' field is required."
}

// decodeSearchBody reads one JSON object from the request body into v. An
// empty body is read as {}. It writes the error response and returns false
// when the body is too large (413), is not one JSON object, names a field v
// does not have, or gives a field (or a list element) the value null (400), so
// a misspelt or null field is not silently ignored.
func decodeSearchBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxSearchBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, errMsgBodyTooLarge)
		} else {
			writeError(w, http.StatusBadRequest, errMsgInvalidBody)
		}
		return false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if raw[0] != '{' {
		writeError(w, http.StatusBadRequest, errMsgInvalidBody)
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, errMsgInvalidBody)
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, errMsgInvalidBody) // trailing data
		return false
	}
	// encoding/json accepts null for any field (leaving it unset) and for a
	// list element (an empty string), which would quietly drop a filter. Every
	// search field is a string or a list of strings, so refuse null: a field is
	// either left out or given a value.
	if msg := nullFieldMessage(raw); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return false
	}
	return true
}

// nullFieldMessage names the first field of the (already valid) JSON object
// raw that is null or a list holding null, or returns "" when there is none.
func nullFieldMessage(raw []byte) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return errMsgInvalidBody
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names) // a stable message when several fields are null
	for _, name := range names {
		value := bytes.TrimSpace(fields[name])
		if bytes.Equal(value, []byte("null")) {
			return "The '" + name + "' field must not be null."
		}
		if len(value) > 0 && value[0] == '[' {
			var items []json.RawMessage
			if err := json.Unmarshal(value, &items); err != nil {
				return errMsgInvalidBody
			}
			for _, item := range items {
				if bytes.Equal(bytes.TrimSpace(item), []byte("null")) {
					return "The '" + name + "' field must not contain null."
				}
			}
		}
	}
	return ""
}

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

package repository

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
)

func TestMapUserProfileUpdateError_TimezoneFKIsValidationError(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "23503", ConstraintName: "user_timezone_fkey"}
	got := mapUserProfileUpdateError(fmt.Errorf("wrapped: %w", pgErr))

	var ve *apierror.ValidationError
	if !errors.As(got, &ve) {
		t.Fatalf("want *apierror.ValidationError, got %T: %v", got, got)
	}
	if !strings.Contains(ve.Msg, "timeZone") {
		t.Errorf("message should name the timeZone field, got %q", ve.Msg)
	}
}

func TestMapUserProfileUpdateError_OtherErrorsStayInternal(t *testing.T) {
	cases := map[string]error{
		"other constraint": &pgconn.PgError{Code: "23503", ConstraintName: "some_other_fkey"},
		"other sqlstate":   &pgconn.PgError{Code: "23505", ConstraintName: "user_timezone_fkey"},
		"plain error":      errors.New("connection reset"),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			got := mapUserProfileUpdateError(in)
			var ve *apierror.ValidationError
			if errors.As(got, &ve) {
				t.Fatalf("must not be a ValidationError, got %v", got)
			}
			if !errors.Is(got, in) {
				t.Errorf("original error should stay in the chain, got %v", got)
			}
		})
	}
}

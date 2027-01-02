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

package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestDeploymentTextLength(t *testing.T) {
	cases := []struct {
		name  string
		value string
		ok    bool
	}{
		{"255 characters", strings.Repeat("a", 255), true},
		{"256 characters", strings.Repeat("a", 256), false},
		{"255 multibyte characters", strings.Repeat("é", 255), true},
		{"256 multibyte characters", strings.Repeat("é", 256), false},
		{"excess trailing spaces", strings.Repeat("a", 255) + "   ", true},
		{"excess trailing tab", strings.Repeat("a", 255) + "\t", false},
	}
	check := func(t *testing.T, field string, ok bool, err error) {
		t.Helper()
		var ve *apierror.ValidationError
		if ok && err != nil {
			t.Errorf("%s: unexpected error %v", field, err)
		}
		if !ok && (!errors.As(err, &ve) || ve.Msg != field+" must be at most 255 characters") {
			t.Errorf("%s: error = %v, want a length ValidationError", field, err)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			create := validCreateDeploymentRequest()
			create.Name = tc.value
			check(t, "name", tc.ok, validateCreateDeploymentRequest(&create))

			create = validCreateDeploymentRequest()
			create.Description = tc.value
			check(t, "description", tc.ok, validateCreateDeploymentRequest(&create))

			value := tc.value
			check(t, "name", tc.ok, validateUpdateDeploymentRequest(domain.UpdateDeploymentRequest{ID: testDeploymentUUID, Name: &value}))
			pointer := &value
			check(t, "description", tc.ok, validateUpdateDeploymentRequest(domain.UpdateDeploymentRequest{ID: testDeploymentUUID, Description: &pointer}))
		})
	}
}

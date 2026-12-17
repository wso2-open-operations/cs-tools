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
package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type fakeSmartIncidentReader struct {
	got    *domain.IncidentSmartIncident
	err    error
	called bool
}

func (f *fakeSmartIncidentReader) IncidentSmartIncident(context.Context, string) (*domain.IncidentSmartIncident, error) {
	f.called = true
	return f.got, f.err
}

func TestIncidentSmartIncident(t *testing.T) {
	const id = "11111111-0000-4000-8000-000000000001"
	t.Run("not a UUID", func(t *testing.T) {
		repo := &fakeSmartIncidentReader{}
		_, err := NewSmartIncidentReadService(repo).IncidentSmartIncident(context.Background(), "INC0001")
		var v *apierror.ValidationError
		if !errors.As(err, &v) || repo.called {
			t.Errorf("err = %v, called %v; want a ValidationError before any read", err, repo.called)
		}
	})
	t.Run("no such incident", func(t *testing.T) {
		_, err := NewSmartIncidentReadService(&fakeSmartIncidentReader{}).IncidentSmartIncident(context.Background(), id)
		var nf *apierror.NotFoundError
		if !errors.As(err, &nf) {
			t.Errorf("err = %v, want NotFound", err)
		}
	})
	t.Run("found", func(t *testing.T) {
		want := domain.IncidentSmartIncident{IncidentID: id, PartOf: []domain.SmartIncidentRef{{Number: "INC1"}}}
		got, err := NewSmartIncidentReadService(&fakeSmartIncidentReader{got: &want}).IncidentSmartIncident(context.Background(), " "+id+" ")
		if err != nil || got.IncidentID != id || len(got.PartOf) != 1 {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

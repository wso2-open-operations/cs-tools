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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type recordingIngestRepo struct{ got []domain.Registration }

func (r *recordingIngestRepo) Register(_ context.Context, in domain.Registration,
	_ []domain.OrganizationAttribute) (*domain.IngestResult, error) {
	r.got = append(r.got, in)
	return &domain.IngestResult{Status: "created"}, nil
}

// userId is the owner's WSO2 Cloud UUID. Absent is fine (older feeds); present
// and not a UUID fails that registration, and only that one.
func TestIngestUserIDMustBeAUUID(t *testing.T) {
	repo := &recordingIngestRepo{}
	svc := &ingestService{repo: repo}

	reg := func(userID string) domain.IngestRegistration {
		return domain.IngestRegistration{Registration: domain.Registration{CompanyID: "c-1", UserID: userID}}
	}
	res, err := svc.Register(context.Background(), domain.IngestRegistrationsRequest{
		Registrations: []domain.IngestRegistration{
			reg(""),
			reg(" 019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a5b "),
			reg("moesif-user-42"),
		},
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if res.Accepted != 2 || res.Failed != 1 {
		t.Fatalf("accepted %d, failed %d; want 2 and 1", res.Accepted, res.Failed)
	}
	if !strings.Contains(res.Results[2].Message, "userId") {
		t.Errorf("the refusal does not name userId: %q", res.Results[2].Message)
	}
	if len(repo.got) != 2 || repo.got[1].UserID != "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a5b" {
		t.Errorf("repository saw %+v; want the empty and the trimmed UUID only", repo.got)
	}
}

type failingIngestRepo struct{ err error }

func (r failingIngestRepo) Register(context.Context, domain.Registration,
	[]domain.OrganizationAttribute) (*domain.IngestResult, error) {
	return nil, r.err
}

// A storage failure carries driver text, ids and names; the caller must get a
// fixed message, while a validation refusal stays readable.
func TestIngestFailureMessageIsSanitised(t *testing.T) {
	svc := &ingestService{repo: failingIngestRepo{err: errors.New(
		`insert plg_organization: ERROR: duplicate key (organization_name)=(Acme Corp) SQLSTATE 23505`)}}
	res, err := svc.Register(context.Background(), domain.IngestRegistrationsRequest{
		Registrations: []domain.IngestRegistration{
			{Registration: domain.Registration{CompanyID: "c-1"}},
			{Registration: domain.Registration{CompanyID: "c-2", UserID: "not-a-uuid"}},
		},
	})
	if err != nil || res.Failed != 2 {
		t.Fatalf("err %v, failed %d; want nil and 2", err, res.Failed)
	}
	for _, leak := range []string{"SQLSTATE", "Acme", "duplicate", "plg_organization"} {
		if strings.Contains(res.Results[0].Message, leak) {
			t.Errorf("storage failure message leaks %q: %q", leak, res.Results[0].Message)
		}
	}
	if res.Results[0].Message == "" {
		t.Error("storage failure message is empty")
	}
	if !strings.Contains(res.Results[1].Message, "userId") {
		t.Errorf("validation message not readable: %q", res.Results[1].Message)
	}
}

// The two conflict refusals come from the repository as validation errors; they
// are returned verbatim, so they must carry no company id and no name.
func TestIngestConflictMessagesCarryNoIdentifiers(t *testing.T) {
	for _, msg := range []string{
		"company id is already registered under a different organisation name",
		"organisation name is already registered under a different company id",
	} {
		svc := &ingestService{repo: failingIngestRepo{err: &apierror.ValidationError{Msg: msg}}}
		res, err := svc.Register(context.Background(), domain.IngestRegistrationsRequest{
			Registrations: []domain.IngestRegistration{
				{Registration: domain.Registration{CompanyID: "company-xyz-123", OrganizationName: "Acme Corp"}},
			},
		})
		if err != nil || res.Failed != 1 {
			t.Fatalf("err %v, failed %d; want nil and 1", err, res.Failed)
		}
		got := res.Results[0].Message
		if got != msg {
			t.Errorf("message %q, want %q", got, msg)
		}
		for _, leak := range []string{"company-xyz-123", "Acme"} {
			if strings.Contains(got, leak) {
				t.Errorf("message leaks %q: %q", leak, got)
			}
		}
	}
}

// The product-activation fields only make sense together, on a Cloud registration.
func TestIngestRefusesInconsistentActivationFields(t *testing.T) {
	repo := &recordingIngestRepo{}
	svc := &ingestService{repo: repo}
	reg := func(r domain.Registration) domain.IngestRegistration {
		return domain.IngestRegistration{Registration: r}
	}
	res, err := svc.Register(context.Background(), domain.IngestRegistrationsRequest{Registrations: []domain.IngestRegistration{
		reg(domain.Registration{CompanyID: "c-1", InitiatingProduct: "api-platform", ExistingOrganizationOnly: true, ActivationTrialDays: 30}), // fine
		reg(domain.Registration{CompanyID: "c-2", ExistingOrganizationOnly: true}),                                                             // no product
		reg(domain.Registration{CompanyID: "c-3", InitiatingProduct: "api-platform", ActivationTrialDays: 30}),                                 // trial without the flag
		reg(domain.Registration{CompanyID: "c-4", InitiatingProduct: "api-platform", ExistingOrganizationOnly: true, ActivationTrialDays: -1}), // negative
	}})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if res.Accepted != 1 || res.Failed != 3 || len(repo.got) != 1 || repo.got[0].CompanyID != "c-1" {
		t.Errorf("accepted %d, failed %d, repository saw %+v; want only the consistent one", res.Accepted, res.Failed, repo.got)
	}
}

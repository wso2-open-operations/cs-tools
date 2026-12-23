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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

const (
	testSFAccount15 = "001000000000001"
	testSFAccount18 = "001000000000001AAA"
	testCloudOrgID  = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"
	testSFProject15 = "a0P000000000001"
	testSFProject18 = "a0P000000000001EAA"
)

// fakeWCRSalesforce stands in for Sales Entity.
type fakeWCRSalesforce struct {
	org        *salesentity.Organization
	findOrgErr error
	customer   *salesentity.Customer
	opps       []salesentity.Opportunity
	// oppsByAccount, when it names an account, is that account's active opportunities instead of opps.
	oppsByAccount map[string][]salesentity.Opportunity
	oppsErr       error
	projects      []salesentity.Project
	// accountOrgs are the org records under the account (each may name a project).
	accountOrgs []salesentity.Organization
	linkErr     error
	links       []salesentity.LinkOrganizationInput
	linkCorr    string
	// onLink runs during LinkOrganization, to change state while a link is in flight.
	onLink func()
}

func (f *fakeWCRSalesforce) FindOrganization(context.Context, string) (salesentity.Organization, bool, error) {
	if f.findOrgErr != nil {
		return salesentity.Organization{}, false, f.findOrgErr
	}
	if f.org == nil {
		return salesentity.Organization{}, false, nil
	}
	return *f.org, true, nil
}

func (f *fakeWCRSalesforce) FindCustomer(context.Context, string) (salesentity.Customer, bool, error) {
	if f.customer == nil {
		return salesentity.Customer{}, false, nil
	}
	return *f.customer, true, nil
}

func (f *fakeWCRSalesforce) ActiveOpportunities(_ context.Context, accountID string, _ int) ([]salesentity.Opportunity, error) {
	if f.oppsErr != nil {
		return nil, f.oppsErr
	}
	if opps, ok := f.oppsByAccount[accountID]; ok {
		return opps, nil
	}
	return f.opps, nil
}

func (f *fakeWCRSalesforce) AccountProjects(context.Context, string, int) ([]salesentity.Project, error) {
	return f.projects, nil
}

func (f *fakeWCRSalesforce) AccountOrganizations(context.Context, string, int) ([]salesentity.Organization, error) {
	return f.accountOrgs, nil
}

func (f *fakeWCRSalesforce) LinkOrganization(_ context.Context, in salesentity.LinkOrganizationInput, corr string) (salesentity.Organization, error) {
	f.links = append(f.links, in)
	f.linkCorr = corr
	if f.onLink != nil {
		f.onLink()
	}
	return salesentity.Organization{ID: "a0X1"}, f.linkErr
}

// subscribedSF is an account with one active opportunity.
func subscribedSF() *fakeWCRSalesforce {
	return &fakeWCRSalesforce{
		customer: &salesentity.Customer{ID: testSFAccount18, Name: strp("Acme")},
		opps:     []salesentity.Opportunity{{ID: "006A", Name: strp("Acme 2027"), SupportAccountEndDateRollUp: strp("2027-06-30")}},
		projects: []salesentity.Project{{ID: testSFProject18, Name: strp("Acme Cloud Support"), Key: strp("ACMECLOUD"), CustomerID: strp(testSFAccount18)}},
	}
}

func customerUpgrade(change func(*domain.CreateWSO2CloudRequestRequest)) domain.CreateWSO2CloudRequestRequest {
	return withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) {
		r.UpgradeKind = kindp(domain.WSO2CloudUpgradeCustomer)
		r.SalesforceAccountID = strp(testSFAccount15)
		r.SalesforceProjectID = strp(testSFProject15)
		r.Region = strp("eu")
		if change != nil {
			change(r)
		}
	})
}

func TestWSO2CloudRequestService_UpgradeKindValidation(t *testing.T) {
	cases := []struct {
		name    string
		req     domain.CreateWSO2CloudRequestRequest
		wantErr string
	}{
		{"no kind", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.UpgradeKind = nil }), "upgradeKind is required"},
		{"unknown kind", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.UpgradeKind = kindp("partner") }), "not a valid upgrade kind"},
		{"customer without an account", customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SalesforceAccountID = strp(" ") }), "salesforceAccountId is required"},
		{"not an Account id", customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SalesforceAccountID = strp("006000000000001") }), "must be a Salesforce Account Id"},
		{"customer without a region", customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.Region = nil }), "region is required"},
		{"internal without a region", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.Region = nil }), "region is required"},
		{"internal with an unknown region", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.Region = strp("apac") }), "not a valid WSO2 Cloud region"},
		{"unknown region", customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.Region = strp("apac") }), "not a valid WSO2 Cloud region"},
		{"internal with an account", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SalesforceAccountID = strp(testSFAccount15) }), "only accepted on a customer upgrade"},
		{"internal with a project", withUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SalesforceProjectID = strp(testSFProject15) }), "salesforceProjectId is only accepted on a customer upgrade"},
		{"customer without a project", customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SalesforceProjectID = strp(" ") }), "salesforceProjectId is required"},
		{"not a Salesforce Id", customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.SalesforceProjectID = strp("a0P-1") }), "must be a Salesforce Id"},
		{"project on another type", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestDeleteOrganization, TargetID: testCloudOrgID, SalesforceProjectID: strp(testSFProject15)}, "only accepted on an upgrade_organization request"},
		{"kind on another type", domain.CreateWSO2CloudRequestRequest{Type: domain.WSO2CloudRequestDeleteOrganization, TargetID: testCloudOrgID, UpgradeKind: kindp(domain.WSO2CloudUpgradeInternal)}, "only accepted on an upgrade_organization request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeWCRRepo{}
			sf := subscribedSF()
			svc := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient)
			_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), tc.req)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, tc.wantErr) {
				t.Fatalf("got %v, want a ValidationError containing %q", err, tc.wantErr)
			}
			if len(repo.created) != 0 {
				t.Fatal("a refused request reached the repository")
			}
		})
	}
}

func TestWSO2CloudRequestService_CreateCustomerUpgrade(t *testing.T) {
	t.Run("checked, stored with the 18-character id and a lower-case region", func(t *testing.T) {
		repo := &fakeWCRRepo{}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, subscribedSF(), testWCRCSMClient)
		if _, err := svc.Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) { r.Region = strp(" EU ") })); err != nil {
			t.Fatal(err)
		}
		got := repo.created[0]
		if *got.UpgradeKind != domain.WSO2CloudUpgradeCustomer || *got.SalesforceAccountID != testSFAccount18 ||
			*got.SalesforceProjectID != testSFProject18 || *got.Region != "eu" {
			t.Fatalf("stored %+v", got)
		}
	})
	t.Run("no active subscription is a 409 with its code", func(t *testing.T) {
		repo := &fakeWCRRepo{}
		sf := subscribedSF()
		sf.opps = nil
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient)
		_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(nil))
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || ce.Code != apierror.CodeWSO2CloudNoSubscription {
			t.Fatalf("got %v, want a ConflictError %s", err, apierror.CodeWSO2CloudNoSubscription)
		}
		if len(repo.created) != 0 {
			t.Fatal("stored without a subscription")
		}
	})
	t.Run("a project that is not the account's is a 400", func(t *testing.T) {
		repo := &fakeWCRRepo{}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, subscribedSF(), testWCRCSMClient)
		_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(func(r *domain.CreateWSO2CloudRequestRequest) {
			r.SalesforceProjectID = strp("a0P000000000009")
		}))
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "not a project of this Salesforce account") || len(repo.created) != 0 {
			t.Fatalf("got %v, stored %d", err, len(repo.created))
		}
	})
	t.Run("a project linked to another org is a 409 with its code", func(t *testing.T) {
		repo := &fakeWCRRepo{}
		sf := subscribedSF()
		sf.accountOrgs = []salesentity.Organization{{ID: "a0X9", OrganizationID: strp("11111111-2222-4333-8444-555555555555"), Handle: strp("other"), ProjectID: strp(testSFProject15)}}
		_, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(nil))
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) || ce.Code != apierror.CodeWSO2CloudProjectTaken || len(repo.created) != 0 {
			t.Fatalf("got %v, stored %d", err, len(repo.created))
		}
	})
	t.Run("a project already linked to this org can be named again", func(t *testing.T) {
		repo := &fakeWCRRepo{}
		sf := subscribedSF()
		req := customerUpgrade(nil)
		sf.accountOrgs = []salesentity.Organization{{ID: "a0X1", OrganizationID: strp(strings.ToUpper(req.TargetID)), ProjectID: strp(testSFProject18)}}
		if _, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).Create(wcrUserCtx("engineer@wso2.com"), req); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("an unknown account is a 400", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, &fakeWCRSalesforce{}, testWCRCSMClient)
		_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(nil))
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "no account") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("without Salesforce a customer upgrade is unavailable, an internal one still works", func(t *testing.T) {
		repo := &fakeWCRRepo{}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		_, err := svc.Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(nil))
		var su *apierror.ServiceUnavailableError
		if !errors.As(err, &su) {
			t.Fatalf("got %v, want a ServiceUnavailableError", err)
		}
		if _, err := svc.Create(wcrUserCtx("engineer@wso2.com"), wcrUpgrade()); err != nil {
			t.Fatalf("internal upgrade: %v", err)
		}
	})
}

func TestWSO2CloudRequestService_SalesforceOrganization(t *testing.T) {
	t.Run("no record", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, &fakeWCRSalesforce{}, testWCRCSMClient)
		got, err := svc.SalesforceOrganization(wcrUserCtx("e@wso2.com"), testCloudOrgID)
		if err != nil || got.Record != nil || got.Account != nil {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("record under a subscribed account", func(t *testing.T) {
		sf := subscribedSF()
		sf.org = &salesentity.Organization{ID: "a0X1", Handle: strp("acme"), Region: strp("eu"), CustomerID: strp(testSFAccount18)}
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, sf, testWCRCSMClient)
		got, err := svc.SalesforceOrganization(wcrUserCtx("e@wso2.com"), testCloudOrgID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Record == nil || got.Record.ID != "a0X1" || got.Account == nil || !got.Account.HasActiveSubscription ||
			len(got.Account.ActiveOpportunities) != 1 || *got.Account.ActiveOpportunities[0].EndDate != "2027-06-30" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("not a UUID", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, &fakeWCRSalesforce{}, testWCRCSMClient)
		var ve *apierror.ValidationError
		if _, err := svc.SalesforceOrganization(wcrUserCtx("e@wso2.com"), "acme"); !errors.As(err, &ve) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("internal callers only", func(t *testing.T) {
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, customerAccess{}, &fakeWCRSalesforce{}, testWCRCSMClient)
		var fe *apierror.ForbiddenError
		if _, err := svc.SalesforceOrganization(wcrUserCtx("e@example.com"), testCloudOrgID); !errors.As(err, &fe) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestWSO2CloudRequestService_SalesforceAccount(t *testing.T) {
	svc := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, subscribedSF(), testWCRCSMClient)
	got, err := svc.SalesforceAccount(wcrUserCtx("e@wso2.com"), " "+testSFAccount15+" ")
	if err != nil || got.ID != testSFAccount18 || !got.HasActiveSubscription {
		t.Fatalf("got %+v, %v", got, err)
	}
	var ve *apierror.ValidationError
	if _, err := svc.SalesforceAccount(wcrUserCtx("e@wso2.com"), "x' OR 1=1"); !errors.As(err, &ve) {
		t.Fatalf("bad id: got %v", err)
	}
	if len(got.Projects) != 1 || got.Projects[0].ID != testSFProject18 || got.Projects[0].Organization != nil {
		t.Fatalf("projects %+v", got.Projects)
	}
	linked := subscribedSF()
	linked.accountOrgs = []salesentity.Organization{
		{ID: "a0X8", OrganizationID: strp("AAAAAAAA-2222-4333-8444-555555555555"), Handle: strp("acme-prod"), ProjectID: strp(testSFProject15)},
		{ID: "a0X9", OrganizationID: strp("bbbbbbbb-2222-4333-8444-555555555555")}, // under the account, no project
	}
	got, err = NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, linked, testWCRCSMClient).SalesforceAccount(wcrUserCtx("e@wso2.com"), testSFAccount18)
	if err != nil || got.Projects[0].Organization == nil || got.Projects[0].Organization.OrganizationID != "aaaaaaaa-2222-4333-8444-555555555555" ||
		*got.Projects[0].Organization.Handle != "acme-prod" {
		t.Fatalf("linked project: %+v, %v", got.Projects, err)
	}
	// A full page of org records may hide the org linked to a project, so no project is offered as free.
	full := subscribedSF()
	for i := 0; i < wso2CloudAccountProjectLimit; i++ {
		full.accountOrgs = append(full.accountOrgs, salesentity.Organization{ID: fmt.Sprintf("a0X%d", i)})
	}
	var ce *apierror.ConflictError
	if _, err := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, full, testWCRCSMClient).SalesforceAccount(wcrUserCtx("e@wso2.com"), testSFAccount18); !errors.As(err, &ce) {
		t.Fatalf("a full page of org records: got %v, want a ConflictError", err)
	}
	none := NewWSO2CloudRequestService(&fakeWCRRepo{}, internalAccess{}, &fakeWCRSalesforce{}, testWCRCSMClient)
	var nf *apierror.NotFoundError
	if _, err := none.SalesforceAccount(wcrUserCtx("e@wso2.com"), testSFAccount15); !errors.As(err, &nf) {
		t.Fatalf("unknown: got %v", err)
	}
}

// storedCustomerUpgrade is an approved customer upgrade.
func storedCustomerUpgrade() *domain.WSO2CloudRequest {
	return &domain.WSO2CloudRequest{
		ID: testWCRID, Number: "WCR0000007", Type: domain.WSO2CloudRequestUpgradeOrganization,
		TargetID: strings.ToUpper(testCloudOrgID), Status: domain.WSO2CloudRequestApproved,
		UpgradeKind: kindp(domain.WSO2CloudUpgradeCustomer), SalesforceAccountID: strp(testSFAccount18),
		SalesforceProjectID: strp(testSFProject18), Region: strp("eu"), RequestedBy: "a@wso2.com",
	}
}

func TestWSO2CloudRequestService_RequestSalesforceAccount(t *testing.T) {
	sf := subscribedSF()
	svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: storedCustomerUpgrade()}, internalAccess{}, sf, testWCRCSMClient)
	got, err := svc.RequestSalesforceAccount(wcrUserCtx("e@wso2.com"), testWCRID)
	if err != nil || !got.HasActiveSubscription {
		t.Fatalf("got %+v, %v", got, err)
	}
	sf.opps = nil
	got, err = svc.RequestSalesforceAccount(wcrUserCtx("e@wso2.com"), testWCRID)
	if err != nil || got.HasActiveSubscription {
		t.Fatalf("lapsed: got %+v, %v", got, err)
	}
	internal := storedCustomerUpgrade()
	internal.UpgradeKind, internal.SalesforceAccountID, internal.Region = kindp(domain.WSO2CloudUpgradeInternal), nil, nil
	svc = NewWSO2CloudRequestService(&fakeWCRRepo{stored: internal}, internalAccess{}, sf, testWCRCSMClient)
	var ve *apierror.ValidationError
	if _, err := svc.RequestSalesforceAccount(wcrUserCtx("e@wso2.com"), testWCRID); !errors.As(err, &ve) {
		t.Fatalf("internal: got %v", err)
	}
}

func TestWSO2CloudRequestService_LinkSalesforce(t *testing.T) {
	t.Run("links with the org's handle and region under the account and its project", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
		sf := subscribedSF()
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient)
		got, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme")
		if err != nil {
			t.Fatal(err)
		}
		want := salesentity.LinkOrganizationInput{OrganizationID: testCloudOrgID, Handle: "acme", Region: "eu", CustomerID: testSFAccount18, ProjectID: testSFProject18}
		if len(sf.links) != 1 || sf.links[0] != want || sf.linkCorr != "WCR0000007" {
			t.Fatalf("link %+v corr %q", sf.links, sf.linkCorr)
		}
		if *got.SalesforceLinkStatus != domain.WSO2CloudSalesforceLinked || got.SalesforceLinkError != nil {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("trims the handle the caller read", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
		sf := subscribedSF()
		if _, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "  acme \t"); err != nil {
			t.Fatal(err)
		}
		if len(sf.links) != 1 || sf.links[0].Handle != "acme" {
			t.Fatalf("link %+v", sf.links)
		}
	})
	t.Run("no handle records a failed link without calling Salesforce", func(t *testing.T) {
		for _, handle := range []string{"", "   "} {
			repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
			sf := subscribedSF()
			got, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, handle)
			if err != nil {
				t.Fatal(err)
			}
			if len(sf.links) != 0 {
				t.Fatalf("called Salesforce: %+v", sf.links)
			}
			if *got.SalesforceLinkStatus != domain.WSO2CloudSalesforceFailed || got.SalesforceLinkError == nil || *got.SalesforceLinkError != wso2CloudNoHandleReason {
				t.Fatalf("got %+v", got)
			}
		}
	})
	t.Run("refuses a handle that is too long or holds a NUL", func(t *testing.T) {
		for name, handle := range map[string]string{"too long": strings.Repeat("a", maxWSO2CloudHandleLength+1), "NUL": "ac\x00me"} {
			repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
			sf := subscribedSF()
			_, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, handle)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) || len(sf.links) != 0 || repo.stored.SalesforceLinkStatus != nil {
				t.Fatalf("%s: err %v links %+v", name, err, sf.links)
			}
		}
	})
	t.Run("moves the record only from an account with no active subscription", func(t *testing.T) {
		const defaultAccount, payingAccount = "001000000000009AAA", "001000000000008AAA"
		paying := []salesentity.Opportunity{{ID: "006B"}}
		cases := []struct {
			name     string
			org      *salesentity.Organization
			findErr  error
			oppsErr  error
			wantMove bool
		}{
			{"under a default account with no subscription", &salesentity.Organization{CustomerID: strp(defaultAccount)}, nil, nil, true},
			{"under another account with a subscription", &salesentity.Organization{CustomerID: strp(payingAccount)}, nil, nil, false},
			{"already under the request's account (15-character id)", &salesentity.Organization{CustomerID: strp(testSFAccount15)}, nil, nil, false},
			{"no record yet", nil, nil, nil, false},
			{"a record under no account", &salesentity.Organization{}, nil, nil, false},
			{"the record cannot be read", nil, errors.New("salesentity down"), nil, false},
			{"the current account's subscription cannot be read", &salesentity.Organization{CustomerID: strp(defaultAccount)}, nil, errors.New("salesentity down"), false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sf := subscribedSF()
				sf.org, sf.findOrgErr, sf.oppsErr = tc.org, tc.findErr, tc.oppsErr
				sf.oppsByAccount = map[string][]salesentity.Opportunity{defaultAccount: nil, payingAccount: paying}
				svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: storedCustomerUpgrade()}, internalAccess{}, sf, testWCRCSMClient)
				if _, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme"); err != nil {
					t.Fatal(err)
				}
				if len(sf.links) != 1 || sf.links[0].AllowMove != tc.wantMove || sf.linkCorr != "WCR0000007" {
					t.Fatalf("link %+v corr %q, want allowMove %v", sf.links, sf.linkCorr, tc.wantMove)
				}
			})
		}
	})
	t.Run("an upgrade raised before projects were recorded links the account only", func(t *testing.T) {
		stored := storedCustomerUpgrade()
		stored.SalesforceProjectID = nil
		sf := subscribedSF()
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: stored}, internalAccess{}, sf, testWCRCSMClient)
		if _, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme"); err != nil {
			t.Fatal(err)
		}
		if len(sf.links) != 1 || sf.links[0].ProjectID != "" {
			t.Fatalf("link %+v", sf.links)
		}
	})
	t.Run("a project already linked elsewhere is a failed link that names the project", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
		sf := subscribedSF()
		sf.linkErr = &salesentity.LinkRefusedError{Status: 409, Code: "PROJECT_HAS_ORG"}
		got, err := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient).LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme")
		if err != nil {
			t.Fatal(err)
		}
		if *got.SalesforceLinkStatus != domain.WSO2CloudSalesforceFailed || !strings.Contains(*got.SalesforceLinkError, "project is already linked to another organization") {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a refusal is recorded as a failed link with a reason", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: storedCustomerUpgrade()}
		sf := subscribedSF()
		sf.linkErr = &salesentity.LinkRefusedError{Status: 409, Code: "ORG_OTHER_ACCOUNT"}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient)
		got, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme")
		if err != nil {
			t.Fatal(err)
		}
		if *got.SalesforceLinkStatus != domain.WSO2CloudSalesforceFailed || !strings.Contains(*got.SalesforceLinkError, "under another account") {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("an unreachable Salesforce is a failed link too", func(t *testing.T) {
		sf := subscribedSF()
		sf.linkErr = &apierror.ServiceUnavailableError{Msg: "salesentity: organization link returned 502"}
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: storedCustomerUpgrade()}, internalAccess{}, sf, testWCRCSMClient)
		got, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme")
		if err != nil || *got.SalesforceLinkStatus != domain.WSO2CloudSalesforceFailed || !strings.Contains(*got.SalesforceLinkError, "could not be reached") {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("an odd code is not quoted", func(t *testing.T) {
		sf := subscribedSF()
		sf.linkErr = &salesentity.LinkRefusedError{Status: 400, Code: "<script>"}
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: storedCustomerUpgrade()}, internalAccess{}, sf, testWCRCSMClient)
		got, _ := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme")
		if *got.SalesforceLinkError != "Salesforce refused the link." {
			t.Fatalf("got %q", *got.SalesforceLinkError)
		}
	})
	t.Run("already linked is not linked again", func(t *testing.T) {
		stored := storedCustomerUpgrade()
		linked := domain.WSO2CloudSalesforceLinked
		stored.SalesforceLinkStatus = &linked
		sf := subscribedSF()
		repo := &fakeWCRRepo{stored: stored}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, sf, testWCRCSMClient)
		if _, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme"); err != nil {
			t.Fatal(err)
		}
		if len(sf.links) != 0 || len(repo.linkArgs) != 0 {
			t.Fatal("linked again")
		}
	})
	t.Run("a pending request is not linked", func(t *testing.T) {
		stored := storedCustomerUpgrade()
		stored.Status = domain.WSO2CloudRequestPending
		sf := subscribedSF()
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: stored}, internalAccess{}, sf, testWCRCSMClient)
		var ce *apierror.ConflictError
		if _, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme"); !errors.As(err, &ce) || len(sf.links) != 0 {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("an internal upgrade is not linked", func(t *testing.T) {
		stored := storedCustomerUpgrade()
		stored.UpgradeKind, stored.SalesforceAccountID, stored.Region = kindp(domain.WSO2CloudUpgradeInternal), nil, nil
		sf := subscribedSF()
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: stored}, internalAccess{}, sf, testWCRCSMClient)
		var ve *apierror.ValidationError
		if _, err := svc.LinkSalesforce(wcrUserCtx("approver@wso2.com"), testWCRID, "acme"); !errors.As(err, &ve) || len(sf.links) != 0 {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("needs a person", func(t *testing.T) {
		sf := subscribedSF()
		svc := NewWSO2CloudRequestService(&fakeWCRRepo{stored: storedCustomerUpgrade()}, internalAccess{}, sf, testWCRCSMClient)
		var ue *apierror.UnauthorizedError
		if _, err := svc.LinkSalesforce(context.Background(), testWCRID, "acme"); !errors.As(err, &ue) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestWSO2CloudRequestService_CustomerUpgradeNeedsNoApproval(t *testing.T) {
	pendingCustomer := func() *domain.WSO2CloudRequest {
		r := storedCustomerUpgrade()
		r.Status = domain.WSO2CloudRequestPending
		return r
	}
	t.Run("its requester may approve it", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: withClaim(pendingCustomer(), "A@wso2.com", time.Minute)}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		if _, err := svc.Resolve(wcrUserCtx("A@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved}); err != nil {
			t.Fatal(err)
		}
		if repo.resolveArgs == nil || repo.resolveArgs[2] != "A@wso2.com" {
			t.Fatalf("resolve args %v", repo.resolveArgs)
		}
	})
	t.Run("but may not reject it", func(t *testing.T) {
		repo := &fakeWCRRepo{stored: pendingCustomer()}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		var fe *apierror.ForbiddenError
		if _, err := svc.Resolve(wcrUserCtx("a@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestRejected, Remark: strp("no")}); !errors.As(err, &fe) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("an internal upgrade still needs someone else", func(t *testing.T) {
		stored := pendingCustomer()
		stored.UpgradeKind, stored.SalesforceAccountID, stored.Region = kindp(domain.WSO2CloudUpgradeInternal), nil, nil
		repo := &fakeWCRRepo{stored: stored}
		svc := NewWSO2CloudRequestService(repo, internalAccess{}, nil, testWCRCSMClient)
		var fe *apierror.ForbiddenError
		if _, err := svc.Resolve(wcrUserCtx("a@wso2.com"), testWCRID, domain.ResolveWSO2CloudRequestRequest{Status: domain.WSO2CloudRequestApproved}); !errors.As(err, &fe) {
			t.Fatalf("got %v", err)
		}
	})
}

// TestWSO2CloudRequestService_CustomerUpgradeLinkable pins the checks that a customer upgrade's Salesforce link can
// still be made, run when it is raised and again when it is claimed, so a link that would be refused is caught before
// WSO2 Cloud changes rather than after.
func TestWSO2CloudRequestService_CustomerUpgradeLinkable(t *testing.T) {
	const otherAccount = "001000000000009AAA"
	otherProject := strp("a0P000000000009EAA")
	cases := []struct {
		name     string
		booked   bool
		org      *salesentity.Organization
		otherSub bool
		wantCode string // "" for allowed; "conflict" for a ConflictError with no code
	}{
		{"a free project and no org record", false, nil, false, ""},
		{"another org's upgrade already names the project", true, nil, false, apierror.CodeWSO2CloudProjectTaken},
		{"the org's record is linked to another project", false, &salesentity.Organization{ProjectID: otherProject, CustomerID: strp(testSFAccount18)}, false, "conflict"},
		{"the org's record is under another account with a subscription", false, &salesentity.Organization{CustomerID: strp(otherAccount)}, true, "conflict"},
		{"the org's record is under another account with none (it will be moved)", false, &salesentity.Organization{CustomerID: strp(otherAccount)}, false, ""},
		{"the org's record is already on this account and project", false, &salesentity.Organization{CustomerID: strp(testSFAccount18), ProjectID: strp(testSFProject18)}, false, ""},
	}
	sfFor := func(org *salesentity.Organization, otherSub bool) *fakeWCRSalesforce {
		sf := subscribedSF()
		sf.org = org
		sf.oppsByAccount = map[string][]salesentity.Opportunity{otherAccount: nil}
		if otherSub {
			sf.oppsByAccount[otherAccount] = []salesentity.Opportunity{{ID: "006B"}}
		}
		return sf
	}
	check := func(t *testing.T, err error, want string) {
		t.Helper()
		var ce *apierror.ConflictError
		switch {
		case want == "" && err != nil:
			t.Fatalf("got %v, want it allowed", err)
		case want != "" && !errors.As(err, &ce):
			t.Fatalf("got %v, want a ConflictError", err)
		case want != "" && want != "conflict" && ce.Code != want:
			t.Fatalf("code = %q, want %q", ce.Code, want)
		}
	}
	for _, c := range cases {
		t.Run("raise: "+c.name, func(t *testing.T) {
			repo := &fakeWCRRepo{projectBooked: c.booked}
			_, err := NewWSO2CloudRequestService(repo, internalAccess{}, sfFor(c.org, c.otherSub), testWCRCSMClient).
				Create(wcrUserCtx("engineer@wso2.com"), customerUpgrade(nil))
			check(t, err, c.wantCode)
			if c.wantCode != "" && len(repo.created) != 0 {
				t.Fatal("a refused request was stored")
			}
			if repo.bookingArgs == nil || repo.bookingArgs[0] != testSFProject18 || repo.bookingArgs[2] != "" {
				t.Fatalf("booking asked %v, want the 18-character project and no request to leave out", repo.bookingArgs)
			}
		})
		t.Run("claim: "+c.name, func(t *testing.T) {
			stored := storedCustomerUpgrade()
			stored.Status = domain.WSO2CloudRequestPending
			repo := &fakeWCRRepo{stored: stored, projectBooked: c.booked}
			_, err := NewWSO2CloudRequestService(repo, internalAccess{}, sfFor(c.org, c.otherSub), testWCRCSMClient).
				Claim(wcrUserCtx("approver@wso2.com"), testWCRID)
			check(t, err, c.wantCode)
			if c.wantCode != "" && repo.claimArgs != nil {
				t.Fatal("a refused request was claimed")
			}
			if repo.bookingArgs == nil || repo.bookingArgs[2] != testWCRID {
				t.Fatalf("booking asked %v, want this request left out", repo.bookingArgs)
			}
		})
	}
}

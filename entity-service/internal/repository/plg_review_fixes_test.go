package repository

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// A Cloud signup makes an id-only organisation; a later Moesif event with a
// name and email for the same company names that same row and keeps its owner.
// A name another organisation already holds is refused without a second row.
func TestAdoptCloudOrganizationNamesTheSameRow(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewIngestRepository(pool)
	const owner = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a6a"
	const otherUser = "119a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a6a"

	cloud, err := repo.Register(ctx, domain.Registration{
		CompanyID: "adopt-co-1", UserID: owner, InitiatingProduct: "api-platform"}, nil)
	if err != nil {
		t.Fatalf("cloud signup: %v", err)
	}
	if _, err := repo.Register(ctx, domain.Registration{
		CompanyID: "adopt-co-1", UserID: otherUser, InitiatedPlatform: "IAM",
		OrganizationName: "Adopt Org One", RegisteredEmail: "adopt1@example.com"}, nil); err != nil {
		t.Fatalf("moesif event: %v", err)
	}
	var (
		count     int
		id        string
		name      *string
		hasPerson bool
		ownerID   *string
	)
	if err := pool.QueryRow(ctx, `
		SELECT count(*) OVER (), id::TEXT, organization_name, registered_user IS NOT NULL, owner_user_id::TEXT
		FROM   plg_organization WHERE moesif_company_id = 'adopt-co-1'`).Scan(&count, &id, &name, &hasPerson, &ownerID); err != nil {
		t.Fatalf("read organisation: %v", err)
	}
	if count != 1 || id != cloud.OrganizationID || name == nil || *name != "Adopt Org One" || !hasPerson ||
		ownerID == nil || *ownerID != owner {
		t.Errorf("rows=%d id=%s (want %s) name=%v person=%v owner=%v; want one row, named, with its registrant, owner kept",
			count, id, cloud.OrganizationID, name, hasPerson, ownerID)
	}

	// A name already held by another organisation is refused.
	if _, err := repo.Register(ctx, domain.Registration{
		CompanyID: "adopt-taken-co", InitiatedPlatform: "IAM",
		OrganizationName: "Adopt Taken Org", RegisteredEmail: "taken@example.com"}, nil); err != nil {
		t.Fatalf("holder of the name: %v", err)
	}
	if _, err := repo.Register(ctx, domain.Registration{
		CompanyID: "adopt-co-2", UserID: owner, InitiatingProduct: "api-platform"}, nil); err != nil {
		t.Fatalf("second cloud signup: %v", err)
	}
	_, err = repo.Register(ctx, domain.Registration{
		CompanyID: "adopt-co-2", InitiatedPlatform: "IAM",
		OrganizationName: "Adopt Taken Org", RegisteredEmail: "adopt2@example.com"}, nil)
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("taken name: err = %v, want a validation error", err)
	}
	for _, leak := range []string{"adopt-co-2", "Adopt Taken Org"} {
		if strings.Contains(ve.Msg, leak) {
			t.Errorf("refusal leaks %q: %q", leak, ve.Msg)
		}
	}
	var rows, named int
	if err := pool.QueryRow(ctx, `
		SELECT count(*), count(organization_name) FROM plg_organization
		WHERE  moesif_company_id = 'adopt-co-2' OR organization_name = 'Adopt Taken Org'`).Scan(&rows, &named); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 2 || named != 1 {
		t.Errorf("rows=%d named=%d; want the unnamed cloud row and the holder only", rows, named)
	}
}

// An id-only organisation has nothing to inherit from; a named one with no
// country borrows its registrant's other organisations' country.
func TestFieldsInheritedIsFalseForAnIdOnlyOrganization(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewIngestRepository(pool)

	idOnly, err := repo.Register(ctx, domain.Registration{
		CompanyID: "inherit-cloud-co", UserID: "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a6b", InitiatingProduct: "api-platform"}, nil)
	if err != nil {
		t.Fatalf("cloud signup: %v", err)
	}
	named, err := repo.Register(ctx, domain.Registration{
		CompanyID: "inherit-named-co", InitiatedPlatform: "IAM",
		OrganizationName: "Inherit Named Org", RegisteredEmail: "inherit@example.com"}, nil)
	if err != nil {
		t.Fatalf("named registration: %v", err)
	}

	orgs := NewOrganizationRepository(pool)
	for _, c := range []struct {
		id   string
		want bool
	}{{idOnly.OrganizationID, false}, {named.OrganizationID, true}} {
		d, err := orgs.Get(ctx, c.id)
		if err != nil {
			t.Fatalf("get %s: %v", c.id, err)
		}
		if d.FieldsInherited != c.want {
			t.Errorf("organisation %s: FieldsInherited = %v, want %v", c.id, d.FieldsInherited, c.want)
		}
	}
}

// After the job read the queue, an engineer re-classified the email: an
// excluding Apply must notice, write nothing and leave the pairing in REGISTRATION.
func TestApplyIsStaleWhenAnEngineerReclassifiedTheEmail(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewValidationRepository(pool)

	for i, c := range []struct {
		company, key, product string
		manual                *string // the engineer's value; nil clears it
	}{
		{"stale-set-co", "identity-platform", "IAM", ptr("CORPORATE")},
		{"stale-cleared-co", "wso2cloud", "WSO2_CLOUD", nil},
	} {
		if _, err := NewIngestRepository(pool).Register(ctx, domain.Registration{
			CompanyID: c.company, UserID: "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a6c", InitiatingProduct: c.key}, nil); err != nil {
			t.Fatalf("%s: register: %v", c.company, err)
		}
		var pairing string
		if err := pool.QueryRow(ctx, `
			SELECT op.id::TEXT FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id
			WHERE o.moesif_company_id = $1`, c.company).Scan(&pairing); err != nil {
			t.Fatalf("%s: find pairing: %v", c.company, err)
		}
		seedValidationRun(t, pairing, c.product, nil)
		if _, err := pool.Exec(ctx, `
			UPDATE plg_playbook_run_task t SET value_text = $2, value_source = 'MANUAL'
			FROM   plg_playbook_run r
			WHERE  r.id = t.playbook_run_id AND r.org_platform_id = $1::UUID AND t.code = $3`,
			pairing, c.manual, domain.TaskCodeEmailClassification); err != nil {
			t.Fatalf("%s: engineer write: %v", c.company, err)
		}

		disposable, outcome := "DISPOSABLE", domain.OutcomeExcluded
		req := applyReq(pairing)
		req.Values = []domain.ValidationValue{
			{Code: domain.TaskCodeEmailClassification, TextValue: &disposable},
			{Code: domain.TaskCodeEligibilityOutcome, TextValue: &outcome},
		}
		req.Abandon = true
		res, err := repo.Apply(ctx, req)
		if err != nil || !res.Stale || res.Abandoned || len(res.Written) != 0 {
			t.Fatalf("case %d apply = %+v, %v; want stale, nothing written", i, res, err)
		}

		var stage string
		var summaries, outcomes int
		if err := pool.QueryRow(ctx, `
			SELECT (SELECT lifecycle_stage::TEXT FROM plg_org_platform WHERE id = $1::UUID),
			       (SELECT count(*) FROM plg_activity_summary WHERE org_platform_id = $1::UUID),
			       (SELECT count(*) FROM plg_playbook_run_task t JOIN plg_playbook_run r ON r.id = t.playbook_run_id
			        WHERE r.org_platform_id = $1::UUID AND t.code = $2 AND t.value_text IS NOT NULL)`,
			pairing, domain.TaskCodeEligibilityOutcome).Scan(&stage, &summaries, &outcomes); err != nil {
			t.Fatalf("case %d read back: %v", i, err)
		}
		if stage != "REGISTRATION" || summaries != 0 || outcomes != 0 {
			t.Errorf("case %d: stage=%s summaries=%d outcomes=%d; want REGISTRATION and nothing written", i, stage, summaries, outcomes)
		}
	}
}

// A detached registration run's classification is not shown on the organisation.
func TestOrganizationClassificationIgnoresADetachedRun(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()

	res, err := NewIngestRepository(pool).Register(ctx, domain.Registration{
		CompanyID: "detached-class-co", UserID: "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a6d", InitiatingProduct: "integration-platform"}, nil)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	seedValidationRun(t, *res.OrgPlatformID, "INTEGRATION_PLATFORM",
		map[string]string{domain.TaskCodeEmailClassification: "PERSONAL"})

	orgs := NewOrganizationRepository(pool)
	d, err := orgs.Get(ctx, res.OrganizationID)
	if err != nil || d.EmailClassification == nil || *d.EmailClassification != "PERSONAL" {
		t.Fatalf("attached run: classification = %v, %v; want PERSONAL", d, err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE plg_playbook_run SET detached_on = NOW() WHERE org_platform_id = $1::UUID`, *res.OrgPlatformID); err != nil {
		t.Fatalf("detach: %v", err)
	}
	d, err = orgs.Get(ctx, res.OrganizationID)
	if err != nil {
		t.Fatalf("get after detach: %v", err)
	}
	if d.EmailClassification != nil {
		t.Errorf("a detached run's classification is shown: %q", *d.EmailClassification)
	}
}

func ptr[T any](v T) *T { return &v }

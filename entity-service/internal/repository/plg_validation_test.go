package repository

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestRegistrationValidationWritesOnlyWhatTheJobOwns(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewValidationRepository(pool)

	const company = "validation-agent-co"
	registered := time.Now().Add(-time.Hour)
	if _, err := NewIngestRepository(pool).Register(ctx, domain.Registration{
		CompanyID: company, UserID: "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a5c",
		InitiatingProduct: "agent-manager", CreatedOn: &domain.SourceTime{Time: registered},
	}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}

	// No registration playbook yet: the write is refused and changes nothing.
	items, err := repo.Queue(ctx, "AGENT_PLATFORM", registered.Add(-time.Minute), 100)
	it, ok := queued(items, company)
	if err != nil || !ok {
		t.Fatalf("queue = %+v, %v; want %s in it", items, err, company)
	}
	pairing := it.OrgPlatformID
	if it.EmailClassification != nil || it.LastValidatedOn != nil {
		t.Errorf("queue item %+v", it)
	}
	var nf *apierror.NotFoundError
	if _, err := repo.Apply(ctx, applyReq(pairing)); !errors.As(err, &nf) {
		t.Fatalf("apply without a playbook: err = %v, want not found", err)
	}

	seedRegistrationPlaybook(t, "AGENT_PLATFORM")

	// First write attaches the playbook and fills the tasks.
	res, err := repo.Apply(ctx, applyReq(pairing))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !res.Attached || len(res.Written) != 4 || len(res.Skipped) != 1 || res.Skipped[0].Reason != domain.SkipMissing || res.Abandoned {
		t.Errorf("first apply = %+v; want attached, 4 written, NO_SUCH_TASK skipped as missing, not abandoned", res)
	}
	var source, by *string
	var done *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT value_source::TEXT, completed_on, completed_by::TEXT
		FROM   plg_playbook_run_task WHERE playbook_run_id = $1::UUID AND code = 'ONBOARDING_STATUS'`,
		res.PlaybookRunID).Scan(&source, &done, &by); err != nil {
		t.Fatalf("read task: %v", err)
	}
	if source == nil || *source != domain.ValueSourceValidation || done == nil || by != nil {
		t.Errorf("ONBOARDING_STATUS source=%v completed_on=%v completed_by=%v; want VALIDATION, stamped, no user", source, done, by)
	}
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT event_count FROM plg_activity_summary WHERE org_platform_id = $1::UUID`, pairing).Scan(&count); err != nil || count != 7 {
		t.Errorf("summary event_count = %d, %v; want 7", count, err)
	}

	// An engineer's value is never overwritten; the run is reused.
	if _, err := pool.Exec(ctx, `
		UPDATE plg_playbook_run_task SET value_text = 'PERSONAL', value_source = 'MANUAL'
		WHERE  playbook_run_id = $1::UUID AND code = $2`, res.PlaybookRunID, domain.TaskCodeEmailClassification); err != nil {
		t.Fatalf("engineer write: %v", err)
	}
	res2, err := repo.Apply(ctx, applyReq(pairing))
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if res2.Attached || res2.PlaybookRunID != res.PlaybookRunID || !skipped(res2, domain.TaskCodeEmailClassification, domain.SkipManual) {
		t.Errorf("second apply = %+v; want same run, classification skipped as MANUAL", res2)
	}
	items, err = repo.Queue(ctx, "AGENT_PLATFORM", registered.Add(-time.Minute), 100)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if it, ok := queued(items, company); !ok || it.EmailClassification == nil || *it.EmailClassification != "PERSONAL" || it.LastValidatedOn == nil {
		t.Errorf("queue after writes = %+v; want PERSONAL and a last-validated time", it)
	}

	// A value the task cannot hold rolls the whole write back.
	bad := applyReq(pairing)
	bad.Summary.EventCount = 99
	wrong := "NOT_AN_OPTION"
	bad.Values = []domain.ValidationValue{{Code: "ONBOARDING_STATUS", TextValue: &wrong}}
	var ve *apierror.ValidationError
	if _, err := repo.Apply(ctx, bad); !errors.As(err, &ve) {
		t.Errorf("bad option: err = %v, want a validation error", err)
	}
	_ = pool.QueryRow(ctx, `SELECT event_count FROM plg_activity_summary WHERE org_platform_id = $1::UUID`, pairing).Scan(&count)
	if count != 7 {
		t.Errorf("a refused write changed the summary to %d", count)
	}

	// A closed run is left as the engineer closed it.
	if _, err := pool.Exec(ctx, `
		UPDATE plg_playbook_run_task SET value_bool = TRUE, value_source = 'MANUAL'
		WHERE  playbook_run_id = $1::UUID AND code = $2`, res.PlaybookRunID, domain.TaskCodeClose); err != nil {
		t.Fatalf("close run: %v", err)
	}
	res3, err := repo.Apply(ctx, applyReq(pairing))
	if err != nil || !skipped(res3, "ONBOARDING_STATUS", domain.SkipClosed) || len(res3.Written) != 0 {
		t.Errorf("apply on a closed run = %+v, %v; want everything skipped as CLOSED", res3, err)
	}

	// An excluded registration is closed and abandoned, and leaves the queue.
	const excluded = "validation-excluded-co"
	if _, err := NewIngestRepository(pool).Register(ctx, domain.Registration{
		CompanyID: excluded, InitiatingProduct: "agent-manager", CreatedOn: &domain.SourceTime{Time: registered},
	}, nil); err != nil {
		t.Fatalf("register excluded: %v", err)
	}
	var excludedPairing string
	if err := pool.QueryRow(ctx, `
		SELECT op.id::TEXT FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id
		WHERE o.moesif_company_id = $1`, excluded).Scan(&excludedPairing); err != nil {
		t.Fatalf("find excluded pairing: %v", err)
	}
	req := applyReq(excludedPairing)
	disposable, outcome := "DISPOSABLE", domain.OutcomeExcluded
	reasons := []string{"EXCLUDED_DISPOSABLE_EMAIL_ADDRESS"}
	req.Values = append(req.Values[:2],
		domain.ValidationValue{Code: domain.TaskCodeEligibilityOutcome, TextValue: &outcome},
		domain.ValidationValue{Code: domain.TaskCodeEligibilityReason, CheckedCodes: &reasons})
	req.Values[1] = domain.ValidationValue{Code: domain.TaskCodeEmailClassification, TextValue: &disposable}
	req.Abandon = true
	res4, err := repo.Apply(ctx, req)
	if err != nil || !res4.Abandoned {
		t.Fatalf("abandon = %+v, %v", res4, err)
	}
	var stage, reason string
	var closedNow bool
	if err := pool.QueryRow(ctx, `
		SELECT op.lifecycle_stage::TEXT, h.reason,
		       EXISTS (SELECT 1 FROM plg_playbook_run_task WHERE playbook_run_id = $2::UUID AND code = $3 AND is_completed)
		FROM   plg_org_platform op
		JOIN   plg_lifecycle_history h ON h.org_platform_id = op.id AND h.to_stage = 'ABANDONED'
		WHERE  op.id = $1::UUID`, excludedPairing, res4.PlaybookRunID, domain.TaskCodeClose).Scan(&stage, &reason, &closedNow); err != nil {
		t.Fatalf("read abandoned pairing: %v", err)
	}
	if stage != "ABANDONED" || !closedNow || !strings.Contains(reason, "EXCLUDED_DISPOSABLE_EMAIL_ADDRESS") {
		t.Errorf("stage=%s closed=%v reason=%q; want ABANDONED, closed, the reason recorded", stage, closedNow, reason)
	}
	items, err = repo.Queue(ctx, "AGENT_PLATFORM", registered.Add(-time.Minute), 100)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if _, ok := queued(items, excluded); ok {
		t.Error("an abandoned pairing is still in the validation queue")
	}
}

// An engineer's write must mark the value MANUAL, or the job would overwrite it.
func TestEngineerTaskWriteMarksTheValueManual(t *testing.T) {
	src, err := os.ReadFile("plg_orgplatform_repo.go")
	if err != nil {
		t.Fatalf("read repository source: %v", err)
	}
	text := string(src)
	start := strings.Index(text, "func (r *orgPlatformRepository) PatchRunTask(")
	end := strings.Index(text[start+1:], "\nfunc ")
	if start < 0 || end < 0 || !strings.Contains(text[start:start+1+end], "value_source  = 'MANUAL'") {
		t.Error("PatchRunTask no longer sets value_source = 'MANUAL'")
	}
}

func applyReq(pairing string) domain.ApplyValidationRequest {
	now := time.Now().UTC()
	status, level, class := "COMPLETED", "HIGH", "CORPORATE"
	minutes := 42.0
	step := "deployed-agent"
	initiate := true
	return domain.ApplyValidationRequest{
		OrgPlatformID: pairing,
		Summary: domain.ActivitySummary{
			WindowStart: now.Add(-time.Hour), WindowEnd: now.Add(71 * time.Hour),
			FirstEventOn: &now, LastEventOn: &now, EventCount: 7,
			ActionCounts: map[string]int{"created-agent": 2, "deployed-agent": 5}, FurthestStep: &step,
		},
		Values: []domain.ValidationValue{
			{Code: domain.TaskCodeInitiate, BoolValue: &initiate},
			{Code: domain.TaskCodeEmailClassification, TextValue: &class},
			{Code: "ONBOARDING_STATUS", TextValue: &status},
			{Code: "INITIAL_SESSION_DURATION_MINUTES", NumberValue: &minutes},
			{Code: "NO_SUCH_TASK", TextValue: &level},
		},
	}
}

func queued(items []domain.ValidationQueueItem, company string) (domain.ValidationQueueItem, bool) {
	for _, it := range items {
		if it.CompanyID == company {
			return it, true
		}
	}
	return domain.ValidationQueueItem{}, false
}

func skipped(res domain.ApplyValidationResult, code, reason string) bool {
	for _, s := range res.Skipped {
		if s.Code == code && s.Reason == reason {
			return true
		}
	}
	return false
}

// seedRegistrationPlaybook authors an active registration playbook with the
// bookends and five of the registration tasks.
func seedRegistrationPlaybook(t *testing.T, product string) {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO plg_playbook (product_id, name, lifecycle_stage, playbook_type, display_order, active)
		VALUES ((SELECT id FROM plg_product WHERE code = $1), 'Registration validation test', 'REGISTRATION', 'PROGRESSIVE', 1, TRUE)
		RETURNING id::TEXT`, product).Scan(&id); err != nil {
		t.Fatalf("seed playbook: %v", err)
	}
	if _, err := testPool.Exec(ctx, `
		INSERT INTO plg_playbook_task (playbook_id, code, name, sequence_no, value_type, options) VALUES
		($1::UUID, 'INITIATE_PLAYBOOK', 'Initiate', 1, 'BOOLEAN', NULL),
		($1::UUID, 'REGISTERED_EMAIL_CLASSIFICATION', 'Email', 2, 'SINGLE_SELECT',
		    '[{"code":"CORPORATE","label":"Corporate"},{"code":"PERSONAL","label":"Personal"},{"code":"DISPOSABLE","label":"Disposable"}]'),
		($1::UUID, 'INITIAL_SESSION_DURATION_MINUTES', 'Session', 3, 'NUMBER', NULL),
		($1::UUID, 'ONBOARDING_STATUS', 'Onboarding', 4, 'SINGLE_SELECT',
		    '[{"code":"COMPLETED","label":"Completed"},{"code":"DROPPED_OFF","label":"Dropped Off"}]'),
		($1::UUID, 'ELIGIBILITY_ASSESSMENT_OUTCOME', 'Outcome', 5, 'SINGLE_SELECT',
		    '[{"code":"ELIGIBLE","label":"Eligible"},{"code":"MONITOR","label":"Monitor"},{"code":"EXCLUDED","label":"Excluded"}]'),
		($1::UUID, 'ELIGIBILITY_ASSESSMENT_REASON', 'Reason', 6, 'CHECKLIST',
		    '[{"code":"EXCLUDED_DISPOSABLE_EMAIL_ADDRESS","label":"Disposable"},{"code":"ELIGIBLE_CORPORATE_EMAIL_ADDRESS","label":"Corporate"}]'),
		($1::UUID, 'CLOSE_PLAYBOOK', 'Close', 7, 'BOOLEAN', NULL)`, id); err != nil {
		t.Fatalf("seed tasks: %v", err)
	}
}

// An eligible registration is closed and moved to PLG_CS_ELIGIBLE, leaves the queue, and
// carries its organisation's region; an engineer's outcome or an excluding
// classification keeps it where it is.
func TestEligibleRegistrationIsPromotedAndItsRegionIsQueued(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewValidationRepository(pool)
	ingest := NewIngestRepository(pool)
	tag := runTag()
	registered := time.Now().Add(-time.Hour)
	var have bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM plg_playbook pb JOIN plg_product p ON p.id = pb.product_id
		               WHERE p.code = 'AGENT_PLATFORM' AND pb.lifecycle_stage = 'REGISTRATION' AND pb.active)`).Scan(&have); err != nil {
		t.Fatalf("find playbook: %v", err)
	}
	if !have {
		seedRegistrationPlaybook(t, "AGENT_PLATFORM")
	}

	register := func(company, region string) string {
		t.Helper()
		in := domain.Registration{CompanyID: company, InitiatingProduct: "agent-manager", CreatedOn: &domain.SourceTime{Time: registered}}
		if region != "" {
			in.Metadata = &domain.RegistrationMetadata{Region: region}
		}
		if _, err := ingest.Register(ctx, in, nil); err != nil {
			t.Fatalf("register %s: %v", company, err)
		}
		var id string
		if err := pool.QueryRow(ctx, `
			SELECT op.id::TEXT FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id
			WHERE o.moesif_company_id = $1`, company).Scan(&id); err != nil {
			t.Fatalf("find pairing %s: %v", company, err)
		}
		return id
	}
	eligibleReq := func(pairing, class string) domain.ApplyValidationRequest {
		req := applyReq(pairing)
		outcome := domain.OutcomeEligible
		reasons := []string{"ELIGIBLE_CORPORATE_EMAIL_ADDRESS"}
		req.Values = []domain.ValidationValue{
			{Code: domain.TaskCodeEmailClassification, TextValue: &class},
			{Code: domain.TaskCodeEligibilityOutcome, TextValue: &outcome},
			{Code: domain.TaskCodeEligibilityReason, CheckedCodes: &reasons},
		}
		req.Promote = true
		return req
	}
	stageOf := func(pairing string) (stage string, closed bool, history int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			SELECT op.lifecycle_stage::TEXT,
			       EXISTS (SELECT 1 FROM plg_playbook_run_task t JOIN plg_playbook_run r ON r.id = t.playbook_run_id
			               WHERE r.org_platform_id = op.id AND t.code = $2 AND t.is_completed),
			       (SELECT COUNT(*) FROM plg_lifecycle_history h WHERE h.org_platform_id = op.id AND h.to_stage = 'PLG_CS_ELIGIBLE')
			FROM plg_org_platform op WHERE op.id = $1::UUID`, pairing, domain.TaskCodeClose).Scan(&stage, &closed, &history); err != nil {
			t.Fatalf("read stage: %v", err)
		}
		return
	}

	// The queue carries the organisation's region; none is nil.
	withRegion, noRegion := "promote-eu-"+tag, "promote-none-"+tag
	pairing := register(withRegion, "EU ")
	other := register(noRegion, "")
	items, err := repo.Queue(ctx, "AGENT_PLATFORM", registered.Add(-time.Minute), 1000)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if it, ok := queued(items, withRegion); !ok || it.Region == nil || *it.Region != "eu" {
		t.Errorf("queue region = %+v, want eu", it.Region)
	}
	if it, ok := queued(items, noRegion); !ok || it.Region != nil {
		t.Errorf("queue region without one = %+v, want nil", it.Region)
	}

	// Eligible: the run closes, the pairing moves to PLG_CS_ELIGIBLE with a history row, and it leaves the queue.
	res, err := repo.Apply(ctx, eligibleReq(pairing, "CORPORATE"))
	if err != nil || !res.Promoted || res.Abandoned {
		t.Fatalf("promote = %+v, %v; want promoted", res, err)
	}
	if stage, closed, history := stageOf(pairing); stage != "PLG_CS_ELIGIBLE" || !closed || history != 1 {
		t.Errorf("after promote: stage=%s closed=%v history=%d; want PLG_CS_ELIGIBLE, closed, one history row", stage, closed, history)
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT reason FROM plg_lifecycle_history WHERE org_platform_id = $1::UUID AND to_stage = 'PLG_CS_ELIGIBLE'`, pairing).Scan(&reason); err != nil || !strings.Contains(reason, "ELIGIBLE_CORPORATE_EMAIL_ADDRESS") {
		t.Errorf("history reason = %q, %v; want the eligibility reason recorded", reason, err)
	}
	items, err = repo.Queue(ctx, "AGENT_PLATFORM", registered.Add(-time.Minute), 1000)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if _, ok := queued(items, withRegion); ok {
		t.Error("a promoted pairing is still in the validation queue")
	}
	// Once moved, a later write can no longer promote it again.
	var conflict *apierror.ConflictError
	if _, err := repo.Apply(ctx, eligibleReq(pairing, "CORPORATE")); !errors.As(err, &conflict) {
		t.Errorf("second promote: err = %v, want a conflict (left REGISTRATION)", err)
	}

	// An excluding classification an engineer has since set withdraws the promotion: nothing moves.
	if _, err := repo.Apply(ctx, applyReq(other)); err != nil {
		t.Fatalf("attach run: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE plg_playbook_run_task t SET value_text = 'DISPOSABLE', value_source = 'MANUAL'
		FROM plg_playbook_run r WHERE r.id = t.playbook_run_id AND r.org_platform_id = $1::UUID AND t.code = $2`,
		other, domain.TaskCodeEmailClassification); err != nil {
		t.Fatalf("engineer classification: %v", err)
	}
	res, err = repo.Apply(ctx, eligibleReq(other, "CORPORATE"))
	if err != nil || !res.Stale || res.Promoted {
		t.Fatalf("promote on an excluded classification = %+v, %v; want stale", res, err)
	}
	if stage, _, _ := stageOf(other); stage != "REGISTRATION" {
		t.Errorf("stage = %s, want REGISTRATION", stage)
	}

	// An engineer's own outcome keeps the pairing where it is.
	if _, err := pool.Exec(ctx, `
		UPDATE plg_playbook_run_task t SET value_text = 'CORPORATE', value_source = 'MANUAL'
		FROM plg_playbook_run r WHERE r.id = t.playbook_run_id AND r.org_platform_id = $1::UUID AND t.code = $2`,
		other, domain.TaskCodeEmailClassification); err != nil {
		t.Fatalf("engineer classification: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE plg_playbook_run_task t SET value_text = 'MONITOR', value_source = 'MANUAL'
		FROM plg_playbook_run r WHERE r.id = t.playbook_run_id AND r.org_platform_id = $1::UUID AND t.code = $2`,
		other, domain.TaskCodeEligibilityOutcome); err != nil {
		t.Fatalf("engineer outcome: %v", err)
	}
	res, err = repo.Apply(ctx, eligibleReq(other, "CORPORATE"))
	if err != nil || res.Promoted || !skipped(res, domain.TaskCodeEligibilityOutcome, domain.SkipManual) {
		t.Errorf("promote over an engineer's outcome = %+v, %v; want skipped as MANUAL, not promoted", res, err)
	}
	if stage, _, _ := stageOf(other); stage != "REGISTRATION" {
		t.Errorf("stage = %s, want REGISTRATION", stage)
	}
}

// An exclusion stands only on the classification the run will hold. A request that clears the
// classification in the same write leaves it with none, so it must not abandon on the old one.
func TestExclusionIsWithdrawnWhenTheSameRequestClearsTheClassification(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewValidationRepository(pool)
	ingest := NewIngestRepository(pool)
	registered := time.Now().Add(-time.Hour)
	var have bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM plg_playbook pb JOIN plg_product p ON p.id = pb.product_id
		               WHERE p.code = 'AGENT_PLATFORM' AND pb.lifecycle_stage = 'REGISTRATION' AND pb.active)`).Scan(&have); err != nil {
		t.Fatalf("find playbook: %v", err)
	}
	if !have {
		seedRegistrationPlaybook(t, "AGENT_PLATFORM")
	}
	company := "clear-class-" + runTag()
	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "agent-manager",
		CreatedOn: &domain.SourceTime{Time: registered}}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	var pairing string
	if err := pool.QueryRow(ctx, `
		SELECT op.id::TEXT FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id
		WHERE o.moesif_company_id = $1`, company).Scan(&pairing); err != nil {
		t.Fatalf("find pairing: %v", err)
	}

	// The job stores DISPOSABLE on the run (attaches the playbook), without abandoning.
	disposable, excluded := "DISPOSABLE", domain.OutcomeExcluded
	first := applyReq(pairing)
	first.Values = []domain.ValidationValue{{Code: domain.TaskCodeEmailClassification, TextValue: &disposable}}
	if res, err := repo.Apply(ctx, first); err != nil || res.Abandoned {
		t.Fatalf("store the classification: %+v, %v", res, err)
	}

	// A later write clears it and asks to abandon: the exclusion has nothing left to stand on.
	req := applyReq(pairing)
	req.Values = []domain.ValidationValue{
		{Code: domain.TaskCodeEmailClassification}, // no value field: clears the task
		{Code: domain.TaskCodeEligibilityOutcome, TextValue: &excluded},
	}
	req.Abandon = true
	res, err := repo.Apply(ctx, req)
	if err != nil || !res.Stale || res.Abandoned {
		t.Fatalf("abandon while clearing the classification = %+v, %v; want stale", res, err)
	}
	var stage string
	if err := pool.QueryRow(ctx, `SELECT lifecycle_stage::TEXT FROM plg_org_platform WHERE id = $1::UUID`, pairing).Scan(&stage); err != nil || stage != "REGISTRATION" {
		t.Errorf("stage = %q, %v; want REGISTRATION", stage, err)
	}
}

// A product activation is registered at the time of the console visit, which can be days old when
// the pairing is first stored. It is still validated: the queue reaches pairings recorded recently
// as well as registered recently, while an old row stays out.
func TestActivatedPairingIsQueuedWhateverTheAgeOfItsEvent(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	repo := NewValidationRepository(pool)
	ingest := NewIngestRepository(pool)
	tag := runTag()
	old := time.Now().UTC().AddDate(0, 0, -10)
	register := func(company string) string {
		t.Helper()
		if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "identity-platform",
			CreatedOn: &domain.SourceTime{Time: old}}, nil); err != nil {
			t.Fatalf("register %s: %v", company, err)
		}
		if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "integration-platform",
			ExistingOrganizationOnly: true, CreatedOn: &domain.SourceTime{Time: old.Add(time.Hour)}}, nil); err != nil {
			t.Fatalf("activate %s: %v", company, err)
		}
		return company
	}
	fresh, stale := register("queue-fresh-"+tag), register("queue-stale-"+tag)
	// The second row was stored long ago too.
	if _, err := pool.Exec(ctx, `
		UPDATE plg_org_platform op SET created_at = $2
		FROM plg_organization o WHERE o.id = op.organization_id AND o.moesif_company_id = $1`, stale, old); err != nil {
		t.Fatalf("age the row: %v", err)
	}

	items, err := repo.Queue(ctx, "INTEGRATION_PLATFORM", time.Now().Add(-36*time.Hour), 1000)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if _, ok := queued(items, fresh); !ok {
		t.Error("an activation stored just now, for a visit ten days ago, is not in the validation queue")
	}
	if _, ok := queued(items, stale); ok {
		t.Error("a pairing registered and stored ten days ago is in the validation queue")
	}
}

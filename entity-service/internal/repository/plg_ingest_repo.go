package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// IngestRepository writes what the registration source delivers.
//
// Everything here obeys one rule: a later payload never replaces a known value
// with nothing. Each upsert coalesces the incoming value against the stored one,
// so NULL keeps its single meaning — "the source has never told us" — rather
// than also meaning "the source told us, then a sparse payload wiped it".
type IngestRepository interface {
	Register(ctx context.Context, in domain.Registration, attrs []domain.OrganizationAttribute) (*domain.IngestResult, error)
}

type ingestRepository struct{ db *pgxpool.Pool }

// NewIngestRepository builds an IngestRepository over the given pool.
func NewIngestRepository(db *pgxpool.Pool) IngestRepository {
	return &ingestRepository{db: db}
}

// Register lands one payload: person, then organisation, then pairing.
//
// One transaction, because a pairing with no organisation is not a partial
// result — it is a corrupt one.
func (r *ingestRepository) Register(ctx context.Context, in domain.Registration,
	attrs []domain.OrganizationAttribute) (*domain.IngestResult, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin ingest: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	registeredOn := time.Now()
	if in.CreatedOn != nil && !in.CreatedOn.IsZero() {
		registeredOn = in.CreatedOn.Time
	}

	// A payload with no platform is legitimate — it just registers the customer,
	// and the pairing arrives with a later event.
	platform := strings.ToUpper(strings.TrimSpace(in.InitiatedPlatform))

	// initiatingProduct (a Cloud signup) decides the product and makes the
	// registration a Cloud one.
	fromCloud := false
	if key := strings.TrimSpace(in.InitiatingProduct); key != "" {
		code, err := productForCloudKey(ctx, tx, key)
		if err != nil {
			return nil, err
		}
		if platform != "" && platform != code {
			return nil, &apierror.ValidationError{Msg: fmt.Sprintf(
				"initiatingProduct %q is %s, but initiatedPlatform is %s", key, code, platform)}
		}
		platform, fromCloud = code, true
	}

	cloud, err := isCloudPlatform(ctx, tx, platform)
	if err != nil {
		return nil, err
	}

	// Keyed on the company id unless it carries a name or email (the Moesif feed).
	idOnly := fromCloud || cloud ||
		(strings.TrimSpace(in.OrganizationName) == "" && strings.TrimSpace(in.RegisteredEmail) == "")

	var (
		orgID      string
		orgCreated bool
		res        *domain.IngestResult
	)
	if idOnly {
		if in.ExistingOrganizationOnly {
			act, err := lookupActivation(ctx, tx, in.CompanyID, platform)
			if err != nil {
				return nil, err
			}
			// The trial gives access to every product for a while, then turns read-only: a console
			// event after that is not an activation. Checked on the time that would be stored, after
			// the clamps below, so a clamp cannot carry an activation past the trial.
			pastTrial := func(t time.Time) bool {
				return in.ActivationTrialDays > 0 && t.After(act.registeredOn.AddDate(0, 0, in.ActivationTrialDays))
			}
			expired := &domain.IngestResult{Status: "expired", OrganizationID: act.orgID,
				Message: "the organisation's trial had ended"}
			switch {
			case act.orgID == "":
				return &domain.IngestResult{Status: "skipped", Message: "organisation has not registered yet"}, nil
			case pastTrial(registeredOn):
				return expired, nil
			case act.pairingID != "" && pastTrial(act.pairingOn):
				return expired, nil
			case act.pairingID != "":
				// The product is already there (its entry product, or one an earlier activation
				// added). The pairing is left as it is; only when its console was first opened is
				// recorded, and only ever earlier.
				changed, err := markActivated(ctx, tx, act.pairingID, registeredOn, act.pairingOn)
				if err != nil {
					return nil, err
				}
				if err := tx.Commit(ctx); err != nil {
					return nil, fmt.Errorf("commit activation: %w", err)
				}
				res := &domain.IngestResult{Status: "unchanged", OrganizationID: act.orgID, OrgPlatformID: &act.pairingID,
					Message: "product is already marked as activated"}
				if changed {
					// "updated", as for a product added: the task counts both as an activation, and
					// an older task knows no other word for it.
					res.Status, res.Message = "updated", "recorded when the product's console was first opened"
				}
				return res, nil
			}
			// A console event cannot come before the organisation registered: if it appears to
			// (clock skew, or the event reached us before the registration did), the product is
			// active from just after the entry registration. Left as it is, the new pairing would
			// sort before the entry product and make the console product the organisation's entry.
			if entry := act.entryOn; !entry.IsZero() {
				if !registeredOn.After(entry) {
					registeredOn = entry.Add(time.Millisecond)
				}
			} else if registeredOn.Before(act.registeredOn) {
				// An organisation registered with no platform has no entry pairing to follow;
				// the activation becomes its first, and must still not predate the organisation.
				registeredOn = act.registeredOn
			}
			if pastTrial(registeredOn) {
				return expired, nil
			}
		}
		orgID, orgCreated, err = upsertCloudOrganization(ctx, tx, in, registeredOn)
		if err != nil {
			return nil, err
		}
		// Nothing identifying is echoed back.
		res = &domain.IngestResult{OrganizationID: orgID}
	} else {
		personID, err := upsertPerson(ctx, tx, in)
		if err != nil {
			return nil, err
		}
		orgID, orgCreated, err = upsertOrganization(ctx, tx, in, personID, registeredOn)
		if err != nil {
			return nil, err
		}
		res = &domain.IngestResult{
			OrganizationID:   orgID,
			OrganizationName: strings.TrimSpace(in.OrganizationName),
			PersonEmail:      strings.ToLower(strings.TrimSpace(in.RegisteredEmail)),
		}
	}

	var pairingCreated, activationMoved bool
	if platform != "" {
		pairID, created, err := upsertOrgPlatform(ctx, tx, in, orgID, platform, registeredOn)
		if err != nil {
			return nil, err
		}
		res.OrgPlatformID, pairingCreated = &pairID, created
		if in.ExistingOrganizationOnly {
			// A product added by its first console event is activated from that event.
			moved, err := markActivated(ctx, tx, pairID, registeredOn, registeredOn)
			if err != nil {
				return nil, err
			}
			activationMoved = moved
		}
		if err := upsertRegistrationMetadata(ctx, tx, pairID, in.Metadata); err != nil {
			return nil, err
		}
	}

	// Attributes land last, because a platform-scoped one needs the pairing that
	// the step above may just have created.
	if err := upsertAttributes(ctx, tx, orgID, res.OrgPlatformID, attrs); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit ingest: %w", err)
	}

	res.Status, res.Message = describeIngest(orgCreated, pairingCreated, platform)
	if activationMoved && res.Status == "unchanged" {
		// A concurrent request already added the pairing; this one only moved its activation earlier.
		res.Status, res.Message = "updated", "recorded when the product's console was first opened"
	}
	return res, nil
}

// describeIngest words the outcome so an operator reading the webhook log can
// tell a genuinely new customer from a repeat delivery without opening the portal.
func describeIngest(orgCreated, pairingCreated bool, platform string) (string, string) {
	switch {
	case orgCreated && pairingCreated:
		return "created", "registered organisation on " + platform
	case orgCreated:
		return "created", "registered organisation with no platform"
	case pairingCreated:
		return "updated", "added " + platform + " to an existing organisation"
	default:
		return "unchanged", "organisation and platform were already registered"
	}
}

// productForCloudKey maps initiatingProduct to a product code; unknown names are refused.
func productForCloudKey(ctx context.Context, tx pgx.Tx, key string) (string, error) {
	const q = `
		SELECT p.code FROM plg_cloud_product_key k
		JOIN   plg_product p ON p.id = k.product_id
		WHERE  k.cloud_key = LOWER($1)`
	var code string
	err := tx.QueryRow(ctx, q, key).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &apierror.ValidationError{Msg: "unknown initiatingProduct: " + key}
	}
	if err != nil {
		return "", fmt.Errorf("read product for initiatingProduct: %w", err)
	}
	return code, nil
}

// isCloudPlatform reports whether the platform's identity_source is CLOUD_PLATFORM.
// An unknown platform is not, and is refused when the pairing is written.
func isCloudPlatform(ctx context.Context, tx pgx.Tx, platform string) (bool, error) {
	if platform == "" {
		return false, nil
	}
	const q = `SELECT identity_source = 'CLOUD_PLATFORM' FROM plg_product WHERE code = $1`
	var cloud bool
	err := tx.QueryRow(ctx, q, platform).Scan(&cloud)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read identity source: %w", err)
	}
	return cloud, nil
}

// activationState is what is stored for a company's activation of one platform.
type activationState struct {
	orgID, pairingID string    // "" when absent
	registeredOn     time.Time // when the organisation registered (its earliest registration)
	// pairingOn is when the product's own pairing registered; the zero time without one.
	pairingOn time.Time
	// entryOn is when its earliest pairing registered (the entry product's); the zero time when it has none.
	entryOn time.Time
}

// lookupActivation finds the Cloud organisation stored under companyID, when it
// registered and, when it has one, its pairing for the platform.
func lookupActivation(ctx context.Context, tx pgx.Tx, companyID, platform string) (activationState, error) {
	var out activationState
	companyID = strings.TrimSpace(companyID)
	if companyID == "" {
		return out, &apierror.ValidationError{Msg: "companyId is required for a registration with no organisation name and email"}
	}
	var (
		pairing *string
		entryOn *time.Time
	)
	var pairingOn *time.Time
	err := tx.QueryRow(ctx, `
		SELECT o.id::TEXT, op.id::TEXT, o.created_on,
		       (SELECT MIN(e.registered_on) FROM plg_org_platform e WHERE e.organization_id = o.id),
		       op.registered_on
		FROM   plg_organization o
		LEFT   JOIN plg_org_platform op
		       ON op.organization_id = o.id
		      AND op.product_id = (SELECT p.id FROM plg_product p WHERE p.code = $2)
		WHERE  o.moesif_company_id = $1`, companyID, platform).Scan(&out.orgID, &pairing, &out.registeredOn, &entryOn, &pairingOn)
	if errors.Is(err, pgx.ErrNoRows) {
		return activationState{}, nil
	}
	if err != nil {
		return activationState{}, fmt.Errorf("look up activation: %w", err)
	}
	if pairing != nil {
		out.pairingID = *pairing
	}
	if entryOn != nil {
		out.entryOn = *entryOn
	}
	if pairingOn != nil {
		out.pairingOn = *pairingOn
	}
	return out, nil
}

// markActivated records when a pairing's console was first opened: activated_on is
// only ever set or moved earlier, never later, so a repeated or older event is safe
// to apply again. An event can not come before the pairing it opens (clock skew), so
// the time is held at the pairing's own registration; the zero time means no bound.
// It reports whether the column changed.
func markActivated(ctx context.Context, tx pgx.Tx, pairingID string, at, notBefore time.Time) (bool, error) {
	if !notBefore.IsZero() && at.Before(notBefore) {
		at = notBefore
	}
	tag, err := tx.Exec(ctx, `
		UPDATE plg_org_platform SET activated_on = $2
		WHERE  id = $1::UUID AND (activated_on IS NULL OR activated_on > $2)`, pairingID, at)
	if err != nil {
		return false, fmt.Errorf("mark activated: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// upsertCloudOrganization lands a registration keyed on the company id. No name,
// email or person is stored; the first registration's user stays the owner.
func upsertCloudOrganization(ctx context.Context, tx pgx.Tx, in domain.Registration,
	registeredOn time.Time) (string, bool, error) {

	companyID := strings.TrimSpace(in.CompanyID)
	if companyID == "" {
		return "", false, &apierror.ValidationError{Msg: "companyId is required for a registration with no organisation name and email"}
	}

	const q = `
		INSERT INTO plg_organization (created_on, country_name, moesif_company_id, owner_user_id)
		VALUES ($1, NULLIF(BTRIM($2), ''), $3, NULLIF($4, '')::UUID)
		ON CONFLICT ON CONSTRAINT uq_plg_organization_moesif_company DO UPDATE
		SET country_name  = COALESCE(plg_organization.country_name, EXCLUDED.country_name),
		    owner_user_id = COALESCE(plg_organization.owner_user_id, EXCLUDED.owner_user_id),
		    created_on    = LEAST(plg_organization.created_on, EXCLUDED.created_on),
		    updated_at    = NOW()
		RETURNING id::TEXT, (xmax = 0) AS inserted`

	var (
		id       string
		inserted bool
	)
	if err := tx.QueryRow(ctx, q, registeredOn, in.CountryName, companyID, in.UserID).Scan(&id, &inserted); err != nil {
		return "", false, fmt.Errorf("upsert cloud organization: %w", err)
	}
	return id, inserted, nil
}

// upsertPerson keys on email — the one field every payload carries, and the
// field the sparse second registration relies on to find its way home.
func upsertPerson(ctx context.Context, tx pgx.Tx, in domain.Registration) (string, error) {
	email := strings.ToLower(strings.TrimSpace(in.RegisteredEmail))
	if email == "" {
		return "", &apierror.ValidationError{Msg: "Email is required"}
	}

	const q = `
		INSERT INTO plg_person (email, first_name, last_name)
		VALUES ($1, NULLIF(BTRIM($2), ''), NULLIF(BTRIM($3), ''))
		ON CONFLICT (email) DO UPDATE
		SET first_name = COALESCE(EXCLUDED.first_name, plg_person.first_name),
		    last_name  = COALESCE(EXCLUDED.last_name,  plg_person.last_name),
		    updated_at = NOW()
		RETURNING id::TEXT`

	var id string
	if err := tx.QueryRow(ctx, q, email, in.FirstName, in.LastName).Scan(&id); err != nil {
		return "", fmt.Errorf("upsert person: %w", err)
	}
	return id, nil
}

// upsertOrganization keys on the Asgardeo org name, which is what the customer
// is in both systems.
//
// registered_user is deliberately absent from DO UPDATE SET: when a colleague
// adds a second platform to an organisation someone else registered, the record
// of who registered it must not move to the newcomer.
func upsertOrganization(ctx context.Context, tx pgx.Tx, in domain.Registration,
	personID string, registeredOn time.Time) (string, bool, error) {

	name := strings.TrimSpace(in.OrganizationName)
	if name == "" {
		return "", false, &apierror.ValidationError{Msg: "Asgardeo_Org_name__c is required"}
	}

	// A company first seen on a cloud platform takes the Moesif name here.
	if id, ok, err := adoptCloudOrganization(ctx, tx, in, name, personID, registeredOn); err != nil || ok {
		return id, false, err
	}

	const q = `
		INSERT INTO plg_organization (
		    organization_name, created_on, registered_user,
		    country_name, company_name_from_domain, moesif_company_id, owner_user_id)
		VALUES ($1, $2, $3::UUID,
		        NULLIF(BTRIM($4), ''), NULLIF(BTRIM($5), ''), NULLIF(BTRIM($6), ''), NULLIF($7, '')::UUID)
		ON CONFLICT (organization_name) DO UPDATE
		SET country_name             = COALESCE(EXCLUDED.country_name,             plg_organization.country_name),
		    owner_user_id            = COALESCE(plg_organization.owner_user_id,    EXCLUDED.owner_user_id),
		    company_name_from_domain = COALESCE(EXCLUDED.company_name_from_domain, plg_organization.company_name_from_domain),
		    moesif_company_id        = COALESCE(EXCLUDED.moesif_company_id,        plg_organization.moesif_company_id),
		    created_on               = LEAST(plg_organization.created_on, EXCLUDED.created_on),
		    updated_at               = NOW()
		RETURNING id::TEXT, (xmax = 0) AS inserted`

	var (
		id       string
		inserted bool
	)
	err := tx.QueryRow(ctx, q, name, registeredOn, personID,
		in.CountryName, in.CompanyNameFromDomain, in.CompanyID, in.UserID).Scan(&id, &inserted)
	if err != nil {
		if isUniqueViolation(err) {
			// The only other unique key here is the company id: two organisation
			// names claiming one company means the source contradicted itself.
			return "", false, &apierror.ValidationError{Msg: "company id is already registered under a different organisation name"}
		}
		return "", false, fmt.Errorf("upsert organization: %w", err)
	}
	return id, inserted, nil
}

// adoptCloudOrganization names an unnamed organisation with this company id;
// ok is false when there is none.
func adoptCloudOrganization(ctx context.Context, tx pgx.Tx, in domain.Registration,
	name, personID string, registeredOn time.Time) (string, bool, error) {

	companyID := strings.TrimSpace(in.CompanyID)
	if companyID == "" {
		return "", false, nil
	}

	const q = `
		UPDATE plg_organization
		SET    organization_name        = $1,
		       registered_user          = COALESCE(registered_user, $3::UUID),
		       country_name             = COALESCE(NULLIF(BTRIM($4), ''), country_name),
		       company_name_from_domain = COALESCE(NULLIF(BTRIM($5), ''), company_name_from_domain),
		       owner_user_id            = COALESCE(owner_user_id, NULLIF($7, '')::UUID),
		       created_on               = LEAST(created_on, $2),
		       updated_at               = NOW()
		WHERE  moesif_company_id = $6 AND organization_name IS NULL
		RETURNING id::TEXT`

	var id string
	err := tx.QueryRow(ctx, q, name, registeredOn, personID,
		in.CountryName, in.CompanyNameFromDomain, companyID, in.UserID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		if isUniqueViolation(err) {
			return "", false, &apierror.ValidationError{Msg: "organisation name is already registered under a different company id"}
		}
		return "", false, fmt.Errorf("adopt cloud organization: %w", err)
	}
	return id, true, nil
}

// upsertOrgPlatform lands the pairing — the unit of work.
//
// A repeat delivery of the same platform must not reset the lifecycle stage or
// clear the acknowledgement, so neither is touched on conflict. Only the two
// payload-owned fields are coalesced forward.
func upsertOrgPlatform(ctx context.Context, tx pgx.Tx, in domain.Registration,
	orgID, platform string, registeredOn time.Time) (string, bool, error) {

	const q = `
		INSERT INTO plg_org_platform (organization_id, product_id, registered_on)
		SELECT $1::UUID, p.id, $3
		FROM   plg_product p
		WHERE  p.code = $2
		ON CONFLICT (organization_id, product_id) DO UPDATE
		SET registered_on = LEAST(plg_org_platform.registered_on, EXCLUDED.registered_on),
		    updated_at    = NOW()
		RETURNING id::TEXT, (xmax = 0) AS inserted`

	var (
		id       string
		inserted bool
	)
	err := tx.QueryRow(ctx, q, orgID, platform, registeredOn).Scan(&id, &inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		// The SELECT matched no product, so the platform name is one we do not
		// carry. Better a 400 naming it than a silent drop.
		return "", false, &apierror.ValidationError{Msg: "unknown platform: " + platform}
	}
	if err != nil {
		return "", false, fmt.Errorf("upsert org platform: %w", err)
	}

	// The pairing's first stage is recorded like any other, so the history reads
	// from REGISTRATION onward rather than starting mid-journey.
	if inserted {
		const h = `
			INSERT INTO plg_lifecycle_history (org_platform_id, from_stage, to_stage, reason, changed_on)
			VALUES ($1::UUID, NULL, 'REGISTRATION', 'Registered via the source feed', $2)`
		if _, err := tx.Exec(ctx, h, id, registeredOn); err != nil {
			return "", false, fmt.Errorf("record initial stage: %w", err)
		}
	}
	return id, inserted, nil
}

// maxMetadataLen bounds a stored visit field; a longer value is cut.
const maxMetadataLen = 255

// cleanMetadata prepares a visitor-controlled value for storage: Postgres text
// cannot hold a NUL byte, and one in a UTM value would otherwise reject the whole
// registration, so NULs are dropped before the value is trimmed and cut.
func cleanMetadata(s string) string {
	return truncateRunes(strings.TrimSpace(strings.ReplaceAll(s, "\x00", "")), maxMetadataLen)
}

// upsertRegistrationMetadata stores a pairing's visit context. A known value is
// kept; a later event only fills what is missing.
func upsertRegistrationMetadata(ctx context.Context, tx pgx.Tx, pairingID string, m *domain.RegistrationMetadata) error {
	if m == nil {
		return nil
	}
	v := []string{
		m.UTMSource, m.UTMMedium, m.UTMCampaign,
		m.InitialUTMSource, m.InitialUTMMedium, m.InitialUTMCampaign,
		m.ReferringDomain, m.InitialReferringDomain, m.SignInMethod, m.PreferredLanguage, m.Region,
	}
	hasValue := false
	for i := range v {
		if v[i] = cleanMetadata(v[i]); v[i] != "" {
			hasValue = true
		}
	}
	if !hasValue {
		return nil
	}
	// A value once known is kept, so a redelivered event changes nothing: the row is
	// only touched, and updated_on only moves, when a column gains a value it lacked.
	const q = `
		INSERT INTO plg_registration_metadata (
		    org_platform_id, utm_source, utm_medium, utm_campaign,
		    initial_utm_source, initial_utm_medium, initial_utm_campaign,
		    referring_domain, initial_referring_domain, sign_in_method, preferred_language, region)
		VALUES ($1::UUID, NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, ''),
		        NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''), NULLIF($10, ''), NULLIF($11, ''), NULLIF($12, ''))
		ON CONFLICT (org_platform_id) DO UPDATE
		SET utm_source               = COALESCE(plg_registration_metadata.utm_source,               EXCLUDED.utm_source),
		    utm_medium               = COALESCE(plg_registration_metadata.utm_medium,               EXCLUDED.utm_medium),
		    utm_campaign             = COALESCE(plg_registration_metadata.utm_campaign,             EXCLUDED.utm_campaign),
		    initial_utm_source       = COALESCE(plg_registration_metadata.initial_utm_source,       EXCLUDED.initial_utm_source),
		    initial_utm_medium       = COALESCE(plg_registration_metadata.initial_utm_medium,       EXCLUDED.initial_utm_medium),
		    initial_utm_campaign     = COALESCE(plg_registration_metadata.initial_utm_campaign,     EXCLUDED.initial_utm_campaign),
		    referring_domain         = COALESCE(plg_registration_metadata.referring_domain,         EXCLUDED.referring_domain),
		    initial_referring_domain = COALESCE(plg_registration_metadata.initial_referring_domain, EXCLUDED.initial_referring_domain),
		    sign_in_method           = COALESCE(plg_registration_metadata.sign_in_method,           EXCLUDED.sign_in_method),
		    preferred_language       = COALESCE(plg_registration_metadata.preferred_language,       EXCLUDED.preferred_language),
		    region                   = COALESCE(plg_registration_metadata.region,                   EXCLUDED.region),
		    updated_on               = NOW()
		WHERE  (plg_registration_metadata.utm_source IS NULL AND EXCLUDED.utm_source IS NOT NULL) OR
		   (plg_registration_metadata.utm_medium IS NULL AND EXCLUDED.utm_medium IS NOT NULL) OR
		   (plg_registration_metadata.utm_campaign IS NULL AND EXCLUDED.utm_campaign IS NOT NULL) OR
		   (plg_registration_metadata.initial_utm_source IS NULL AND EXCLUDED.initial_utm_source IS NOT NULL) OR
		   (plg_registration_metadata.initial_utm_medium IS NULL AND EXCLUDED.initial_utm_medium IS NOT NULL) OR
		   (plg_registration_metadata.initial_utm_campaign IS NULL AND EXCLUDED.initial_utm_campaign IS NOT NULL) OR
		   (plg_registration_metadata.referring_domain IS NULL AND EXCLUDED.referring_domain IS NOT NULL) OR
		   (plg_registration_metadata.initial_referring_domain IS NULL AND EXCLUDED.initial_referring_domain IS NOT NULL) OR
		   (plg_registration_metadata.sign_in_method IS NULL AND EXCLUDED.sign_in_method IS NOT NULL) OR
		   (plg_registration_metadata.preferred_language IS NULL AND EXCLUDED.preferred_language IS NOT NULL) OR
		   (plg_registration_metadata.region IS NULL AND EXCLUDED.region IS NOT NULL)`
	if _, err := tx.Exec(ctx, q, pairingID, v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9], v[10]); err != nil {
		return fmt.Errorf("upsert registration metadata: %w", err)
	}
	return nil
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// upsertAttributes stores the extra source fields the source map named.
//
// A platform-scoped attribute on a payload that carried no platform is skipped
// rather than demoted to the organisation: it describes something about a
// pairing that does not exist yet, and it will arrive again with the delivery
// that creates one.
//
// Like every other write in this file, a value is only ever replaced by another
// value — an attribute missing from a later payload means "not sent this time",
// never "delete it".
func upsertAttributes(ctx context.Context, tx pgx.Tx, orgID string, orgPlatformID *string,
	attrs []domain.OrganizationAttribute) error {

	const q = `
		INSERT INTO plg_organization_attribute (
		    organization_id, org_platform_id, attribute_name, attribute_value, source_field)
		VALUES ($1::UUID, $2::UUID, $3, $4, $5)
		ON CONFLICT (organization_id, org_platform_id, attribute_name) DO UPDATE
		SET attribute_value = EXCLUDED.attribute_value,
		    source_field    = EXCLUDED.source_field,
		    updated_at      = NOW()`

	for _, attr := range attrs {
		var pairing *string
		if attr.Scope == domain.ScopePlatform {
			if orgPlatformID == nil {
				continue
			}
			pairing = orgPlatformID
		}
		if _, err := tx.Exec(ctx, q, orgID, pairing, attr.Name, attr.Value, attr.SourceField); err != nil {
			return fmt.Errorf("upsert attribute %s: %w", attr.Name, err)
		}
	}
	return nil
}

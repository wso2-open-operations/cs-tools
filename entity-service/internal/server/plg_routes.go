package server

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// registerPLGRoutes wires the PLG Customer Success Portal onto an existing mux.
//
// EVERYTHING PLG NEEDS FROM routes.go IS ONE CALL. That is the point of this
// file: the merge adds PLG to entity-service without editing a single line of
// the implementations csm-portal depends on. Repositories, services, handlers
// and all route registrations live here; `NewRouter` gains one line.
//
// Go offers no way to self-register without an init() hack and a package-level
// mux, which would be worse than the one line — it would hide the dependency
// and make route ordering depend on import order.
//
// EVERY ROUTE IS PREFIXED /plg/, and that is not cosmetic. entity-service
// already owns `GET /users/me` and `POST /products/search`, and PLG has its own
// notion of both: a pairing's *platform* is not a WSO2 product, and PLG's
// caller is not entity-service's. The prefix is what lets the two coexist with
// neither side changing. Confirmed mechanically before the merge: 28 PLG routes
// against 132 of entity-service's, zero path overlaps.
//
// `GET /plg/health` is deliberately absent. entity-service has its own
// `/health`, and a second liveness endpoint answering for one application
// inside a shared service is a probe that lies.
func registerPLGRoutes(mux *http.ServeMux, db *pgxpool.Pool, access service.AccessService) {
	registerPLGRoutesWith(func(pattern string, guard routeGuard, h http.HandlerFunc) {
		mux.HandleFunc(pattern, guard(h))
	}, db, access)
}

// routeGuard wraps a PLG handler in its access check.
type routeGuard func(http.HandlerFunc) http.HandlerFunc

// registerPLGRoutesWith registers every PLG route through handle, which gets the
// route's guard separately from its handler. Every route goes through `internal`
// (internalOnly) unless it is registered with serviceOnly, so a new route is
// guarded by default and a missing guard is a deliberate choice a reader can
// see. A test passes its own handle to list the patterns and their guards.
func registerPLGRoutesWith(handle func(pattern string, guard routeGuard, h http.HandlerFunc), db *pgxpool.Pool, access service.AccessService) {
	internal := func(pattern string, h http.HandlerFunc) {
		handle(pattern, func(next http.HandlerFunc) http.HandlerFunc { return internalOnly(access, next) }, h)
	}
	serviceRoute := func(pattern string, h http.HandlerFunc) {
		handle(pattern, func(next http.HandlerFunc) http.HandlerFunc { return serviceOnly(access, next) }, h)
	}
	// Reference data — the platform catalogue and the lifecycle stages.
	referenceRepo := repository.NewReferenceRepository(db)
	referenceHandler := handler.NewPlgReferenceHandler(service.NewReferenceService(referenceRepo))

	// The shared "user" table. Search only: PLG reads the CS team, it does not
	// administer it, so there is no insert, update or delete path anywhere in
	// the slice. Every query is restricted to INTERNAL staff — see
	// plg_users_repo.go, where that condition is prepended rather than left to
	// the caller.
	//
	// Being ACTIVE is a separate filter and the caller chooses it: an owner
	// picker asks for active engineers only, while an attribution lookup does
	// not, because a note written by someone who has since left must still
	// render their name. The BFF's identity middleware — the gate on every PLG
	// route — asks for both.
	userRepo := repository.NewPlgUserRepository(db)
	usersHandler := handler.NewPlgUsersHandler(service.NewPlgUserService(userRepo))

	organizationRepo := repository.NewOrganizationRepository(db)
	organizationHandler := handler.NewPlgOrganizationHandler(
		service.NewOrganizationService(organizationRepo))

	// The pairing repository takes the playbook repository: the product tab
	// serves the playbooks available at the pairing's stage, and which ones
	// those are follows from its health.
	playbookRepo := repository.NewPlaybookRepository(db)
	playbookHandler := handler.NewPlgPlaybookHandler(service.NewPlaybookService(playbookRepo))

	pairingRepo := repository.NewOrgPlatformRepository(db, playbookRepo)
	pairingHandler := handler.NewPlgPairingHandler(service.NewPairingService(pairingRepo))

	ingestHandler := handler.NewPlgIngestHandler(service.NewIngestService(
		repository.NewIngestRepository(db), repository.NewFailureRepository(db)))

	analyticsRepo := repository.NewAnalyticsRepository(db)
	analyticsHandler := handler.NewPlgAnalyticsHandler(service.NewAnalyticsService(analyticsRepo))

	// --- reference -----------------------------------------------------------
	internal("GET /plg/products", referenceHandler.ListProducts)
	internal("GET /plg/lifecycle", referenceHandler.Lifecycle)
	internal("POST /plg/users/search", usersHandler.SearchUsers)

	// --- organisations -------------------------------------------------------
	internal("POST /plg/organizations/search", organizationHandler.SearchOrganizations)
	// Returns a registered email, owner user id and organisation name, so it is
	// internal-only. Not serviceOnly: the portal backend forwards the user's id
	// token on this call (the reveal flow), which serviceOnly would refuse.
	internal("POST /plg/organizations/identities", organizationHandler.Identities)
	internal("POST /plg/organizations/aggregate", organizationHandler.AggregateOrganizations)
	internal("GET /plg/organizations/{organizationId}", organizationHandler.GetOrganization)
	internal("PATCH /plg/organizations/{organizationId}", organizationHandler.PatchOrganization)

	// --- the product tab: one organisation, one platform ---------------------
	internal("GET /plg/organizations/{organizationId}/products/{productCode}",
		pairingHandler.GetPairing)
	internal("PATCH /plg/organizations/{organizationId}/products/{productCode}",
		pairingHandler.PatchPairing) // W2
	internal("POST /plg/organizations/{organizationId}/products/{productCode}/playbook-runs",
		pairingHandler.AttachPlaybook) // W3
	internal("POST /plg/organizations/{organizationId}/products/{productCode}/notes",
		pairingHandler.CreateNote) // S2

	// --- playbook execution --------------------------------------------------
	internal("DELETE /plg/playbook-runs/{playbookRunId}", pairingHandler.DetachRun) // W4
	internal("PATCH /plg/playbook-run-tasks/{taskId}", pairingHandler.PatchRunTask) // W5
	internal("PATCH /plg/notes/{noteId}", pairingHandler.UpdateNote)                // W6

	// Two small reads the BFF needs to apply its own rules: the shape lets it
	// reject a value a task cannot hold, by name, before writing; the location
	// turns a pairing id into the org+product the portal addresses it by.
	internal("GET /plg/playbook-run-tasks/{taskId}/shape", pairingHandler.GetRunTaskShape)
	internal("GET /plg/pairings/{orgPlatformId}/location", pairingHandler.LocatePairing)

	// --- registrations -------------------------------------------------------
	internal("POST /plg/registrations/search", pairingHandler.SearchRegistrations)
	internal("POST /plg/registrations/volume-trend", pairingHandler.RegistrationVolumeTrend)
	internal("POST /plg/registrations/aggregate", pairingHandler.AggregateRegistrations)
	internal("POST /plg/registrations/{orgPlatformId}/acknowledge",
		pairingHandler.Acknowledge) // W1

	// --- playbook templates --------------------------------------------------
	internal("GET /plg/playbooks", playbookHandler.ListPlaybooks)
	internal("GET /plg/playbooks/{playbookId}", playbookHandler.GetPlaybook)
	internal("POST /plg/products/{productCode}/playbooks", playbookHandler.CreatePlaybook)  // W7
	internal("PATCH /plg/playbooks/{playbookId}", playbookHandler.PatchPlaybook)            // S3
	internal("PUT /plg/playbooks/{playbookId}/tasks", playbookHandler.ReplacePlaybookTasks) // W8
	internal("DELETE /plg/playbooks/{playbookId}", playbookHandler.DeletePlaybook)          // S4

	// --- ingest --------------------------------------------------------------
	// Only the plg_moesif_sync job calls these: a service credential, never a
	// user token, and a client in M2M_CLIENT_IDS.
	serviceRoute("POST /plg/registrations/ingest", ingestHandler.Register) // I1
	serviceRoute("POST /plg/ingest-failures", ingestHandler.RecordFailure) // I2

	// --- registration validation ---------------------------------------------
	// The plg_registration_validation job only: a user token gets 403.
	validationHandler := handler.NewPlgValidationHandler(
		service.NewValidationService(repository.NewValidationRepository(db)))
	serviceRoute("POST /plg/registrations/validation-queue", validationHandler.Queue)
	serviceRoute("PUT /plg/pairings/{orgPlatformId}/registration-validation", validationHandler.Apply)

	// --- analytics -----------------------------------------------------------
	// The work queue is a POST search because it takes eight repeatable filter
	// dimensions; the dashboard is a GET because it takes two optional dates.
	internal("GET /plg/analytics/dashboard", analyticsHandler.Dashboard)
	internal("POST /plg/analytics/dashboard/registrations", analyticsHandler.DashboardDrilldown)
	// The weekly report's table: owner user ids, so a service credential only.
	serviceRoute("POST /plg/analytics/eligible-corporate-registrations", analyticsHandler.EligibleCorporateRegistrations)
	internal("POST /plg/work-queue/search", analyticsHandler.SearchWorkQueue)
}

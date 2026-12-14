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
	"context"
	"fmt"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"golang.org/x/sync/errgroup"
)

// CatalogRepository backs the service-request catalog reads (POST
// /catalogs/search, GET /catalogs/{catalogId}/items/{catalogItemId}/variables)
// from sr_category, catalog_item, catalog_item_category, catalog_variable and
// sr_category_routing_rule (migrations 000067-000071).
//
// "Catalog" in this data source's response is an sr_category row: it's the
// only catalog-level entity here with both a UUID and a display name.
// ServiceNow's own sc_catalog level was collapsed into sr_category.catalog, a
// plain enum (migration 0068), so there is no per-catalog UUID to return
// instead -- and the customer portal renders each "catalog" as a card of
// catalog items, which is what an sr_category is.
type CatalogRepository interface {
	// SearchCatalogs returns the catalogs (sr_category rows) that have at least
	// one catalog item available for the given deployed product, each with its
	// available items, plus the total catalog count before pagination. Returns
	// a NotFoundError if the deployed product does not exist.
	//
	// includeCSMOnly is whether the caller is WSO2 staff in the CSM portal:
	// when false, catalog items marked csm_only (migration 0311) are left out,
	// and so is a catalog left with no items.
	SearchCatalogs(ctx context.Context, deployedProductID string, includeCSMOnly bool, pagination domain.Pagination) ([]domain.Catalog, int, error)
	// GetCatalogItemVariables returns the variables (form fields) of the
	// catalog item, ordered by their "order" column. Returns a NotFoundError
	// if the item does not belong to the catalog, or is csm_only and
	// includeCSMOnly is false (the same answer, so a customer can't tell a
	// staff-only item exists).
	GetCatalogItemVariables(ctx context.Context, catalogID, catalogItemID string, includeCSMOnly bool) ([]domain.CatalogItemVariable, error)
	// IsCatalogItemCSMOnly reports whether the catalog item is marked
	// csm_only. An unknown id answers false: it can't be raised anyway.
	IsCatalogItemCSMOnly(ctx context.Context, catalogItemID string) (bool, error)
}

type catalogRepo struct {
	db *Scoped
}

// NewCatalogRepository constructs a CatalogRepository whose queries run under the
// caller identity on ctx (it reads deployed_product, which has row-level security).
func NewCatalogRepository(db *Scoped) CatalogRepository {
	return &catalogRepo{db: db}
}

// availableCatalogItemsCTE resolves, for the deployed product bound to $1,
// which catalog items sr_category_routing_rule (migration 0072) makes
// available. A rule matches when its product_unit equals the deployed
// product's product.unit AND its classification equals
// deployed_product.product_category -- both pairs share a label set
// (product_unit_enum; PDP/MS/PS/CL/PC) but are distinct enum types, hence the
// ::TEXT casts. A NULL product_unit/classification on the RULE is a wildcard
// ("any").
//
// The two attributes are treated differently when the DEPLOYED PRODUCT's own
// value is NULL, because the staging data differs: product.unit is NULL for
// every product (17/17), and 214 deployed products have no product at all --
// a systemic data gap, so a strict unit comparison could never match any rule
// that names a unit and the catalog would always be empty. An unknown unit is
// therefore not treated as a conflict (unit is only compared when both sides
// are known). deployed_product.product_category, by contrast, is populated
// for most rows, so a NULL there is a per-record gap: such a deployed product
// only matches rules that don't require a specific classification, rather
// than being shown every classification's items. TODO: once product.unit is
// populated, make unit strict again.
//
// $2 is includeCSMOnly: an item marked catalog_item.csm_only (migration 0311)
// is available only when it is true, i.e. to WSO2 staff in the CSM portal.
//
// Staff may raise a csm_only item on a product the project's own type doesn't
// allow service requests on (CreateCase skips that check for it, and the CSM
// portal backend opens such projects and products), so for staff every other
// item is offered only where the project's own type allows a service request
// on the product: srAccessForProject's rule plus project_type.sr_product_categories.
// A project with no type is not restricted, as at create
// (validateDeployedProductCategoryForType). Customers ($2 false) get the
// routing rules alone, as before.
//
// A csm_only item matches a rule's product_unit only when the product's unit is
// known and equal, not when it is unknown: it is raised on a customer's behalf
// for given product lines (a Component Log Request is for CDP Choreo, Bijira
// and Devant), and the cloud products, which have no unit, would otherwise all
// match. Their unit is taken from their product line: "WSO2 Developer Platform"
// (CDP Choreo) is CHOREO, Bijira and Devant are BIJIRA and DEVANT, like their
// installable counterparts; Asgardeo stays unknown. A recorded unit always wins.
const availableCatalogItemsCTE = `
	WITH dp AS (
		SELECT p.unit::TEXT AS unit,
		       COALESCE(p.unit::TEXT, CASE WHEN p.category = 'SERVICE' THEN
		                                   CASE p.name WHEN 'WSO2 Developer Platform' THEN 'CHOREO'
		                                               WHEN 'Bijira' THEN 'BIJIRA'
		                                               WHEN 'Devant' THEN 'DEVANT' END END) AS staff_only_unit,
		       d.product_category::TEXT AS classification,
		       (pt.id IS NULL OR COALESCE(
		         CASE WHEN pt.name = '` + cloudSupportProjectTypeName + `' THEN pr.is_pdp_subscription
		              ELSE pt.has_service_request_write_access END
		         AND (COALESCE(cardinality(pt.sr_product_categories), 0) = 0
		              OR d.product_category = ANY(pt.sr_product_categories)),
		         FALSE)) AS type_allows_sr
		FROM deployed_product d
		LEFT JOIN product p ON p.id = d.product_id
		LEFT JOIN deployment dep ON dep.id = d.deployment_id
		LEFT JOIN project pr ON pr.id = COALESCE(d.project_id, dep.project_id)
		LEFT JOIN project_type pt ON pt.id = pr.project_type_id
		WHERE d.id = $1
	),
	available AS (
		SELECT DISTINCT r.catalog_item_id
		FROM sr_category_routing_rule r
		JOIN catalog_item ci ON ci.id = r.catalog_item_id
		CROSS JOIN dp
		WHERE (r.product_unit IS NULL
		       OR (ci.csm_only AND r.product_unit::TEXT = dp.staff_only_unit)
		       OR (NOT ci.csm_only AND (dp.unit IS NULL OR r.product_unit::TEXT = dp.unit)))
		  AND (r.classification IS NULL OR r.classification::TEXT = dp.classification)
		  AND (NOT ci.csm_only OR $2::BOOLEAN)
		  AND (ci.csm_only OR NOT $2::BOOLEAN OR dp.type_allows_sr)
	)`

// catalogsWithAvailableItems is the shared FROM/WHERE for the count and page
// queries: active categories with at least one available item.
const catalogsWithAvailableItems = `
	FROM sr_category c
	WHERE c.is_active IS DISTINCT FROM FALSE
	  AND EXISTS (
		SELECT 1 FROM catalog_item_category cic
		JOIN available a ON a.catalog_item_id = cic.catalog_item_id
		WHERE cic.sr_category_id = c.id
	  )`

// SearchCatalogs implements CatalogRepository.
func (r *catalogRepo) SearchCatalogs(ctx context.Context, deployedProductID string, includeCSMOnly bool, pagination domain.Pagination) ([]domain.Catalog, int, error) {
	var exists bool
	if err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deployed_product WHERE id = $1)`, deployedProductID).Scan(&exists); err != nil {
		return nil, 0, fmt.Errorf("check deployed product: %w", err)
	}
	if !exists {
		return nil, 0, &apierror.NotFoundError{Msg: "deployed product not found"}
	}

	var total int
	catalogs := make([]domain.Catalog, 0, pagination.Limit)

	eg, egCtx := errgroup.WithContext(ctx)

	eg.Go(func() error {
		if err := r.db.QueryRow(egCtx, availableCatalogItemsCTE+` SELECT COUNT(*) `+catalogsWithAvailableItems, deployedProductID, includeCSMOnly).Scan(&total); err != nil {
			return fmt.Errorf("count catalogs: %w", err)
		}
		return nil
	})

	eg.Go(func() error {
		rows, err := r.db.Query(egCtx,
			availableCatalogItemsCTE+` SELECT c.id, c.name `+catalogsWithAvailableItems+`
			 ORDER BY c.name, c.id LIMIT $3 OFFSET $4`,
			deployedProductID, includeCSMOnly, pagination.Limit, pagination.Offset)
		if err != nil {
			return fmt.Errorf("query catalogs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			c := domain.Catalog{CatalogItems: []domain.CatalogItem{}}
			if err := rows.Scan(&c.ID, &c.Name); err != nil {
				return fmt.Errorf("scan catalog: %w", err)
			}
			catalogs = append(catalogs, c)
		}
		return rows.Err()
	})

	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}
	if len(catalogs) == 0 {
		return catalogs, total, nil
	}

	ids := make([]string, len(catalogs))
	byID := make(map[string]int, len(catalogs))
	for i, c := range catalogs {
		ids[i] = c.ID
		byID[c.ID] = i
	}

	rows, err := r.db.Query(ctx,
		availableCatalogItemsCTE+`
		 SELECT cic.sr_category_id, ci.id, ci.name
		 FROM catalog_item_category cic
		 JOIN catalog_item ci ON ci.id = cic.catalog_item_id
		 JOIN available a ON a.catalog_item_id = ci.id
		 WHERE cic.sr_category_id = ANY($3::text[]::uuid[])
		 ORDER BY ci.name, ci.id`,
		deployedProductID, includeCSMOnly, ids)
	if err != nil {
		return nil, 0, fmt.Errorf("query catalog items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var categoryID string
		var item domain.CatalogItem
		if err := rows.Scan(&categoryID, &item.ID, &item.Name); err != nil {
			return nil, 0, fmt.Errorf("scan catalog item: %w", err)
		}
		if i, ok := byID[categoryID]; ok {
			catalogs[i].CatalogItems = append(catalogs[i].CatalogItems, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate catalog items: %w", err)
	}
	return catalogs, total, nil
}

// GetCatalogItemVariables implements CatalogRepository.
//
// catalog_variable (migration 0071) carries id/name/question_text/type/order/
// is_mandatory/is_active/default_value, plus read_only/hidden/reference_table/
// max_length/validation_name/validation_regex/validation_message (migration
// 0125). Choices come from the sibling catalog_variable_choice table (also
// migration 0125), fetched in a second batched query keyed by variable id to
// avoid N+1 (same ANY($...::uuid[]) pattern SearchCatalogs already uses above
// for catalog items). This data is kept in sync from the backing data source
// by a separate service, not written here.
func (r *catalogRepo) GetCatalogItemVariables(ctx context.Context, catalogID, catalogItemID string, includeCSMOnly bool) ([]domain.CatalogItemVariable, error) {
	var belongs bool
	if err := r.db.QueryRow(ctx,
		`SELECT EXISTS (
			SELECT 1 FROM catalog_item_category cic
			JOIN catalog_item ci ON ci.id = cic.catalog_item_id
			WHERE cic.sr_category_id = $1 AND cic.catalog_item_id = $2
			  AND (NOT ci.csm_only OR $3::BOOLEAN))`,
		catalogID, catalogItemID, includeCSMOnly).Scan(&belongs); err != nil {
		return nil, fmt.Errorf("check catalog item: %w", err)
	}
	if !belongs {
		return nil, &apierror.NotFoundError{Msg: "catalog item not found in this catalog"}
	}

	rows, err := r.db.Query(ctx,
		`SELECT id, question_text, "order", type, name, is_mandatory,
		        (is_active IS DISTINCT FROM FALSE), default_value,
		        read_only, hidden, reference_table, max_length,
		        validation_name, validation_regex, validation_message
		 FROM catalog_variable
		 WHERE catalog_item_id = $1
		 ORDER BY "order" NULLS LAST, id`, catalogItemID)
	if err != nil {
		return nil, fmt.Errorf("query catalog variables: %w", err)
	}
	defer rows.Close()

	out := []domain.CatalogItemVariable{}
	ids := make([]string, 0)
	for rows.Next() {
		var (
			v                                                  domain.CatalogItemVariable
			questionText, typ                                  *string
			order                                              *int
			mandatory, readOnly, hidden                        *bool
			name, defaultValue, referenceTable                 *string
			maxLength                                          *int
			validationName, validationRegex, validationMessage *string
		)
		if err := rows.Scan(&v.ID, &questionText, &order, &typ, &name, &mandatory,
			&v.Active, &defaultValue, &readOnly, &hidden, &referenceTable, &maxLength,
			&validationName, &validationRegex, &validationMessage); err != nil {
			return nil, fmt.Errorf("scan catalog variable: %w", err)
		}
		// question_text/type/order/is_mandatory/read_only/hidden are nullable
		// columns, but the response fields are plain (non-pointer) values --
		// NULL becomes the zero value rather than an error.
		v.QuestionText = stringOrEmpty(questionText)
		v.Type = stringOrEmpty(typ)
		if order != nil {
			v.Order = *order
		}
		v.Mandatory = mandatory != nil && *mandatory
		v.ReadOnly = readOnly != nil && *readOnly
		v.Hidden = hidden != nil && *hidden
		v.Name = name
		v.DefaultValue = defaultValue
		v.MaxLength = maxLength
		v.ReferenceTable = referenceTable
		if validationName != nil {
			v.Validation = &domain.CatalogVariableValidation{
				Name:    *validationName,
				Regex:   stringOrEmpty(validationRegex),
				Message: stringOrEmpty(validationMessage),
			}
		}
		out = append(out, v)
		ids = append(ids, v.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate catalog variables: %w", err)
	}
	if len(out) == 0 {
		return out, nil
	}

	choiceRows, err := r.db.Query(ctx,
		`SELECT catalog_variable_id, value, text, "order"
		 FROM catalog_variable_choice
		 WHERE catalog_variable_id = ANY($1::text[]::uuid[])
		   AND is_inactive IS DISTINCT FROM TRUE
		 ORDER BY catalog_variable_id, "order" NULLS LAST`, ids)
	if err != nil {
		return nil, fmt.Errorf("query catalog variable choices: %w", err)
	}
	defer choiceRows.Close()

	choicesByVariable := make(map[string][]domain.CatalogVariableChoice)
	for choiceRows.Next() {
		var variableID string
		var c domain.CatalogVariableChoice
		if err := choiceRows.Scan(&variableID, &c.Value, &c.Text, &c.Order); err != nil {
			return nil, fmt.Errorf("scan catalog variable choice: %w", err)
		}
		choicesByVariable[variableID] = append(choicesByVariable[variableID], c)
	}
	if err := choiceRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate catalog variable choices: %w", err)
	}

	for i := range out {
		// Omitted entirely rather than emitted as an empty list (see
		// domain.CatalogItemVariable.Choices' own doc comment) -- only set
		// when the variable actually has active choice rows.
		if cs := choicesByVariable[out[i].ID]; len(cs) > 0 {
			out[i].Choices = cs
		}
	}
	return out, nil
}

// IsCatalogItemCSMOnly implements CatalogRepository.
func (r *catalogRepo) IsCatalogItemCSMOnly(ctx context.Context, catalogItemID string) (bool, error) {
	var csmOnly bool
	if err := r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM catalog_item WHERE id = $1 AND csm_only)`,
		catalogItemID).Scan(&csmOnly); err != nil {
		return false, fmt.Errorf("check catalog item csm_only: %w", err)
	}
	return csmOnly, nil
}

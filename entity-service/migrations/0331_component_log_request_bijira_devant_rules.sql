-- Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
--
-- WSO2 LLC. licenses this file to you under the Apache License,
-- Version 2.0 (the "License"); you may not use this file except
-- in compliance with the License.
-- You may obtain a copy of the License at
--
-- http://www.apache.org/licenses/LICENSE-2.0
--
-- Unless required by applicable law or agreed to in writing,
-- software distributed under the License is distributed on an
-- "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
-- KIND, either express or implied.  See the License for the
-- specific language governing permissions and limitations
-- under the License.

-- Offer the "Component Log Request" catalog item (migration 0312) on CDP Bijira
-- and Devant deployments too, next to CDP Choreo (0313's "CL + CHOREO"); they
-- run on the same CDP clusters. Asgardeo is deliberately not routed.
--
-- The cloud Bijira and Devant products have no product.unit recorded; for a
-- staff-only item like this one, the catalog takes it from their product line
-- (catalog_repo.go, availableCatalogItemsCTE), so these rules match them and
-- not the other cloud products.
--
-- Fixed ids keep the rows identical across environments and the migration safe
-- to re-run.
INSERT INTO sr_category_routing_rule (id, created_on, updated_on, created_by, updated_by,
                                      "order", classification, product_unit, catalog_item_id)
SELECT r.id::UUID, now(), now(), 'system', 'system',
       65, 'CL'::sr_category_routing_rule_classification_enum, r.unit::product_unit_enum, ci.id
FROM (VALUES
        ('eb324eba-e38b-41da-9ad5-c3ef25888f14', 'BIJIRA'),
        ('db654177-fd19-4350-aab8-1ab1991729bf', 'DEVANT')
     ) AS r (id, unit)
JOIN catalog_item ci ON ci.id = '9d48f18f-0ae3-466b-b0ab-fdd14038864b'
ON CONFLICT (id) DO NOTHING;

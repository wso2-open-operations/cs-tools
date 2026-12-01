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

-- PLG: an id-only (cloud) organisation inherits nothing, so fields_inherited is
-- true only for a named organisation with no country of its own. The column list
-- and order are those of 0278. Safe to re-run.

CREATE OR REPLACE VIEW plg_organization_v AS
SELECT o.id                    AS organization_id,
       o.organization_name,
       o.created_on,
       o.registered_user,
       p.email                 AS registered_email,
       NULLIF(TRIM(BOTH ' ' FROM COALESCE(p.first_name, '') || ' ' ||
                                 COALESCE(p.last_name, '')), '') AS registered_name,

       o.plg_cs_owner,
       u.email                 AS plg_cs_owner_email,
       u.display_name          AS plg_cs_owner_name,
       u.is_active                AS plg_cs_owner_active,

       o.moesif_company_id,

       COALESCE(o.country_name, (
           SELECT o2.country_name FROM plg_organization o2
           WHERE o2.registered_user = o.registered_user AND o2.country_name IS NOT NULL
           ORDER BY o2.created_on LIMIT 1))                      AS country_name,

       COALESCE(o.company_name_from_domain, (
           SELECT o2.company_name_from_domain FROM plg_organization o2
           WHERE o2.registered_user = o.registered_user AND o2.company_name_from_domain IS NOT NULL
           ORDER BY o2.created_on LIMIT 1))                      AS company_name_from_domain,

       (o.country_name IS NULL AND o.registered_user IS NOT NULL)   AS fields_inherited
FROM   plg_organization o
-- LEFT: a cloud organisation has no registrant; its email and name are NULL.
LEFT   JOIN plg_person p  ON p.id = o.registered_user
LEFT   JOIN plg_user_v u ON u.id = o.plg_cs_owner;

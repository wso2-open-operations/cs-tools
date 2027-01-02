-- Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

-- These tables grow by appending, and readers ask for the newest rows. Autovacuum
-- re-analyzes a table after 10% of it has changed, so on a large one the
-- statistics end before the range being read and the planner expects almost no
-- rows there. 1% keeps them current; an analyze reads a fixed-size sample, so
-- running it more often stays cheap.
--
-- ANALYZE then brings the statistics up to date now rather than at the next
-- autovacuum. No BEGIN/COMMIT: each statement releases its lock when it ends.
ALTER TABLE time_card SET (autovacuum_analyze_scale_factor = 0.01);
ALTER TABLE time_card_approver SET (autovacuum_analyze_scale_factor = 0.01);
ALTER TABLE comment SET (autovacuum_analyze_scale_factor = 0.01);
ALTER TABLE work_item_activity SET (autovacuum_analyze_scale_factor = 0.01);
ALTER TABLE work_item_watcher SET (autovacuum_analyze_scale_factor = 0.01);

ANALYZE time_card;
ANALYZE time_card_approver;
ANALYZE comment;
ANALYZE work_item_activity;
ANALYZE work_item_watcher;

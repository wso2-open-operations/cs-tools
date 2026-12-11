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

-- WSO2 Cloud requests no longer store the org's handle or the user's email
-- (target_label). WSO2 Cloud's Directory API terms say not to store names,
-- handles or emails but to look them up each time, so the CSM portal now reads
-- them live and a request keeps only the target's id.
--
-- 0311 no longer creates the column; this drops it where an earlier 0311 did.
-- Nothing reads it any more. The table was never deployed, so this only
-- touches development databases. Safe to re-run.

SET lock_timeout = '5s';

ALTER TABLE wso2_cloud_request DROP COLUMN IF EXISTS target_label;

RESET lock_timeout;

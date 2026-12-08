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

-- Whether the AI tools may be used for the account. Defaults to TRUE so every existing and new account keeps working as it does today; only the CSM portal's admin switch turns it off. A constant default is a metadata-only change, so no row is rewritten. Salesforce never writes it (it is absent from the ingest's column lists), and no customer-facing route reads it.
ALTER TABLE account ADD COLUMN IF NOT EXISTS ai_tool_usage_enabled BOOLEAN NOT NULL DEFAULT TRUE;

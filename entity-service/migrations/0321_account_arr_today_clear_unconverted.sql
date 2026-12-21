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

-- arr_today used to hold Account.ARR_Now__c in the record's own currency. It now holds ARR_TODAY__c converted to USD, so a value stored before that change is not USD. Clear them; each account is filled again by its next Salesforce event or by POST /salesforce/accounts/{sfId}/refresh. Runs once, as its own file.
UPDATE account SET arr_today = NULL WHERE arr_today IS NOT NULL;

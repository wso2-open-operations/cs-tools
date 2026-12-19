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

-- PLG: a SUSPENDED subscription tier, for a customer whose trial has ended and
-- who has not bought a subscription. Kept in its own file: ALTER TYPE ... ADD
-- VALUE can't share a transaction with a statement that uses the new value.
ALTER TYPE plg_subscription_tier_enum ADD VALUE IF NOT EXISTS 'SUSPENDED';

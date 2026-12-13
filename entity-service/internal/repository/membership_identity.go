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

import "fmt"

// A project membership grants a caller access only when the person it names is
// the caller. The row's own email (project_contact.email) is the address it was
// invited under, and an address can be reused: a contact's email changes, or a
// different person later holds an address a membership still carries. So the
// address alone is not an identity.
//
// linkedMemberUserExists is the second half of every grant. It holds when the
// membership's account_contact is linked (account_contact.user_id) to a user
// who is active, is a person (EXTERNAL, or INTERNAL for the staff scoped to
// their own memberships; never SYSTEM or untyped), and whose own email is the
// caller's. A membership whose account_contact has no linked user, or a user
// with another address, grants nothing: the check fails closed.
//
// pc is the project_contact alias of the surrounding query; emailExpr is the SQL
// expression for the caller's email.
func linkedMemberUserExists(emailExpr string) string {
	return fmt.Sprintf(`EXISTS (
		SELECT 1 FROM account_contact lac
		JOIN "user" lu ON lu.id = lac.user_id
		WHERE lac.id = pc.account_contact_id
		  AND lu.is_active IS NOT FALSE
		  AND lu.user_type IN ('EXTERNAL'::user_type_enum, 'INTERNAL'::user_type_enum)
		  AND LOWER(lu.email) = LOWER(%s))`, emailExpr)
}

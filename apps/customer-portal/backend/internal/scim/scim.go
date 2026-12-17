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

package scim

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// isWso2Email reports whether email is a @wso2.com address.
func isWso2Email(email string) bool {
	return strings.HasSuffix(strings.ToLower(email), "@wso2.com")
}

// orgForEmail returns the SCIM organization the user belongs to: "internal"
// for @wso2.com addresses, "external" for everyone else (customers).
func orgForEmail(email string) string {
	if isWso2Email(email) {
		return orgInternal
	}
	return orgExternal
}

const (
	// orgInternal is the SCIM organization holding WSO2-employee (@wso2.com)
	// users; orgExternal holds customer users. See orgForEmail.
	orgInternal = "internal"
	orgExternal = "external"

	domainDefault    = "DEFAULT"
	attrName         = "name"
	attrPhoneNumbers = "phoneNumbers"
	attrUserName     = "userName"
	attrSchema       = "urn:scim:wso2:schema"

	mobilePhoneType = "mobile"
)

// SearchUser fetches SCIM data for the given email and returns the extracted
// phone number and last password update time. Returns nil, nil if no
// matching user is found in the SCIM service.
func (c *Client) SearchUser(ctx context.Context, email string) (*UserInfo, error) {
	return c.searchUser(ctx, email, []string{attrPhoneNumbers, attrUserName, attrSchema})
}

// SearchUserWithName is SearchUser that also returns the first and last name.
// The name is requested only here, for adding a person to an Internal App
// Support project, so the profile lookup keeps the attributes it had.
func (c *Client) SearchUserWithName(ctx context.Context, email string) (*UserInfo, error) {
	return c.searchUser(ctx, email, []string{attrName, attrPhoneNumbers, attrUserName, attrSchema})
}

func (c *Client) searchUser(ctx context.Context, email string, attributes []string) (*UserInfo, error) {
	startIndex := 1
	var found *scimUser

	for {
		reqBody, err := json.Marshal(scimSearchRequest{
			Domain:     domainDefault,
			Attributes: attributes,
			// RFC 7644 requires SCIM filter string literals to be quoted,
			// with embedded quotes/backslashes escaped — %q does both.
			Filter:     fmt.Sprintf("userName eq %q", email),
			StartIndex: startIndex,
		})
		if err != nil {
			return nil, fmt.Errorf("scim: encode search request: %w", err)
		}

		raw, err := c.do(ctx, http.MethodPost, "/organizations/"+orgForEmail(email)+"/users/search", reqBody)
		if err != nil {
			return nil, err
		}

		var result scimSearchResponse
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, fmt.Errorf("scim: decode search response: %w", err)
		}

		if len(result.Resources) > 0 && found == nil {
			u := result.Resources[0]
			found = &u
		}

		if result.ItemsPerPage == 0 || (startIndex+result.ItemsPerPage-1) >= result.TotalResults {
			break
		}
		startIndex += result.ItemsPerPage
	}

	if found == nil {
		return nil, nil
	}

	info := &UserInfo{
		PhoneNumber:            extractMobilePhone(*found),
		LastPasswordUpdateTime: extractLastPasswordUpdateTime(*found),
	}
	if found.Name != nil {
		info.FirstName = found.Name.GivenName
		info.LastName = found.Name.FamilyName
	}
	return info, nil
}

// UpdateUserPhone updates the mobile phone number for the given user via a
// SCIM PATCH and returns the updated phone number extracted from the response.
// email selects the SCIM organization the user lives in.
func (c *Client) UpdateUserPhone(ctx context.Context, userID, email, mobile string) (*string, error) {
	reqBody, err := json.Marshal(scimUpdateRequest{
		PhoneNumber: &scimPhonePayload{Mobile: mobile},
	})
	if err != nil {
		return nil, fmt.Errorf("scim: encode update request: %w", err)
	}

	path := "/organizations/" + orgForEmail(email) + "/users/" + url.PathEscape(userID)
	raw, err := c.do(ctx, http.MethodPatch, path, reqBody)
	if err != nil {
		return nil, err
	}

	var updatedUser scimUser
	if err := json.Unmarshal(raw, &updatedUser); err != nil {
		return nil, fmt.Errorf("scim: decode update response: %w", err)
	}

	return extractMobilePhone(updatedUser), nil
}

// extractMobilePhone returns the first phone number of type "mobile", or nil.
func extractMobilePhone(u scimUser) *string {
	for _, p := range u.PhoneNumbers {
		if p.Type == mobilePhoneType {
			v := p.Value
			return &v
		}
	}
	return nil
}

// extractLastPasswordUpdateTime returns the lastPasswordUpdateTime from the
// WSO2 SCIM extension schema, or nil.
func extractLastPasswordUpdateTime(u scimUser) *string {
	if u.SchemaScope != nil {
		return u.SchemaScope.LastPasswordUpdateTime
	}
	return nil
}

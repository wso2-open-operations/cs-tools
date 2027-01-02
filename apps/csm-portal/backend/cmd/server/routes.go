// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package main

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// Route registration is split by feature area into the routes_*.go files of
// this package. main builds the two registrars below and passes them, with the
// handlers each area needs, to that area's register function.
//
// The server's mux picks the most specific matching pattern whatever the
// registration order, and panics on two conflicting patterns whichever comes
// first, so the order of the register calls and of the routes inside a file
// changes nothing.

// routeFunc registers one route behind a single required permission (see
// AccessGuard.Require). There is no default permission: a route cannot be
// registered without one.
type routeFunc func(pattern string, perm handler.Permission, h http.HandlerFunc)

// routeAllFunc registers one route that needs every listed permission (see
// AccessGuard.RequireAll).
type routeAllFunc func(pattern string, h http.HandlerFunc, perms ...handler.Permission)

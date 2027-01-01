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

package domain

// CatalogItem is a reference to a catalog item within a catalog.
type CatalogItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Catalog represents a service catalog containing one or more catalog items.
type Catalog struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	CatalogItems []CatalogItem `json:"catalogItems"`
}

// SearchCatalogsRequest is the input for POST /catalogs/search.
// DeployedProductID scopes the search to catalogs available for that deployed product.
type SearchCatalogsRequest struct {
	DeployedProductID string     `json:"deployedProductId"`
	Pagination        Pagination `json:"pagination"`
}

// SearchCatalogsResponse is the paginated result of a catalog search.
type SearchCatalogsResponse struct {
	Catalogs []Catalog `json:"catalogs"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
}

// CatalogItemVariable describes a single variable (form field) on a catalog item.
type CatalogItemVariable struct {
	ID           string `json:"id"`
	QuestionText string `json:"questionText"`
	Order        int    `json:"order"`
	Type         string `json:"type"`
	// Choices lists the selectable options for a choice-based variable, in the
	// order the backing data source returns them. Most variables are free-text
	// and carry none, so the field is omitted entirely rather than emitted as
	// an empty list on every variable.
	Choices []CatalogVariableChoice `json:"choices,omitempty"`
	// Name is the key this variable writes into the case's variable data.
	Name *string `json:"name"`
	// Mandatory reports whether the backing data source marks this variable
	// mandatory. Not enforced on case create -- a caller intending to require it
	// must check this client-side.
	Mandatory bool `json:"mandatory"`
	// Active reports whether the variable is active on the catalog item.
	Active bool `json:"active"`
	// ReadOnly reports whether the variable is read-only on the form.
	ReadOnly bool `json:"readOnly"`
	// Hidden reports whether the variable is hidden on the form.
	Hidden bool `json:"hidden"`
	// DefaultValue is the variable's declared default, or nil if it has none.
	DefaultValue *string `json:"defaultValue"`
	// MaxLength is the declared maximum length for a text-type variable, or nil
	// if undeclared.
	MaxLength *int `json:"maxLength"`
	// ReferenceTable is the backing table name for a reference-type variable, or
	// nil for any other type.
	ReferenceTable *string `json:"referenceTable"`
	// Validation is the named validation rule the backing data source declares
	// for this variable's value, or nil if it declares none.
	Validation *CatalogVariableValidation `json:"validation"`
}

// CatalogVariableValidation is a named validation rule the backing data source declares for a
// catalog item variable's value.
type CatalogVariableValidation struct {
	Name    string `json:"name"`
	Regex   string `json:"regex"`
	Message string `json:"message"`
}

// CatalogVariableChoice is one selectable option on a choice-based catalog item
// variable: Value is what a case create submits for it, Text the label shown to
// the user, and Order its position in the list. All three are pointers because
// the backing data source can genuinely leave any of them unset, and an absent
// value must be null rather than "" or 0.
type CatalogVariableChoice struct {
	Value *string `json:"value"`
	Text  *string `json:"text"`
	Order *int    `json:"order"`
}

// GetCatalogItemVariablesResponse is the response for
// GET /catalogs/{catalogId}/items/{catalogItemId}/variables.
type GetCatalogItemVariablesResponse struct {
	Variables []CatalogItemVariable `json:"variables"`
}

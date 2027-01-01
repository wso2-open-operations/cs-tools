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

// ---------------------------------------------------------------------------
// Service catalogs (ServiceNow only) — drive service-request creation
// ---------------------------------------------------------------------------

/** A catalog item (request form) within a catalog. */
export interface BeCatalogItemRef {
  id: string;
  name?: string;
}

/** A service catalog and the catalog items it offers. */
export interface BeCatalogRef {
  id: string;
  name?: string;
  catalogItems?: BeCatalogItemRef[];
}

/** Request body for `POST /catalogs/search`. */
export interface BeSearchCatalogsPayload {
  /** Deployed product to scope catalogs to (required). */
  deployedProductId: string;
  pagination?: { offset?: number; limit?: number };
}

/** `POST /catalogs/search` response. */
export interface BeSearchCatalogsResponse {
  catalogs?: BeCatalogRef[];
  total?: number;
  limit?: number;
  offset?: number;
}

/**
 * One selectable option on a choice-type catalog-item variable. Note the
 * asymmetry with {@link BeCatalogItemVariable.choices}: the array itself is
 * omitted when the variable has no choices, but once present every option
 * object carries all three keys, each of which may be `null`. An option whose
 * `value` is `null` cannot be submitted and is skipped by the form.
 */
export interface BeCatalogItemVariableChoice {
  /** Submitted value. `null` for a malformed option — not renderable. */
  value: string | null;
  /** Display label; falls back to `value` when `null`. */
  text: string | null;
  /** Display order within the choice list. */
  order: number | null;
}

/**
 * A single resolved validation rule for a catalog variable (`question_regex`),
 * or `null`/absent when the variable declares no `validate_regex`, or the
 * referenced rule is inactive.
 */
export interface BeCatalogItemVariableValidation {
  name: string;
  regex: string;
  /** Human-readable message to show when the pattern doesn't match. */
  message: string;
}

/**
 * A catalog-item variable (form field). The contract carries the question
 * text, display order, a free-form `type` hint and, for choice-type
 * variables, the list of selectable options.
 *
 * The nine keys from `name` down are additive (2026-08-21) — see
 * `CHANGES-sr-variable-metadata.md`. `hasMandatory` (above) is a
 * pre-existing, permanently-broken flag (`getValue('mandatory') === 'true'`
 * on a boolean column never actually matches) and is NOT the field to use;
 * `mandatory` below is. `active`/`hidden` are surfaced as read data (the
 * endpoint has always returned inactive/hidden variables; now a caller can
 * tell), so the form should skip rendering a variable where either is true.
 */
export interface BeCatalogItemVariable {
  id: string;
  questionText?: string;
  order?: number;
  type?: string;
  /**
   * Selectable options for a choice-type variable. Omitted entirely (never
   * `null`, never `[]`) on non-choice variables.
   */
  choices?: BeCatalogItemVariableChoice[];
  /** Always broken — see the doc comment above. Present for completeness only. */
  hasMandatory?: boolean;

  /** The key this variable writes into the case payload's `variables[].id`
   * mapping is still `id` above; `name` is the underlying SN field name,
   * informational only. */
  name?: string;
  /** Correct required-ness flag — use this, not `hasMandatory`. */
  mandatory?: boolean;
  /** `false` for an inactive variable; the endpoint still returns these. */
  active?: boolean;
  /** `read_only` in ServiceNow — render disabled, not hidden. */
  readOnly?: boolean;
  /** `hidden` in ServiceNow — do not render this variable at all. */
  hidden?: boolean;
  defaultValue?: string | null;
  /** Declared max length for a text-type variable, parsed from ServiceNow's
   * `attributes` string; `null` when not declared. */
  maxLength?: number | null;
  /**
   * The referenced table name for a reference-type variable (e.g.
   * `sys_user_group`), or `null`. There is no dedicated reference-picker
   * component in this portal yet — a variable carrying this key still
   * renders through the existing type/choice heuristics (a plain text input
   * if it has no `choices`), same as before this field existed. Building a
   * real searchable picker keyed off `referenceTable` is a follow-up, not
   * done here — see this feature's `/help` note.
   */
  referenceTable?: string | null;
  validation?: BeCatalogItemVariableValidation | null;
}

/** `GET /catalogs/{catalogId}/items/{catalogItemId}/variables` response. */
export interface BeGetCatalogItemVariablesResponse {
  variables?: BeCatalogItemVariable[];
}

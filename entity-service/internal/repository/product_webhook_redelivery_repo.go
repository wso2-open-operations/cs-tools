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

import (
	"context"
	"fmt"
)

// productWebhookRedeliveryLockKey is the session advisory lock one webhook
// redelivery call holds, so two calls never run at once.
const productWebhookRedeliveryLockKey int64 = 0x7064_7264_0000_0001

// MappedProductRepo is the owner and name of a repository product discussions are filed in,
// as product_repo_mapping spells it (trimmed).
type MappedProductRepo struct {
	Owner, Repository string
}

// ProductWebhookRedeliveryRepository is what the webhook redelivery needs from the
// database: the product repositories it may touch, and its call lock.
type ProductWebhookRedeliveryRepository interface {
	// ListProductRepositories returns the distinct repositories of product_repo_mapping.
	ListProductRepositories(ctx context.Context) ([]MappedProductRepo, error)
	// TryRedeliveryLock takes the session advisory lock; ok is false when another
	// call holds it. release must be called once when ok is true.
	TryRedeliveryLock(ctx context.Context) (release func(), ok bool, err error)
}

type productWebhookRedeliveryRepo struct {
	db *Scoped
}

// NewProductWebhookRedeliveryRepository returns the Postgres implementation.
func NewProductWebhookRedeliveryRepository(db *Scoped) ProductWebhookRedeliveryRepository {
	return &productWebhookRedeliveryRepo{db: db}
}

// ListProductRepositories implements ProductWebhookRedeliveryRepository. Like the reconcile's
// mapping joins it trims both names and compares them case-insensitively, and does not look at
// is_active; the spelling returned is one of the rows' own (the engineering entity picks its token
// by the organisation's name).
func (r *productWebhookRedeliveryRepo) ListProductRepositories(ctx context.Context) ([]MappedProductRepo, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT MIN(btrim(owner)), MIN(btrim(repository)) FROM product_repo_mapping
		 WHERE btrim(owner) <> '' AND btrim(repository) <> ''
		 GROUP BY lower(btrim(owner)), lower(btrim(repository))
		 ORDER BY lower(btrim(owner)), lower(btrim(repository))`)
	if err != nil {
		return nil, fmt.Errorf("list product repositories: %w", err)
	}
	defer rows.Close()
	var out []MappedProductRepo
	for rows.Next() {
		var p MappedProductRepo
		if err := rows.Scan(&p.Owner, &p.Repository); err != nil {
			return nil, fmt.Errorf("scan product repository: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TryRedeliveryLock implements ProductWebhookRedeliveryRepository.
func (r *productWebhookRedeliveryRepo) TryRedeliveryLock(ctx context.Context) (release func(), ok bool, err error) {
	return r.db.TryAdvisoryLock(ctx, productWebhookRedeliveryLockKey)
}

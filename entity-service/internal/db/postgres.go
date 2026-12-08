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

// Package db manages the PostgreSQL connection pool for the entity service.
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
)

// NewPool creates a pgxpool connection pool for the given DSN, pings the
// database to confirm connectivity, and returns the pool ready for use.
// The caller is responsible for calling pool.Close on shutdown.
//
// maxConns/minConns/maxConnLifetime/maxConnIdleTime were fixed constants
// here (20/2/30m/5m) until they became env-configurable
// (DB_POOL_MAX_CONNS/DB_POOL_MIN_CONNS/DB_POOL_MAX_CONN_LIFETIME/
// DB_POOL_MAX_CONN_IDLE_TIME, see config.Config's own doc comments for
// those fields) — config.Load() already applies those same four values as
// its defaults when the corresponding env var is unset, so this function
// itself carries no defaults of its own any more and always receives a
// real, non-zero value from every caller.
func NewPool(ctx context.Context, dsn string, maxConns, minConns int32, maxConnLifetime, maxConnIdleTime time.Duration) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse pool config: %w", err)
	}

	// JIT off: row-level-security policies inflate the planner's cost
	// estimates into the millions even for queries that touch a few rows, which
	// crosses jit_above_cost and makes Postgres compile ~100 functions per
	// request. Measured on the real-data copy, that compile time was 60-90% of
	// the latency of cases/search and global search (e.g. 1.5s with JIT vs
	// 0.38s without). These are short OLTP queries; JIT never pays for itself.
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["jit"] = "off"

	cfg.MaxConns = maxConns
	cfg.MinConns = minConns
	cfg.MaxConnLifetime = maxConnLifetime
	cfg.MaxConnIdleTime = maxConnIdleTime

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return pool, nil
}

// NewPoolFromConfig creates the Postgres connection pool from the DB_*
// settings. Config.Validate guarantees they are all set.
func NewPoolFromConfig(cfg *config.Config) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return NewPool(ctx, cfg.DSN(), cfg.DBPoolMaxConns, cfg.DBPoolMinConns, cfg.DBPoolMaxConnLifetime, cfg.DBPoolMaxConnIdleTime)
}

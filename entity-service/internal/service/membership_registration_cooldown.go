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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"sync"
	"time"
)

const (
	// registrationRejectionCooldown is how long a membership whose
	// registration sales-entity-service rejected is left alone. The endpoint
	// runs on every profile load, and the same request gets the same answer
	// until somebody fixes the record.
	registrationRejectionCooldown = time.Hour
	// registrationCooldownMaxEntries bounds the memory the cooldown may use.
	registrationCooldownMaxEntries = 1000
)

// registrationCooldown remembers recently rejected memberships. It is held in
// the process: each replica keeps its own, and a restart clears it.
type registrationCooldown struct {
	mu    sync.Mutex
	until map[string]time.Time
	now   func() time.Time
}

func newRegistrationCooldown() *registrationCooldown {
	return &registrationCooldown{until: map[string]time.Time{}, now: time.Now}
}

func (c *registrationCooldown) active(membershipSfID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.until[membershipSfID]
	if ok && !c.now().Before(until) {
		delete(c.until, membershipSfID)
		return false
	}
	return ok
}

// start begins a cooldown. A full map first drops expired entries, then the
// one closest to expiry.
func (c *registrationCooldown) start(membershipSfID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, ok := c.until[membershipSfID]; !ok && len(c.until) >= registrationCooldownMaxEntries {
		oldest := ""
		for id, until := range c.until {
			if !now.Before(until) {
				delete(c.until, id)
			} else if oldest == "" || until.Before(c.until[oldest]) {
				oldest = id
			}
		}
		if len(c.until) >= registrationCooldownMaxEntries {
			delete(c.until, oldest)
		}
	}
	c.until[membershipSfID] = now.Add(registrationRejectionCooldown)
}

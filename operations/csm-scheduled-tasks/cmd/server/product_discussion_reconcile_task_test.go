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

package main

import (
	"testing"
	"time"

	"github.com/adhocore/gronx"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/registry"
)

type registryTask = registry.Task

func TestProductDiscussionReconcileTask(t *testing.T) {
	build := func(overrides map[string]string) (name, schedule string, attempts int, backoff time.Duration, hasHandler bool) {
		task := productDiscussionReconcileTask("https://entity.example.test", "https://auth.example.test/token", "client", "secret",
			[]string{"scope"}, overrides, nil, time.Hour)
		return task.Name, task.Schedule, task.MaxAttempts, task.RetryBackoff, task.Handler != nil
	}
	name, schedule, attempts, backoff, ok := build(nil)
	if name != "product_discussion_reconcile" || schedule != "0 * * * *" || attempts != 1 || backoff != 0 || !ok {
		t.Errorf("task = %q %q %d %v %v", name, schedule, attempts, backoff, ok)
	}
	if !gronx.IsValid(schedule) {
		t.Errorf("default schedule %q is not a valid cron expression", schedule)
	}
	// SUB_CRON_SCHEDULES overrides it, as for every sub-cron.
	if _, schedule, _, _, _ = build(map[string]string{"product_discussion_reconcile": "15 2 * * *"}); schedule != "15 2 * * *" {
		t.Errorf("overridden schedule = %q", schedule)
	}
}

func TestProductDiscussionReconcileOffByDefault(t *testing.T) {
	for _, c := range []struct {
		val  string
		want bool
	}{{"", false}, {"true", true}, {"1", true}, {"false", false}, {"0", false}, {"garbage", false}} {
		t.Setenv("PRODUCT_DISCUSSION_RECONCILE_ENABLED", c.val)
		if got := productDiscussionReconcileEnabled(); got != c.want {
			t.Errorf("PRODUCT_DISCUSSION_RECONCILE_ENABLED=%q: enabled = %v, want %v", c.val, got, c.want)
		}
	}
}

func TestProductDiscussionWebhookRedeliveryTask(t *testing.T) {
	for _, c := range []struct {
		val  string
		want bool
	}{{"", false}, {"false", false}, {"true", true}} {
		t.Setenv("PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED", c.val)
		if got := productDiscussionWebhookRedeliveryEnabled(); got != c.want {
			t.Errorf("PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED=%q: enabled = %v, want %v", c.val, got, c.want)
		}
	}
	build := func(overrides map[string]string) registryTask {
		return productDiscussionWebhookRedeliveryTask("https://entity.example.test", "https://auth.example.test/token", "client", "secret",
			[]string{"scope"}, overrides, nil, time.Hour)
	}
	task := build(nil)
	if task.Name != "product_discussion_webhook_redelivery" || task.Schedule != "50 * * * *" || task.MaxAttempts != 1 || task.RetryBackoff != 0 || task.Handler == nil {
		t.Errorf("task = %q %q %d %v", task.Name, task.Schedule, task.MaxAttempts, task.RetryBackoff)
	}
	if !gronx.IsValid(task.Schedule) {
		t.Errorf("default schedule %q is not a valid cron expression", task.Schedule)
	}
	if got := build(map[string]string{"product_discussion_webhook_redelivery": "5 * * * *"}).Schedule; got != "5 * * * *" {
		t.Errorf("overridden schedule = %q", got)
	}
}

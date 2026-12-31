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
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

func stubRejection() error {
	return salesentity.NewRejectedError(400, []byte("FIELD_CUSTOM_VALIDATION_EXCEPTION"), "contact")
}

func lockoutCalls(h *registrationHarness) int {
	n := 0
	for _, c := range h.sales.calls {
		if strings.HasPrefix(c, "lockout:") {
			n++
		}
	}
	return n
}

func TestMembershipRegistration_RejectionIsNotAnErrorAndIsNotRepeated(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	h := newRegistrationHarness(invited("m-1", "c-1"))
	h.sales.lockoutErrBy["c-1"] = stubRejection()
	svc := h.svc.(*membershipRegistrationService)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	svc.cooldown.now = func() time.Time { return now }

	for load := range 3 {
		if err := svc.RegisterInvitedMemberships(registrationCtx(t)); err != nil {
			t.Fatalf("load %d: %v", load, err)
		}
	}
	if got := lockoutCalls(h); got != 1 {
		t.Fatalf("contact updates = %d, want 1 during the cooldown", got)
	}
	for _, want := range []string{"status=400", "reason=FIELD_CUSTOM_VALIDATION_EXCEPTION", "membershipSfId=m-1"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), registeringUserEmail) {
		t.Errorf("log carries the email address:\n%s", logs.String())
	}

	now = now.Add(registrationRejectionCooldown)
	if err := svc.RegisterInvitedMemberships(registrationCtx(t)); err != nil {
		t.Fatalf("after cooldown: %v", err)
	}
	if got := lockoutCalls(h); got != 2 {
		t.Errorf("contact updates = %d, want a second attempt after the cooldown", got)
	}
}

func TestMembershipRegistration_TransientFailureIsRetriedEveryLoad(t *testing.T) {
	h := newRegistrationHarness(invited("m-1", "c-1"))
	h.sales.lockoutErrBy["c-1"] = &apierror.ServiceUnavailableError{Msg: "unavailable"}

	for range 3 {
		if err := h.svc.RegisterInvitedMemberships(registrationCtx(t)); err == nil {
			t.Fatal("want the transient failure to be reported")
		}
	}
	if got := lockoutCalls(h); got != 3 {
		t.Errorf("contact updates = %d, want 3", got)
	}
}

func TestMembershipRegistration_RejectionDoesNotHideATransientFailure(t *testing.T) {
	h := newRegistrationHarness(invited("m-1", "c-1"), invited("m-2", "c-2"))
	h.sales.lockoutErrBy["c-1"] = stubRejection()
	h.sales.lockoutErrBy["c-2"] = &apierror.ServiceUnavailableError{Msg: "unavailable"}

	err := h.svc.RegisterInvitedMemberships(registrationCtx(t))
	var unavailable *apierror.ServiceUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("error = %v, want the transient one", err)
	}
}

func TestRegistrationCooldownIsBounded(t *testing.T) {
	c := newRegistrationCooldown()
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	for i := range registrationCooldownMaxEntries + 10 {
		now = now.Add(time.Millisecond)
		c.start(fmt.Sprintf("m-%d", i))
	}
	if got := len(c.until); got != registrationCooldownMaxEntries {
		t.Errorf("entries = %d, want %d", got, registrationCooldownMaxEntries)
	}
	if c.active("m-0") {
		t.Error("the entry closest to expiry must be the one dropped")
	}
	if !c.active(fmt.Sprintf("m-%d", registrationCooldownMaxEntries+9)) {
		t.Error("the newest entry must be held")
	}
}

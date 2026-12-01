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

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// failingLookups is a repository whose link lookups fail; nothing else is called
// on the paths these tests take.
type failingLookups struct {
	repository.ProductDiscussionSyncRepository
}

func (failingLookups) LinkByIssue(context.Context, string, string, int) (*repository.LinkedIssue, error) {
	return nil, errors.New("database unavailable")
}

func (failingLookups) LinkByNodeID(context.Context, string) (*repository.LinkedIssue, error) {
	return nil, errors.New("database unavailable")
}

// A failed "is this ours" lookup is the delivery's failure: the handler answers an error (the
// front door reports a failed delivery, GitHub redelivers), and the delivery is not handed to the
// customer repository path as if it were unlinked.
func TestProductDiscussionDeliveries_FailedLookupIsAnError(t *testing.T) {
	for _, fx := range []string{"02", "08", "07"} {
		d := pwhFixture(t, fx)
		old := &pwhOld{}
		svc := WithProductDiscussionDeliveries(old, NewProductDiscussionDeliveries(failingLookups{}, nil))
		out, err := svc.HandleWebhook(context.Background(), d.delivery(t))
		if err == nil || out != (Outcome{}) || len(old.got) != 0 {
			t.Fatalf("fixture %s: out=%+v err=%v old calls=%d, want an error and no old-path call", fx, out, err, len(old.got))
		}
	}
}

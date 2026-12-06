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

package dispatch

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// abtClaimRace is a dispatcher posting escalation cards to America only
// (a Vega escalation matches no other rule) through a space that holds each
// post until released.
type abtClaimRace struct {
	d       *Dispatcher
	chat    blockingABTChat
	release func()
	base    string
	key     string
}

func newABTClaimRace(t *testing.T) *abtClaimRace {
	t.Helper()
	chat := newBlockingABTChat()
	d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
	var once sync.Once
	release := func() { once.Do(func() { close(chat.release) }) }
	t.Cleanup(release)
	return &abtClaimRace{d: d, chat: chat, release: release, base: "record", key: "record/" + abtAmerica}
}

// deliver is one delivery's sendABTAlerts.
func (r *abtClaimRace) deliver() {
	r.d.sendABTAlerts(context.Background(), r.base, "CASE-1",
		abtalerts.Alert{Team: "Vega", Kind: abtalerts.KindEscalation},
		notifications.ABTCaseAlert{Heading: "Escalated", Team: "Vega"})
}

// matched leaves the key as an earlier attempt at the record left it:
// matched, claimed when claim is set, and in flight when inFlight is.
func (r *abtClaimRace) matched(claim, inFlight bool) {
	r.d.abtMu.Lock()
	r.d.abtRecordKeys[r.base] = map[string]bool{r.key: true}
	if inFlight {
		r.d.abtInFlight[r.key] = false
	}
	r.d.abtMu.Unlock()
	if claim {
		r.d.claim(r.key)
	}
}

// posts is the number of cards America got once every post has ended.
func (r *abtClaimRace) posts() int {
	r.release()
	r.d.waitABTPosts()
	return len(abtAudiences(r.chat.mockGoogleChatSender))
}

// A post ending while a redelivery releases the key and another delivery
// claims it and starts a new post must not let go of the new post's claim:
// a further delivery would post the card again.
func TestDispatcher_ABTFinishDoesNotForgetANewerClaim(t *testing.T) {
	r := newABTClaimRace(t)
	r.matched(true, true) // the first post is in flight
	var once sync.Once
	r.d.abtUnlocked = func(op string) {
		if op != "finish" {
			return
		}
		once.Do(func() {
			r.d.releaseABTKeys(r.base) // a redelivery finishes with the key
			r.deliver()                // another claims it and posts again
			<-r.chat.started
		})
	}
	// The first post ends with a temporary failure, so its claim is let go.
	r.d.finishABTPost(r.key, false)

	if !claimed(r.d, r.key) {
		t.Error("the first post's end let go of the newer post's claim")
	}
	r.deliver() // a further delivery while the newer post is in flight
	if n := r.posts(); n != 1 {
		t.Errorf("America cards = %d, want 1 (the newer post only)", n)
	}
}

// A record releasing a key nobody holds while another delivery claims it
// must not let go of that delivery's claim.
func TestDispatcher_ABTReleaseDoesNotForgetANewerClaim(t *testing.T) {
	r := newABTClaimRace(t)
	r.matched(false, false) // its post failed for good and let it go
	var once sync.Once
	r.d.abtUnlocked = func(op string) {
		if op != "release" {
			return
		}
		once.Do(func() {
			r.deliver() // another delivery claims the key and posts
			<-r.chat.started
		})
	}
	r.d.releaseABTKeys(r.base)

	if !claimed(r.d, r.key) {
		t.Error("the release let go of the newer post's claim")
	}
	r.deliver() // a further delivery while that post is in flight
	if n := r.posts(); n != 1 {
		t.Errorf("America cards = %d, want 1", n)
	}
}

// A card that went out keeps its claim while the record retries for its
// email; when a rules refresh drops that space before the retry, the retry
// matches nothing, but the record still lets go of the card's claim at its
// end (the retry's email sent, or the last attempt failing again), for every
// handler that posts ABT cards.
func TestDispatcher_Handle_ABTClaimReleasedAfterItsRuleWasRemoved(t *testing.T) {
	records := map[string]eventbus.Record{
		"case created":     abtCaseCreatedRecord("CASE", "HIGH", "Draco"),
		"status changed":   abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE"),
		"severity changed": abtSeverityChangedRecord("MEDIUM", "HIGH", "Draco"),
		"escalated":        abtEscalatedRecord(1, 2, "Draco"),
	}
	for name, record := range records {
		for _, final := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/NoMoreRetries=%t", name, final), func(t *testing.T) {
				email := &mockEmailSender{err: errors.New("email service unreachable")}
				chat := &mockGoogleChatSender{}
				d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
				if err := d.handleAndWait(context.Background(), record); err == nil {
					t.Fatal("first attempt: want the email error")
				}
				if len(abtAudiences(chat)) == 0 {
					t.Fatal("first attempt posted no ABT card")
				}
				d.abtAlerts.(*abtalerts.Store).Replace(abtalerts.NewSet(nil))
				record.NoMoreRetries = final
				if final {
					// The last attempt fails too: the record ends on its error.
					if err := d.handleAndWait(context.Background(), record); err == nil {
						t.Fatal("final attempt: want the email error")
					}
				} else {
					email.mu.Lock()
					email.err = nil
					email.mu.Unlock()
					if err := d.handleAndWait(context.Background(), record); err != nil {
						t.Fatalf("retry: %v", err)
					}
				}
				d.doneMu.Lock()
				left := len(d.done)
				d.doneMu.Unlock()
				if left != 0 {
					t.Errorf("%d keys still claimed after the record ended, want 0", left)
				}
				d.abtMu.Lock()
				records := len(d.abtRecordKeys)
				d.abtMu.Unlock()
				if records != 0 {
					t.Errorf("%d records' ABT keys still kept, want 0", records)
				}
			})
		}
	}
}

// A record's final release (NoMoreRetries) running while a delivery has just
// claimed a key, but not yet marked its post in flight, must wait for that
// mark: freeing the claim in between would let a further delivery claim the
// space and post a second card while the first is in flight.
func TestDispatcher_ABTReleaseWaitsForTheInFlightMark(t *testing.T) {
	r := newABTClaimRace(t)
	releaseDone := make(chan struct{})
	ranInside := false
	r.d.abtClaimedLocked = func(key string) {
		if key != r.key {
			return
		}
		go func() {
			r.d.releaseABTKeys(r.base) // the record ends meanwhile
			close(releaseDone)
		}()
		select {
		case <-releaseDone:
			ranInside = true
		case <-time.After(50 * time.Millisecond):
		}
	}
	r.deliver()
	<-releaseDone
	<-r.chat.started

	if ranInside {
		t.Error("the release ran between the claim and its in-flight mark")
	}
	if !claimed(r.d, r.key) {
		t.Error("the release let go of a claim whose post is in flight")
	}
	r.d.abtClaimedLocked = nil
	r.deliver() // a further delivery while that post is in flight
	if n := r.posts(); n != 1 {
		t.Errorf("America cards = %d, want 1", n)
	}
	if claimed(r.d, r.key) {
		t.Error("the post's end kept a claim its record already released")
	}
}

// fastFailSlowChat fails the America space's first post at once and holds
// Draco's posts until released.
type fastFailSlowChat struct {
	*mockGoogleChatSender
	dracoStarted chan struct{}
	release      chan struct{}
	americaPosts chan int
	mu           sync.Mutex
	americaN     int
}

func (c *fastFailSlowChat) SendABTCaseAlert(ctx context.Context, audience string, a notifications.ABTCaseAlert) error {
	if audience == abtDraco {
		c.dracoStarted <- struct{}{}
		select {
		case <-c.release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return c.mockGoogleChatSender.SendABTCaseAlert(ctx, audience, a)
	}
	c.mu.Lock()
	c.americaN++
	n := c.americaN
	c.mu.Unlock()
	c.americaPosts <- n
	if n == 1 {
		return errors.New("dial tcp: connection refused")
	}
	return c.mockGoogleChatSender.SendABTCaseAlert(ctx, audience, a)
}

// A space that fails fast is released when its own post ends, not after the
// event's slower spaces: a retry while Draco's post still hangs posts to
// America again, and does not post to Draco twice.
func TestDispatcher_ABTFastFailureReleasedBeforeSlowSpace(t *testing.T) {
	chat := &fastFailSlowChat{
		mockGoogleChatSender: &mockGoogleChatSender{},
		dracoStarted:         make(chan struct{}, 4), release: make(chan struct{}), americaPosts: make(chan int, 4),
	}
	d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
	var once sync.Once
	release := func() { once.Do(func() { close(chat.release) }) }
	t.Cleanup(release)

	record := abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")
	base := recordBaseKey(record)
	if err := handleWithin(t, d, record); err != nil {
		t.Fatal(err)
	}
	<-chat.dracoStarted
	if n := <-chat.americaPosts; n != 1 {
		t.Fatalf("first America post = %d, want 1", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for claimed(d, base+"/"+abtAmerica) {
		if time.Now().After(deadline) {
			t.Fatal("America's failed claim was held while Draco's post hung")
		}
		time.Sleep(time.Millisecond)
	}
	if !claimed(d, base+"/"+abtDraco) {
		t.Fatal("Draco's in-flight claim was released")
	}

	// The retry, while Draco still hangs.
	if err := handleWithin(t, d, record); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-chat.americaPosts:
		if n != 2 {
			t.Errorf("retry's America post = %d, want 2", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the retry did not post to America again while Draco hung")
	}
	release()
	d.waitABTPosts()
	select {
	case <-chat.dracoStarted:
		t.Error("the retry posted to Draco again while its first post was in flight")
	default:
	}
	if got, want := abtAudiences(chat.mockGoogleChatSender), []string{abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("delivered = %v, want %v", got, want)
	}
}

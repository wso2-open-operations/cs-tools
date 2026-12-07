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

package smegitissue

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// The SME rota admin saves each SME team's Chat room on the Alert Settings
// SME tab. Channel "both" posts the round and end cards there, by the team's
// key. A team with no saved room gets no card (its calls still go out): its
// cards never go to another team's space or a shared one.

func onlyAudience(t *testing.T, c *fakeChat, want string) {
	t.Helper()
	for _, a := range c.audiences {
		if a != want {
			t.Fatalf("audience %q, want %q", a, want)
		}
	}
}

// Scenario: a team with a saved room gets every card there, even when the
// room is set after the calls were scheduled (the notifier loads the saved
// rooms after its consumers start), and no other room gets any.
func TestRoomScenario_ASavedRoomGetsTheCards(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	other, room := &fakeChat{}, &fakeChat{}
	rooms := NewRooms()
	p.WithCaseLink(caseLinkFor).WithRooms(rooms)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com", "L2=l2@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	rooms.Set(map[string]Room{" Integration ": {Chat: room, Audience: "SME Integration room"},
		"api-management": {Chat: other, Audience: "SME APIM room"}})
	advance(t, p, clk, 31*time.Minute)
	if len(room.rounds) != 3 || len(room.ended) != 1 {
		t.Fatalf("room cards: %d rounds, %d ended; want 3 and 1", len(room.rounds), len(room.ended))
	}
	onlyAudience(t, room, "SME Integration room")
	if len(other.audiences) != 0 {
		t.Fatalf("another team's room got %d cards, want none", len(other.audiences))
	}
	if r := room.rounds[0]; r.Team != "Integration" || r.Level != "L1" || r.CaseLink != "https://csm.example/cases/case-1" {
		t.Fatalf("round 1 card = %+v", r)
	}
}

// Scenario: a saved room needs no case link wired.
func TestRoomScenario_ARoomWorksWithoutACaseLink(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	room := &fakeChat{}
	rooms := NewRooms()
	rooms.Set(map[string]Room{"integration": {Chat: room, Audience: "SME Integration room"}})
	p.WithRooms(rooms)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(room.rounds) != 1 {
		t.Fatalf("room cards = %d, want 1", len(room.rounds))
	}
}

// Scenario: a team with no saved room (another team has one) gets no card at
// any round or at the end, and its people are still called. Nothing goes to
// the other team's room.
func TestRoomScenario_NoRoomPostsNoCard(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	other := &fakeChat{}
	rooms := NewRooms()
	rooms.Set(map[string]Room{"api-management": {Chat: other, Audience: "SME APIM room"}})
	p.WithCaseLink(caseLinkFor).WithRooms(rooms)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com", "L2=l2@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 || len(other.audiences) != 0 {
		t.Fatalf("calls %d, other room %d cards; want 3 and 0", call.calls, len(other.audiences))
	}
}

// Scenario: no rooms loaded at all (the paging configuration failed, or the
// team never had one): no card anywhere, the calls go out.
func TestRoomScenario_NoRoomsAtAllPostsNoCard(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	p.WithCaseLink(caseLinkFor).WithRooms(NewRooms())
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d, want 1", call.calls)
	}
}

// Scenario: a schedule stored before the roster has no team key, so it
// cannot be matched to a room: it posts no card, and no room gets it.
func TestRoomScenario_AnOldSchedulePostsNoCard(t *testing.T) {
	ctx := context.Background()
	p, ent, _, clk := setup(t, nil)
	room := &fakeChat{}
	rooms := NewRooms()
	rooms.Set(map[string]Room{"integration": {Chat: room, Audience: "SME Integration room"}})
	p.WithCaseLink(caseLinkFor).WithRooms(rooms)
	ent.saved = withChannel(savedJSON, "both")
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	id := ladderID("example-org/integration-repo", 42)
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var old map[string]any
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	delete(old, "teamKey")
	raw, _ = json.Marshal(old)
	if err := p.rdb.Set(ctx, statePrefix+id, raw, stateTTL).Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(room.audiences) != 0 {
		t.Fatalf("room got %d cards, want none", len(room.audiences))
	}
}

// Scenario: channel "call" posts no card, saved room or not.
func TestRoomScenario_CallOnlyPostsNothing(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	room := &fakeChat{}
	rooms := NewRooms()
	rooms.Set(map[string]Room{"integration": {Chat: room, Audience: "SME Integration room"}})
	p.WithRooms(rooms)
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 || len(room.audiences) != 0 {
		t.Fatalf("calls %d, room cards %d; want 1 and 0", call.calls, len(room.audiences))
	}
}

// Scenario: setting the rooms again replaces them; a team whose room is
// taken away gets no card from then on.
func TestRoomScenario_SetReplacesTheRooms(t *testing.T) {
	rooms := NewRooms()
	room := &fakeChat{}
	rooms.Set(map[string]Room{"integration": {Chat: room, Audience: "A"}})
	if _, ok := rooms.lookup("INTEGRATION"); !ok {
		t.Fatal("room not found by a key in another case")
	}
	rooms.Set(nil)
	if _, ok := rooms.lookup("integration"); ok {
		t.Fatal("room still there after Set(nil)")
	}
	rooms.Set(map[string]Room{"integration": {Chat: nil, Audience: "no client"}})
	if _, ok := rooms.lookup("integration"); ok {
		t.Fatal("a room with no client counts")
	}
	var none *Rooms
	if _, ok := none.lookup("integration"); ok {
		t.Fatal("a nil Rooms has a room")
	}
}

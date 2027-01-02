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

package paging

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// fakeChat records the cards a run would have posted.
type fakeChat struct {
	posted []notifications.EscalationAlert
	// unanswered is every closing message posted (sre.unansweredChat).
	unanswered []notifications.EscalationUnanswered
	// handoffs is every escalated-to-SME message posted (sre.smeHandoffChat).
	handoffs []notifications.EscalationHandoff
	// stopped is every stopped-ladder reply posted (ackChat).
	stopped []notifications.EscalationStopped
	// incidents is every "Incident Reported" card posted to an SRE space.
	incidents []notifications.IncidentCreatedAlert
	// incidentAudiences is the space each of incidents went to.
	incidentAudiences []string
	// smeIncidents is every "Incident Escalated" card posted to an SME space.
	smeIncidents []notifications.SMEIncidentEscalatedAlert
	// acks is every "Incident Acknowledged." reply posted to an SRE space.
	acks []notifications.IncidentAssignedAlert
	err  error
	// noRoom lists audiences GOOGLE_CHAT_SPACES has no space for. Empty means
	// every audience has one, which is what the older tests assume.
	noRoom map[string]bool
	// sharedSRERoom says the Alert Settings mapping registered the shared SRE
	// room (notifications.IncidentFallbackAudience). Off by default, as in a
	// deployment with no sre.chat, so the older tests keep their meaning.
	sharedSRERoom bool
}

func (f *fakeChat) HasAudienceSpace(audience string) bool {
	if audience == notifications.IncidentFallbackAudience {
		return f.sharedSRERoom
	}
	return !f.noRoom[audience]
}

func (f *fakeChat) SendEscalationHandoff(_ context.Context, h notifications.EscalationHandoff) error {
	if f.err != nil {
		return f.err
	}
	f.handoffs = append(f.handoffs, h)
	return nil
}

func (f *fakeChat) SendEscalationStopped(_ context.Context, s notifications.EscalationStopped) error {
	if f.err != nil {
		return f.err
	}
	f.stopped = append(f.stopped, s)
	return nil
}

func (f *fakeChat) SendEscalationUnanswered(_ context.Context, u notifications.EscalationUnanswered) error {
	if f.err != nil {
		return f.err
	}
	f.unanswered = append(f.unanswered, u)
	return nil
}

func (f *fakeChat) SendIncidentCreatedAlert(_ context.Context, audience string, a notifications.IncidentCreatedAlert) error {
	if f.err != nil {
		return f.err
	}
	f.incidents = append(f.incidents, a)
	f.incidentAudiences = append(f.incidentAudiences, audience)
	return nil
}

func (f *fakeChat) SendSMEIncidentEscalatedAlert(_ context.Context, _ string, a notifications.SMEIncidentEscalatedAlert) error {
	if f.err != nil {
		return f.err
	}
	f.smeIncidents = append(f.smeIncidents, a)
	return nil
}

func (f *fakeChat) SendIncidentAssignedAlert(_ context.Context, _ string, a notifications.IncidentAssignedAlert) error {
	if f.err != nil {
		return f.err
	}
	f.acks = append(f.acks, a)
	return nil
}

func (f *fakeChat) SendEscalationAlert(_ context.Context, a notifications.EscalationAlert) error {
	if f.err != nil {
		return f.err
	}
	f.posted = append(f.posted, a)
	return nil
}

type fakeLinks struct{}

func (fakeLinks) IncidentLink(id string) string {
	return "https://csm.example/operations/incidents/" + id
}

func (fakeLinks) CaseLink(id string) string {
	return "https://csm.example/cases/" + id
}

func chatEngine(t *testing.T, chat chatSender, store ladderStore, notes incidentNotes) *Engine {
	t.Helper()
	return &Engine{
		policies:  DefaultPolicy,
		resolver:  fullResolver(),
		notifiers: []notifier{chatNotifier{chat: chat, links: fakeLinks{}, audience: "WSO2 API Manager"}},
		store:     store,
		notes:     notes,
		cfg:       EngineConfig{CallSendingEnabled: true, Channel: ChannelChat, Routing: incidentRouting},
		clock:     func() time.Time { return testClock },
	}
}

func TestParseChannel(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want Channel
		ok   bool
	}{
		{"", ChannelCall, true}, // unset must not silently become chat
		{"call", ChannelCall, true},
		{"chat", ChannelChat, true},
		{"both", ChannelBoth, true},
		{" BOTH ", ChannelBoth, true},
		{"sms", "", false},
	} {
		got, err := ParseChannel(tc.raw)
		if tc.ok && (err != nil || got != tc.want) {
			t.Errorf("ParseChannel(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("ParseChannel(%q) accepted an unknown channel", tc.raw)
		}
	}
}

func TestChannel_Uses(t *testing.T) {
	if !ChannelBoth.Uses(ChannelCall) || !ChannelBoth.Uses(ChannelChat) {
		t.Error("both must include each channel")
	}
	if ChannelCall.Uses(ChannelChat) || ChannelChat.Uses(ChannelCall) {
		t.Error("a single channel must not include the other")
	}
}

// One card per rung, not one per attempt. A rung's repeats exist because a
// phone was not answered, a question a posted card cannot ask, and a P1
// ladder's fourteen attempts would bury the room in the thing meant to alert
// it.
func TestChatNotifier_PostsOncePerRung(t *testing.T) {
	chat, store := &fakeChat{}, newMemStore()
	e := chatEngine(t, chat, store, &fakeNotes{})

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// A business-hours P1 climbs LEVEL_1 to LEVEL_4: four rungs, twelve
	// attempts.
	if len(chat.posted) != 4 {
		t.Fatalf("posted %d cards, want 4 (one per rung, not one per attempt)", len(chat.posted))
	}
	wantRungs := []string{"L1", "L2", "L3", "L4"}
	for i, want := range wantRungs {
		if chat.posted[i].Rung != want {
			t.Errorf("card %d is %s, want %s (the rungs must climb in order)", i+1, chat.posted[i].Rung, want)
		}
	}
	// Every attempt still counts as delivered: the rung was notified and the
	// card is still in the room.
	st, _, _ := store.Get(context.Background(), testIncidentID)
	if !st.AllSettled() {
		t.Error("attempts after the first were left unsettled; the ladder would never finish")
	}
}

// The card has to carry enough for a reader to act without opening anything.
func TestChatNotifier_CardCarriesTheContext(t *testing.T) {
	chat := &fakeChat{}
	e := chatEngine(t, chat, newMemStore(), &fakeNotes{})

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 1 {
		t.Fatalf("posted %d cards, want 1", len(chat.posted))
	}

	card := chat.posted[0]
	if card.Rung != "L1" || card.RungRole == "" {
		t.Errorf("rung = %q / %q; a reader needs both the level and who it is", card.Rung, card.RungRole)
	}
	if card.IncidentRef != "INC0012345" {
		t.Errorf("incidentRef = %q", card.IncidentRef)
	}
	if card.Priority != "CRITICAL" {
		t.Errorf("priority = %q", card.Priority)
	}
	if card.RecipientName == "" {
		t.Error("the card does not say who is being called")
	}
	if !strings.Contains(card.Instruction, "Work In Progress") {
		t.Errorf("instruction = %q; the card must say what stops the ladder", card.Instruction)
	}
	if card.Rule == "" {
		t.Error("the card does not name the routing path")
	}
	if !strings.Contains(card.PortalURL, testIncidentID) {
		t.Errorf("portalURL = %q; it should open this incident", card.PortalURL)
	}
	if card.Audience != "WSO2 API Manager" {
		t.Errorf("audience = %q; the card must route to the configured room", card.Audience)
	}
}

// A phone number must never reach a room. The card names a person.
func TestChatNotifier_CardCarriesNoPhoneNumber(t *testing.T) {
	chat := &fakeChat{}
	e := chatEngine(t, chat, newMemStore(), &fakeNotes{})

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, c := range chat.posted {
		for _, field := range []string{c.RecipientName, c.Title, c.Instruction, c.IncidentRef} {
			if strings.Contains(field, "+9477") {
				t.Errorf("a phone number reached the card: %q", field)
			}
		}
	}
}

// A webhook failure is an attempt failure, so the tick surfaces it and retries
// rather than marking the rung notified.
func TestChatNotifier_FailureIsRetried(t *testing.T) {
	chat := &fakeChat{err: errors.New("webhook 503")}
	store := newMemStore()
	e := chatEngine(t, chat, store, &fakeNotes{})

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(7*time.Minute)); err == nil {
		t.Fatal("a webhook failure must surface so the tick retries")
	}
	st, _, _ := store.Get(context.Background(), testIncidentID)
	if st.Placed[0] {
		t.Error("a failed post must not be recorded as delivered")
	}
}

// With both channels, each is attempted even when the other fails: a webhook
// being down must not stop the phone ringing, and a phone failing must not
// cost the room its sight of the escalation.
func TestBothChannels_EachIsAttemptedIndependently(t *testing.T) {
	chat := &fakeChat{err: errors.New("webhook down")}
	caller := &fakeCaller{}
	store := newMemStore()
	e := &Engine{
		policies: DefaultPolicy,
		resolver: fullResolver(),
		notifiers: []notifier{
			voiceNotifier{calls: caller},
			chatNotifier{chat: chat, links: fakeLinks{}, audience: "WSO2 API Manager"},
		},
		store: store,
		notes: &fakeNotes{},
		cfg:   EngineConfig{CallSendingEnabled: true, Channel: ChannelBoth, Routing: incidentRouting},
		clock: func() time.Time { return testClock },
	}

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(7*time.Minute)); err == nil {
		t.Fatal("the chat failure should surface")
	}
	if len(caller.placed) != 1 {
		t.Errorf("the call was not placed despite the chat failure: %d calls", len(caller.placed))
	}
}

// The killswitch has to stop every channel, not only the voice one.
func TestChatNotifier_KillswitchPostsNothing(t *testing.T) {
	chat := &fakeChat{}
	e := chatEngine(t, chat, newMemStore(), &fakeNotes{})
	e.cfg.CallSendingEnabled = false

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 0 {
		t.Errorf("%d cards posted with sending disabled", len(chat.posted))
	}
}

// Configured for a channel whose client was never built: nobody is contacted,
// and that must be loud rather than a silent no-op that looks like coverage.
func TestEngine_NoNotifierConfigured(t *testing.T) {
	store := newMemStore()
	e := &Engine{
		policies: DefaultPolicy,
		resolver: fullResolver(),
		store:    store,
		notes:    &fakeNotes{},
		cfg:      EngineConfig{CallSendingEnabled: true, Channel: ChannelChat, Routing: incidentRouting},
		clock:    func() time.Time { return testClock },
	}
	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	// It must not error the tick forever, since no retry can fix a missing
	// client, and the ladder must still complete and write its summary.
	if err := e.Tick(context.Background(), at.Add(2*time.Hour)); err != nil {
		t.Fatalf("a missing client must not be retried: %v", err)
	}
	if _, found, _ := store.Get(context.Background(), testIncidentID); found {
		t.Error("the ladder never finished")
	}
}

func TestElapsedSince(t *testing.T) {
	base := ist(2026, 9, 9, 10, 0)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{base, ""},
		{base.Add(18 * time.Minute), "18m"},
		{base.Add(90 * time.Minute), "1h30m"},
		{base.Add(2 * time.Hour), "2h00m"},
	} {
		if got := elapsedSince(base, tc.at); got != tc.want {
			t.Errorf("elapsedSince(+%v) = %q, want %q", tc.at.Sub(base), got, tc.want)
		}
	}
}

// A nil link resolver must leave the card without a portal URL, not panic
// mid-page. Guards the typed-nil-in-interface trap: assigning a nil
// *recipientlinks.Resolver straight into the interface field stores a non-nil
// interface holding a nil pointer, so Deliver's own nil check passes and the
// method is called on a nil receiver. A real run found this.
func TestChatNotifier_NilLinkResolverDoesNotPanic(t *testing.T) {
	chat := &fakeChat{}
	e := NewEngine(DefaultPolicy, fullResolver(), nil, &notifications.GoogleChatClient{}, PortalLinks{},
		nil, nil, "WSO2 API Manager",
		EngineConfig{CallSendingEnabled: true, Channel: ChannelChat, Routing: incidentRouting})

	// The constructor is what has to be safe; swap in the fake to deliver.
	e.notifiers = []notifier{chatNotifier{chat: chat, audience: "WSO2 API Manager"}}
	e.store = newMemStore()
	e.notes = &fakeNotes{}
	e.clock = func() time.Time { return testClock }

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 1 {
		t.Fatalf("posted %d cards, want 1", len(chat.posted))
	}
	if chat.posted[0].PortalURL != "" {
		t.Errorf("portalURL = %q, want empty with no resolver", chat.posted[0].PortalURL)
	}
}

// The panic this used to guard against is now unreachable by construction:
// links is a value type, so there is no nil pointer to hide behind the
// interface. What still has to hold is the behaviour that made the old test
// worth having -- a deployment with no portal base URL gets a card with no
// link, not a broken one and not a crash.
func TestPortalLinks_NoBaseURLYieldsNoLink(t *testing.T) {
	if got := (PortalLinks{}).IncidentLink("abc"); got != "" {
		t.Errorf("IncidentLink with no base = %q, want empty", got)
	}
	if got := (PortalLinks{CSMBaseURL: "https://csm.example.com"}).IncidentLink(""); got != "" {
		t.Errorf("IncidentLink with no incident = %q, want empty", got)
	}
	// A trailing slash on the base must not double up in the path.
	got := (PortalLinks{CSMBaseURL: "https://csm.example.com/"}).IncidentLink("inc-1")
	if want := "https://csm.example.com/operations/incidents/inc-1"; got != want {
		t.Errorf("IncidentLink = %q, want %q", got, want)
	}

	e := NewEngine(DefaultPolicy, fullResolver(), nil, &notifications.GoogleChatClient{}, PortalLinks{},
		nil, nil, "", EngineConfig{CallSendingEnabled: true, Channel: ChannelChat})
	if len(e.notifiers) != 1 {
		t.Fatalf("built %d notifiers, want 1", len(e.notifiers))
	}
	if _, ok := e.notifiers[0].(chatNotifier); !ok {
		t.Fatalf("notifier is %T, want chatNotifier", e.notifiers[0])
	}
}

// The ladder climbs over time and stops the moment somebody picks the
// incident up, on chat exactly as on calls. The pacing and the cancellation
// both live in the engine, above the channel, so neither changes with it -
// this pins that, because a channel that posted its whole ladder at once
// would be a notification dump rather than an escalation.
func TestChatChannel_ClimbsOverTimeAndStopsOnAcknowledgement(t *testing.T) {
	chat, store := &fakeChat{}, newMemStore()
	e := chatEngine(t, chat, store, &fakeNotes{})

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}

	// Nothing is due before the priority's own initial wait, however often
	// the engine ticks.
	for _, early := range []time.Duration{0, time.Minute, 5 * time.Minute} {
		if err := e.Tick(context.Background(), at.Add(early)); err != nil {
			t.Fatal(err)
		}
	}
	if len(chat.posted) != 0 {
		t.Fatalf("%d cards posted inside P1's six-minute initial wait", len(chat.posted))
	}

	// LEVEL_1 opens at six minutes, and only LEVEL_1.
	if err := e.Tick(context.Background(), at.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 1 || chat.posted[0].Rung != "L1" {
		t.Fatalf("after six minutes: %d cards, first %v; want one L1 card", len(chat.posted), rungsOf(chat.posted))
	}

	// LEVEL_2 does not open until fifteen: the initial wait plus LEVEL_1's
	// own duration, which is (3 calls x 2m) + 3m. This incident was reported
	// during business hours, so it has no LEVEL_0 and nothing else is in
	// front of it.
	if err := e.Tick(context.Background(), at.Add(14*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 1 {
		t.Errorf("a later rung posted early: %v", rungsOf(chat.posted))
	}
	if err := e.Tick(context.Background(), at.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 2 || chat.posted[1].Rung != "L2" {
		t.Fatalf("after fifteen minutes: %v; want L1 then L2", rungsOf(chat.posted))
	}

	// Somebody picks it up. Every remaining rung is cancelled.
	ack := record(t, events.TypeIncidentCommentAdded, events.IncidentCommentAddedPayload{
		CommentID: "c-1", IsPublic: true,
	})
	if err := e.Handle(context.Background(), ack); err != nil {
		t.Fatal(err)
	}
	// Acknowledgement takes both gestures; the comment alone leaves it running.
	if err := e.Handle(context.Background(), record(t, events.TypeIncidentAcknowledged,
		events.IncidentAcknowledgedPayload{PreviousState: "NEW", NewState: "IN_PROGRESS"})); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 2 {
		t.Errorf("cards kept arriving after the acknowledgement: %v", rungsOf(chat.posted))
	}
}

func rungsOf(alerts []notifications.EscalationAlert) []string {
	out := make([]string, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, a.Rung)
	}
	return out
}

// A card has to carry the clock, because a space does not show one. These are
// the two fields that turn a list of notices into a visible escalation: how
// long this has gone unattended, and how long until it climbs again.
func TestChatNotifier_CardCarriesTheClock(t *testing.T) {
	chat := &fakeChat{}
	e := chatEngine(t, chat, newMemStore(), &fakeNotes{})

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != 4 {
		t.Fatalf("posted %d cards, want 4", len(chat.posted))
	}

	// LEVEL_1 opens six minutes in and LEVEL_2 nine minutes after that.
	first := chat.posted[0]
	if first.Elapsed != "6m" {
		t.Errorf("first card says unattended %q, want 6m", first.Elapsed)
	}
	if first.NextRung != "L2" || first.NextIn != "9m" {
		t.Errorf("first card points at %q in %q, want L2 in 9m", first.NextRung, first.NextIn)
	}

	// Every rung of one incident belongs to one conversation.
	for _, c := range chat.posted {
		if c.ThreadKey != "incident-"+testIncidentID {
			t.Errorf("card %s threaded under %q", c.Rung, c.ThreadKey)
		}
	}

	// The last rung has nowhere to climb and must not claim otherwise.
	last := chat.posted[len(chat.posted)-1]
	if last.Rung != "L4" {
		t.Fatalf("last card is %s, want L4", last.Rung)
	}
	if last.NextRung != "" || last.NextIn != "" {
		t.Errorf("the final rung claims it escalates to %q in %q", last.NextRung, last.NextIn)
	}
}

// Each rung's card quotes the call's own message, in the words a reader can
// check against what the callee hears. The card always carries the plain form:
// SSML is markup for the telephony provider, and a card showing it would be
// quoting the wire format rather than the message.
func TestChatNotifier_QuotesTheVoiceMessage(t *testing.T) {
	chat := &fakeChat{}
	e := chatEngine(t, chat, newMemStore(), &fakeNotes{})
	e.notifiers = []notifier{chatNotifier{chat: chat, links: fakeLinks{}}}

	at := ist(2026, 9, 9, 10, 0)
	if err := e.Handle(context.Background(), createdEvent(t, "CRITICAL", at)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), at.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) == 0 {
		t.Fatalf("no card posted")
	}

	got := chat.posted[0].VoiceScript
	trig := Trigger{Number: "INC0012345", Priority: "CRITICAL", Kind: TriggerNewIncident}
	if !strings.HasPrefix(got, "Choreo Labs Support Alert.") {
		t.Errorf("voice script = %q; want it to open the way the call does", got)
	}
	if !strings.Contains(got, trig.instruction(false)) {
		t.Errorf("voice script = %q; want it to carry the instruction the call gives", got)
	}
	// The plain form spells the reference out so a listener can write it down.
	if !strings.Contains(got, "I N C") {
		t.Errorf("voice script = %q; want the reference spelled out, as the plain call speaks it", got)
	}
	if strings.Contains(got, "<speak") || strings.Contains(got, "<say-as") {
		t.Errorf("voice script = %q; want the spoken words, not the SSML wire format", got)
	}
}

// A rung card goes to the configured room, never to the incident's product.
//
// It used to route by product -- t.Routing.Product -- as the audience key.
// Chat routes by audience now, and no audience is ever named after a product,
// so with GOOGLE_CHAT_SPACES set up correctly every card was dropped. The
// zero value must route to "Incident Monitor", so a notifier built without an
// audience behaves like a deployment that never set one.
func TestChatNotifier_RoutesToTheConfiguredRoomNotTheProduct(t *testing.T) {
	plan := Plan{Trigger: Trigger{
		IncidentID: "INC-1", Priority: "P0", At: time.Now(),
		Routing: RoutingContext{Product: "WSO2 API Manager", Shift: ShiftLK},
	}}
	call := PlannedCall{Level: Level0, Ordinal: 1, Recipient: Recipient{Name: "Someone"}}

	for _, tc := range []struct{ configured, want string }{
		{"CRE Escalations", "CRE Escalations"},
		{"", "Incident Monitor"},
	} {
		chat := &fakeChat{}
		d, err := chatNotifier{chat: chat, audience: tc.configured}.Deliver(context.Background(), plan, call)
		if err != nil {
			t.Fatalf("audience %q: %v", tc.configured, err)
		}
		if len(chat.posted) != 1 || chat.posted[0].Audience != tc.want {
			t.Fatalf("audience %q: posted %+v, want one card to %q", tc.configured, chat.posted, tc.want)
		}
		if !strings.Contains(d.Status, tc.want) {
			t.Errorf("status = %q; it should name the room it posted to", d.Status)
		}
	}
}

// A room that does not exist is a recorded failure, not a quiet success.
//
// The Chat client treats an unconfigured audience as success (warn, return
// nil), so a rung was logged "posted" while reaching nobody, and its later
// attempts said "already posted for this rung" about a card that never
// existed. Reported by someone watching their space for a card that never
// came. It must also be permanent: the configuration does not change between
// ticks, and retrying every five seconds would only fill the log.
func TestChatNotifier_MissingRoomIsAPermanentFailure(t *testing.T) {
	chat := &fakeChat{noRoom: map[string]bool{"Incident Monitor": true}}
	n := chatNotifier{chat: chat}
	plan := Plan{Trigger: Trigger{IncidentID: "INC-1", Priority: "P0", At: time.Now(),
		Routing: RoutingContext{Shift: ShiftLK}}}

	for _, ordinal := range []int{1, 2, 3} {
		call := PlannedCall{Level: Level2, Ordinal: ordinal, Recipient: Recipient{Name: "Someone"}}
		_, err := n.Deliver(context.Background(), plan, call)
		if err == nil {
			t.Fatalf("attempt %d: no error; a card to a missing room was reported as delivered", ordinal)
		}
		if !isPermanent(err) {
			t.Errorf("attempt %d: %v is not permanent; it would be retried every tick", ordinal, err)
		}
		if got := permanentReason(err); got != "NO_CHAT_SPACE" {
			t.Errorf("attempt %d: reason = %q, want NO_CHAT_SPACE", ordinal, got)
		}
	}
	if len(chat.posted) != 0 {
		t.Errorf("posted %d card(s) to a room that does not exist", len(chat.posted))
	}
}

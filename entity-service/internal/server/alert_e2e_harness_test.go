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

package server

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus"
	"github.com/aws/aws-sdk-go-v2/aws"
	awssqs "github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertqueue/sqs"
)

// TestServeAlertE2EHarness drives the SRE alert pipeline (v2) end to end on the local stack: it sends scrubbed sample
// alerts of every source to SQS (LocalStack) and Service Bus (the emulator), and checks in the database what the
// entity-service build under test did with them. scripts/csm-compose/alert-e2e.sh starts everything and runs it, once
// with ALERT_E2E_MODE=v2 (E1-E5) and once with hybrid (E11). Skipped unless ALERT_E2E=1.
//
// The harness reads the database as postgres (no RLS) and never writes to it, except E3, which resolves its own
// incidents to test the related incident window. Every message it sends carries a delivery_id, as the gateways set
// one, and its alerts are found by it.
func TestServeAlertE2EHarness(t *testing.T) {
	if os.Getenv("ALERT_E2E") != "1" {
		t.Skip("set ALERT_E2E=1 (scripts/csm-compose/alert-e2e.sh does) to run the alert end-to-end harness")
	}
	h := newAlertE2E(t)
	switch mode := os.Getenv("ALERT_E2E_MODE"); mode {
	case "v2":
		t.Run("E1 every source, both tiers, both clouds", h.everySource)
		t.Run("E2 duplicates and a resolve with a note each, and unreadable messages dead-lettered", h.duplicatesAndUnreadable)
		t.Run("E3 a re-fire inside and outside the related incident window", h.relatedIncident)
		t.Run("E4 storm of 400 standard and 40 priority alerts", h.storm)
		t.Run("E5 Event Hub down during intake", h.eventHubDown)
		t.Run("no alert left unlinked", func(t *testing.T) { h.noneUnlinked(t) })
	case "hybrid":
		t.Run("E11 hybrid stores alerts and raises nothing", h.hybrid)
	default:
		t.Fatalf("ALERT_E2E_MODE = %q, want v2 or hybrid", mode)
	}
}

const (
	e2eCloudSQS        = "sqs"
	e2eCloudServiceBus = "servicebus"
	e2eTierPriority    = "priority"
	e2eTierStandard    = "standard"
	// e2eToken is the placeholder in every sample (internal/alertsource/testdata/samples) that becomes the alert's
	// service; the harness replaces it so each message has its own fingerprint.
	e2eToken = "e2e-svc"
)

type alertE2E struct {
	db       *pgxpool.Pool
	sqs      *awssqs.Client
	sqsURL   map[string]string
	sqsDLQ   string
	sb       *azservicebus.Client
	sbQueue  map[string]string
	senders  map[string]*azservicebus.Sender
	run      string
	window   time.Duration
	kafka    string
	samples  map[string][]byte
	sources  []string
	mu       sync.Mutex
	sequence int
}

// e2eSent is one message the harness sent; its alerts are stored with its deliveryID.
type e2eSent struct {
	cloud, tier, source, token, id, deliveryID string
	body                                       []byte
}

// e2eRow is one alert row, as the harness reads it.
type e2eRow struct {
	ID, Tier   string
	RawBody    []byte
	IncidentID *string
	ReceivedOn time.Time
}

func newAlertE2E(t *testing.T) *alertE2E {
	t.Helper()
	ctx := context.Background()
	need := func(key string) string {
		v := os.Getenv(key)
		if v == "" {
			t.Fatalf("%s is not set; run scripts/csm-compose/alert-e2e.sh", key)
		}
		return v
	}
	db, err := pgxpool.New(ctx, need("ALERT_E2E_DATABASE_URL"))
	if err != nil {
		t.Fatalf("connect to the harness database: %v", err)
	}
	t.Cleanup(db.Close)
	sqsClient, err := sqs.NewClient(ctx, sqs.Config{Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: "test"})
	if err != nil {
		t.Fatalf("sqs client: %v", err)
	}
	sb, err := azservicebus.NewClientFromConnectionString(need("ALERT_E2E_SERVICEBUS"), nil)
	if err != nil {
		t.Fatalf("service bus client: %v", err)
	}
	t.Cleanup(func() { _ = sb.Close(context.Background()) })
	h := &alertE2E{
		db:      db,
		sqs:     sqsClient,
		sqsURL:  map[string]string{e2eTierPriority: need("ALERT_E2E_SQS_PRIORITY_URL"), e2eTierStandard: need("ALERT_E2E_SQS_STANDARD_URL")},
		sqsDLQ:  need("ALERT_E2E_SQS_DLQ_URL"),
		sb:      sb,
		sbQueue: map[string]string{e2eTierPriority: need("ALERT_E2E_SB_PRIORITY"), e2eTierStandard: need("ALERT_E2E_SB_STANDARD")},
		senders: map[string]*azservicebus.Sender{},
		// Unique per harness run, so a second run on the same database never shares a fingerprint with the first.
		run:     need("ALERT_E2E_RUN") + strconv.FormatInt(time.Now().Unix()%100000, 10),
		window:  e2eDuration(t, "ALERT_E2E_RELATED_WINDOW", 60*time.Second),
		kafka:   os.Getenv("ALERT_E2E_KAFKA_CONTAINER"),
		samples: map[string][]byte{},
	}
	for tier, q := range h.sbQueue {
		s, err := sb.NewSender(q, nil)
		if err != nil {
			t.Fatalf("service bus sender for %s: %v", q, err)
		}
		h.senders[tier] = s
	}
	files, err := filepath.Glob(filepath.Join("..", "alertsource", "testdata", "samples", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no sample alerts in internal/alertsource/testdata/samples (%v)", err)
	}
	for _, f := range files {
		body, err := os.ReadFile(f) //nolint:gosec // a fixed test data folder
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		h.samples[name] = body
		if !strings.HasSuffix(name, "-resolved") {
			h.sources = append(h.sources, name)
		}
	}
	sort.Strings(h.sources)
	return h
}

func e2eDuration(t *testing.T, key string, def time.Duration) time.Duration {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		t.Fatalf("%s = %q: %v", key, v, err)
	}
	return d
}

// token returns a fingerprint token unique to this run: alerts sent with the same token share a fingerprint.
func (h *alertE2E) token(parts ...string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sequence++
	return strings.Join(append([]string{"e2e"}, parts...), "-") + "-" + h.run + "-" + strconv.Itoa(h.sequence)
}

// sample is a source's sample with its service set to token; resolved picks the source's resolving sample.
func (h *alertE2E) sample(t *testing.T, source string, resolved bool, token string) []byte {
	t.Helper()
	name := source
	if resolved {
		name += "-resolved"
	}
	body, ok := h.samples[name]
	if !ok {
		t.Fatalf("no sample %s.json", name)
	}
	return bytes.ReplaceAll(body, []byte(e2eToken), []byte(token))
}

// send puts one message on a queue. An empty source sends no source property; contentType is left out when empty.
func (h *alertE2E) send(t *testing.T, cloud, tier, source, token string, body []byte) e2eSent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := e2eSent{cloud: cloud, tier: tier, source: source, token: token, body: body, deliveryID: h.deliveryID(token)}
	switch cloud {
	case e2eCloudSQS:
		in := &awssqs.SendMessageInput{QueueUrl: aws.String(h.sqsURL[tier]), MessageBody: aws.String(string(body)),
			MessageAttributes: map[string]sqstypes.MessageAttributeValue{"delivery_id": stringAttribute(s.deliveryID)}}
		if source != "" {
			in.MessageAttributes["source"] = stringAttribute(source)
		}
		out, err := h.sqs.SendMessage(ctx, in)
		if err != nil {
			t.Fatalf("send to SQS %s: %v", tier, err)
		}
		s.id = aws.ToString(out.MessageId)
	case e2eCloudServiceBus:
		s.id = token + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		m := &azservicebus.Message{Body: body, MessageID: &s.id, ApplicationProperties: map[string]any{"delivery_id": s.deliveryID}}
		if source != "" {
			m.ApplicationProperties["source"] = source
		}
		if err := h.senders[tier].SendMessage(ctx, m, nil); err != nil {
			t.Fatalf("send to Service Bus %s: %v", tier, err)
		}
	default:
		t.Fatalf("unknown cloud %q", cloud)
	}
	return s
}

// deliveryID is a delivery id unique to one message of this run, shaped like a gateway's.
func (h *alertE2E) deliveryID(token string) string {
	return "e2e:" + token + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func stringAttribute(v string) sqstypes.MessageAttributeValue {
	return sqstypes.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(v)}
}

// rows returns the alert rows of one sent message, in the order they were stored.
func (h *alertE2E) rows(t *testing.T, s e2eSent) []e2eRow {
	t.Helper()
	q := `SELECT number, tier, raw_body, incident_id::text, received_on FROM alert WHERE delivery_id = $1 ORDER BY number`
	rs, err := h.db.Query(context.Background(), q, s.deliveryID)
	if err != nil {
		t.Fatalf("read alert rows: %v", err)
	}
	defer rs.Close()
	var out []e2eRow
	for rs.Next() {
		var r e2eRow
		if err := rs.Scan(&r.ID, &r.Tier, &r.RawBody, &r.IncidentID, &r.ReceivedOn); err != nil {
			t.Fatalf("scan alert row: %v", err)
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		t.Fatalf("read alert rows: %v", err)
	}
	return out
}

// eventually polls check until it reports done or the deadline passes, then fails with its last message.
func eventually(t *testing.T, within time.Duration, what string, check func() (bool, string)) {
	t.Helper()
	start := time.Now()
	deadline := start.Add(within)
	for {
		done, msg := check()
		if done {
			t.Logf("%s: done in %s", what, time.Since(start).Round(100*time.Millisecond))
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not done after %s: %s", what, within, msg)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// waitStored waits until every message has its alerts stored, and returns them.
func (h *alertE2E) waitStored(t *testing.T, within time.Duration, sent ...e2eSent) map[string][]e2eRow {
	t.Helper()
	return h.waitRows(t, within, "alerts stored", func(e2eRow) bool { return true }, sent...)
}

// waitLinked waits until every message has its alerts stored and each linked to an incident, and returns them.
func (h *alertE2E) waitLinked(t *testing.T, within time.Duration, sent ...e2eSent) map[string][]e2eRow {
	t.Helper()
	return h.waitRows(t, within, "alerts linked to incidents", func(r e2eRow) bool { return r.IncidentID != nil }, sent...)
}

func (h *alertE2E) waitRows(t *testing.T, within time.Duration, what string, done func(e2eRow) bool, sent ...e2eSent) map[string][]e2eRow {
	t.Helper()
	got := map[string][]e2eRow{}
	eventually(t, within, what, func() (bool, string) {
		waiting := 0
		for _, s := range sent {
			rows := h.rows(t, s)
			got[s.deliveryID] = rows
			if len(rows) == 0 {
				waiting++
				continue
			}
			for _, r := range rows {
				if !done(r) {
					waiting++
				}
			}
		}
		return waiting == 0, fmt.Sprintf("%d of %d messages still waiting", waiting, len(sent))
	})
	return got
}

// checkRawBody checks every alert of the message kept exactly the bytes sent.
func checkRawBody(t *testing.T, s e2eSent, rows []e2eRow) {
	t.Helper()
	for i, r := range rows {
		if !bytes.Equal(r.RawBody, s.body) {
			t.Errorf("%s/%s %s alert %d: raw body differs from what was sent (%d bytes stored, %d sent)", s.cloud, s.tier, s.source, i, len(r.RawBody), len(s.body))
		}
	}
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (h *alertE2E) everySource(t *testing.T) {
	var sent []e2eSent
	for _, cloud := range []string{e2eCloudSQS, e2eCloudServiceBus} {
		for _, tier := range []string{e2eTierPriority, e2eTierStandard} {
			for _, src := range h.sources {
				token := h.token("e1", src, cloud, tier)
				sent = append(sent, h.send(t, cloud, tier, src, token, h.sample(t, src, false, token)))
			}
		}
	}
	decided := h.waitLinked(t, 2*time.Minute, sent...)
	incidents := map[string]string{}
	for _, s := range sent {
		rows := decided[s.deliveryID]
		checkRawBody(t, s, rows)
		for i, r := range rows {
			if r.Tier != s.tier {
				t.Errorf("%s/%s %s alert %d: tier %s, want %s", s.cloud, s.tier, s.source, i, r.Tier, s.tier)
			}
			incidents[str(r.IncidentID)] = s.source
		}
	}
	if len(incidents) != len(sent) {
		t.Errorf("incidents = %d, want one per message (%d): every message has its own fingerprint", len(incidents), len(sent))
	}
	h.checkIncidentsAlertBorn(t, incidents)
	h.checkQueuesEmpty(t)
	t.Logf("E1: %d messages (%d sources x 2 clouds x 2 tiers), %d incidents, raw bodies byte for byte", len(sent), len(h.sources), len(incidents))
}

// checkIncidentsAlertBorn checks each incident carries the alert correlation tag and nothing failed to publish for it.
func (h *alertE2E) checkIncidentsAlertBorn(t *testing.T, incidents map[string]string) {
	t.Helper()
	ids := make([]string, 0, len(incidents))
	for id := range incidents {
		ids = append(ids, id)
	}
	var tagged, failed int
	if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM incident WHERE id::text = ANY($1) AND correlation_id LIKE '[fp:%'`, ids).Scan(&tagged); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM event_publish_failures WHERE entity_id = ANY($1)`, ids).Scan(&failed); err != nil {
		t.Fatal(err)
	}
	if tagged != len(ids) || failed != 0 {
		t.Errorf("incidents tagged %d of %d, incident.created publish failures %d; want all tagged and none failed", tagged, len(ids), failed)
	}
}

func (h *alertE2E) duplicatesAndUnreadable(t *testing.T) {
	for _, cloud := range []string{e2eCloudSQS, e2eCloudServiceBus} {
		token := h.token("e2", cloud)
		first := h.send(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token))
		created := h.waitLinked(t, time.Minute, first)[first.deliveryID]
		if len(created) != 1 {
			t.Fatalf("%s: first alert = %+v, want one alert raising an incident", cloud, created)
		}
		incident := str(created[0].IncidentID)
		deadLettered := h.deadLettered(t)

		repeats := []e2eSent{
			h.send(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token)),
			h.send(t, cloud, e2eTierStandard, "prometheus", token, h.sample(t, "prometheus", false, token)),
			h.send(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", true, token)),
		}
		badToken := h.token("e2bad", cloud)
		unreadable := map[string]e2eSent{
			"NoSource":        h.send(t, cloud, e2eTierStandard, "", badToken, h.sample(t, "prometheus", false, badToken)),
			"UnknownSource":   h.send(t, cloud, e2eTierStandard, "no-such-source", badToken, h.sample(t, "prometheus", false, badToken)),
			"TransformFailed": h.send(t, cloud, e2eTierStandard, "prometheus", badToken, []byte(`{"alerts": "not a list"`)),
		}
		decided := h.waitLinked(t, time.Minute, repeats...)
		for _, s := range repeats {
			for _, r := range decided[s.deliveryID] {
				if str(r.IncidentID) != incident {
					t.Errorf("%s repeat %s: incident %q; want it attached to %s", cloud, s.token, str(r.IncidentID), incident)
				}
			}
		}
		// An unreadable message stores nothing and is dead-lettered with its reason.
		eventually(t, 30*time.Second, cloud+" unreadable messages dead-lettered", func() (bool, string) {
			n := h.deadLettered(t) - deadLettered
			return n == len(unreadable), fmt.Sprintf("%d of %d dead-lettered", n, len(unreadable))
		})
		for reason, s := range unreadable {
			if rows := h.rows(t, s); len(rows) != 0 {
				t.Errorf("%s %s: %d alerts stored, want none: an unreadable message is only dead-lettered", cloud, reason, len(rows))
			}
		}

		// Every repeat writes its own note: the creation note, two duplicates and an OK, each linking its alert.
		eventually(t, 30*time.Second, cloud+" work notes", func() (bool, string) {
			notes := h.workNotes(t, incident)
			return len(notes) == 4, fmt.Sprintf("%d work notes", len(notes))
		})
		notes := h.workNotes(t, incident)
		duplicates, oks := 0, 0
		for _, n := range notes[1:] {
			if !strings.Contains(n, `/operations/alerts/ALT`) {
				t.Errorf("%s work note %q does not link its alert", cloud, n)
			}
			switch {
			case strings.HasPrefix(n, "Duplicate alert received."):
				duplicates++
			case strings.HasPrefix(n, "OK alert received."):
				oks++
			}
		}
		if !strings.HasPrefix(notes[0], "New alert received.") || duplicates != 2 || oks != 1 {
			t.Errorf("%s work notes = %q; want the creation note, two duplicate notes and one OK note", cloud, notes)
		}
	}
	h.checkQueuesEmpty(t)
}

func (h *alertE2E) workNotes(t *testing.T, incidentID string) []string {
	t.Helper()
	rs, err := h.db.Query(context.Background(), `SELECT content FROM comment WHERE work_item_id = $1::uuid AND type = 'WORK_NOTE' ORDER BY created_on`, incidentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var notes []string
	for rs.Next() {
		var c string
		if err := rs.Scan(&c); err != nil {
			t.Fatal(err)
		}
		notes = append(notes, c)
	}
	return notes
}

func (h *alertE2E) relatedIncident(t *testing.T) {
	ctx := context.Background()
	token := h.token("e3")
	fire := func() e2eRow {
		t.Helper()
		s := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token))
		rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
		if len(rows) != 1 {
			t.Fatalf("rows = %d, want 1", len(rows))
		}
		return rows[0]
	}
	resolve := func(id string, ago time.Duration) {
		t.Helper()
		if _, err := h.db.Exec(ctx, `UPDATE incident SET state = 'RESOLVED', resolved_on = now() - make_interval(secs => $2) WHERE id = $1::uuid`, id, ago.Seconds()); err != nil {
			t.Fatalf("resolve incident: %v", err)
		}
	}
	parentOf := func(id string) (parent *string, state string) {
		t.Helper()
		if err := h.db.QueryRow(ctx, `SELECT parent_incident_id::text, state::text FROM incident WHERE id = $1::uuid`, id).Scan(&parent, &state); err != nil {
			t.Fatal(err)
		}
		return parent, state
	}

	a := fire()
	if parent, _ := parentOf(str(a.IncidentID)); parent != nil {
		t.Fatalf("first alert's incident has parent %q, want a new incident with none", str(parent))
	}
	resolve(str(a.IncidentID), 0)
	b := fire()
	parent, _ := parentOf(str(b.IncidentID))
	if str(b.IncidentID) == str(a.IncidentID) || str(parent) != str(a.IncidentID) {
		t.Errorf("re-fire inside the window: new incident %v, parent %q; want a new incident whose parent is %s",
			str(b.IncidentID) != str(a.IncidentID), str(parent), str(a.IncidentID))
	}
	if _, state := parentOf(str(a.IncidentID)); state != "RESOLVED" {
		t.Errorf("the resolved incident is now %s; it must never be reopened", state)
	}
	if notes := h.workNotes(t, str(b.IncidentID)); len(notes) == 0 || !strings.Contains(notes[0], "previous incident was resolved") {
		t.Errorf("related incident's creation note = %q, want it to say why it is linked", notes)
	}

	resolve(str(a.IncidentID), h.window+30*time.Second)
	resolve(str(b.IncidentID), h.window+30*time.Second)
	c := fire()
	parent, _ = parentOf(str(c.IncidentID))
	if str(c.IncidentID) == str(b.IncidentID) || parent != nil {
		t.Errorf("re-fire after the window: incident %q, parent %q; want a new incident with no link", str(c.IncidentID), str(parent))
	}
}

func (h *alertE2E) storm(t *testing.T) {
	ctx := context.Background()
	const fingerprints, perFingerprint, priorities = 40, 10, 40
	var standard, priority []e2eSent
	batch := func(tier string, msgs []e2eSent) []e2eSent {
		t.Helper()
		entries := make([]sqstypes.SendMessageBatchRequestEntry, len(msgs))
		for i, m := range msgs {
			msgs[i].deliveryID = h.deliveryID(m.token)
			entries[i] = sqstypes.SendMessageBatchRequestEntry{Id: aws.String("m" + strconv.Itoa(i)), MessageBody: aws.String(string(m.body)),
				MessageAttributes: map[string]sqstypes.MessageAttributeValue{"source": stringAttribute("prometheus"), "delivery_id": stringAttribute(msgs[i].deliveryID)}}
		}
		out, err := h.sqs.SendMessageBatch(ctx, &awssqs.SendMessageBatchInput{QueueUrl: aws.String(h.sqsURL[tier]), Entries: entries})
		if err != nil || len(out.Failed) > 0 {
			t.Fatalf("send batch: %v (%d failed)", err, len(out.Failed))
		}
		for _, ok := range out.Successful {
			i, _ := strconv.Atoi(strings.TrimPrefix(aws.ToString(ok.Id), "m"))
			msgs[i].id = aws.ToString(ok.MessageId)
		}
		return msgs
	}
	tokens := make([]string, fingerprints)
	for i := range tokens {
		tokens[i] = h.token("e4std", strconv.Itoa(i))
	}
	for round := range perFingerprint {
		for start := 0; start < fingerprints; start += 10 {
			var msgs []e2eSent
			for _, tok := range tokens[start : start+10] {
				msgs = append(msgs, e2eSent{cloud: e2eCloudSQS, tier: e2eTierStandard, source: "prometheus", token: tok, body: h.sample(t, "prometheus", false, tok)})
			}
			standard = append(standard, batch(e2eTierStandard, msgs)...)
		}
		if round == perFingerprint/2 {
			for start := 0; start < priorities; start += 10 {
				var msgs []e2eSent
				for range 10 {
					tok := h.token("e4pri")
					msgs = append(msgs, e2eSent{cloud: e2eCloudSQS, tier: e2eTierPriority, source: "prometheus", token: tok, body: h.sample(t, "prometheus", false, tok)})
				}
				priority = append(priority, batch(e2eTierPriority, msgs)...)
			}
		}
	}
	all := append(slices.Clone(standard), priority...)
	decided := h.waitLinked(t, 4*time.Minute, all...)

	// The alert that raised an incident is the earliest of its fingerprint; received to decided is when its incident was created.
	incidentOf := map[string]map[string]bool{}
	firstOf := map[string]e2eRow{}
	tierOf := map[string]string{}
	for _, s := range all {
		for _, r := range decided[s.deliveryID] {
			if incidentOf[s.token] == nil {
				incidentOf[s.token] = map[string]bool{}
			}
			incidentOf[s.token][str(r.IncidentID)] = true
			if f, ok := firstOf[s.token]; !ok || r.ReceivedOn.Before(f.ReceivedOn) {
				firstOf[s.token] = r
			}
			tierOf[s.token] = s.tier
		}
	}
	for tok, incidents := range incidentOf {
		if len(incidents) != 1 {
			t.Errorf("fingerprint %s: %d incidents, want exactly one", tok, len(incidents))
		}
	}
	var priorityWaits, standardWaits []time.Duration
	for tok, r := range firstOf {
		var createdOn time.Time
		if err := h.db.QueryRow(ctx, `SELECT created_on FROM work_item WHERE id = $1::uuid`, str(r.IncidentID)).Scan(&createdOn); err != nil {
			t.Fatal(err)
		}
		wait := createdOn.Sub(r.ReceivedOn)
		if tierOf[tok] == e2eTierPriority {
			priorityWaits = append(priorityWaits, wait)
		} else {
			standardWaits = append(standardWaits, wait)
		}
	}
	p95 := func(d []time.Duration) time.Duration {
		if len(d) == 0 {
			return 0
		}
		slices.Sort(d)
		return d[(len(d)*95+99)/100-1] // the nearest-rank 95th percentile
	}
	t.Logf("E4: %d standard alerts (%d fingerprints), %d priority; received to incident created p95: priority %s, standard %s",
		len(standard), fingerprints, len(priority), p95(priorityWaits), p95(standardWaits))
	if p := p95(priorityWaits); p > 5*time.Second {
		t.Errorf("priority p95 received to incident created = %s, want under 5s", p)
	}
}

func (h *alertE2E) eventHubDown(t *testing.T) {
	if h.kafka == "" {
		t.Skip("ALERT_E2E_KAFKA_CONTAINER not set")
	}
	docker := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments, the local stack's container
			t.Fatalf("docker %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	deadLettered := h.deadLettered(t)
	docker("pause", h.kafka)
	paused := true
	t.Cleanup(func() {
		if paused {
			_ = exec.Command("docker", "unpause", h.kafka).Run() //nolint:gosec // see above
		}
	})

	var sent []e2eSent
	for _, cloud := range []string{e2eCloudSQS, e2eCloudServiceBus} {
		for i := range 10 {
			tier := e2eTierPriority
			if i%2 == 1 {
				tier = e2eTierStandard
			}
			token := h.token("e5", cloud)
			sent = append(sent, h.send(t, cloud, tier, "prometheus", token, h.sample(t, "prometheus", false, token)))
		}
	}
	// While the hub is down: none is decided, every message stays in its queue (stored or not: the breaker pauses
	// intake after a few failed publishes, so some are not even received), none is dead-lettered.
	time.Sleep(30 * time.Second)
	stored := 0
	for _, s := range sent {
		rows := h.rows(t, s)
		if len(rows) > 0 {
			stored++
		}
		for _, r := range rows {
			if r.IncidentID != nil {
				t.Errorf("alert %s decided while Event Hub was down", r.ID)
			}
		}
	}
	if n := h.sqsMessages(t, h.sqsURL[e2eTierPriority]) + h.sqsMessages(t, h.sqsURL[e2eTierStandard]); n != 10 {
		t.Errorf("SQS holds %d messages while the hub is down, want all 10: none may be acknowledged", n)
	}
	if n := h.sbPeek(t, h.sbQueue[e2eTierPriority], false) + h.sbPeek(t, h.sbQueue[e2eTierStandard], false); n != 10 {
		t.Errorf("Service Bus holds %d messages while the hub is down, want all 10", n)
	}
	h.checkNothingDeadLettered(t, deadLettered)
	t.Logf("E5: with Kafka paused for 30 s, %d of %d alerts stored (the breaker paused intake), none decided or acknowledged", stored, len(sent))

	docker("unpause", h.kafka)
	paused = false
	decided := h.waitLinked(t, 3*time.Minute, sent...)
	incidents := map[string]bool{}
	for _, s := range sent {
		for _, r := range decided[s.deliveryID] {
			incidents[str(r.IncidentID)] = true
		}
	}
	if len(incidents) != len(sent) {
		t.Errorf("incidents after the outage = %d, want one per alert (%d)", len(incidents), len(sent))
	}
	h.checkQueuesEmpty(t)
	h.checkNothingDeadLettered(t, deadLettered)
}

func (h *alertE2E) hybrid(t *testing.T) {
	ctx := context.Background()
	count := func(q string) int {
		t.Helper()
		var n int
		if err := h.db.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	incidentsBefore, notesBefore := count(`SELECT count(*) FROM incident`), count(`SELECT count(*) FROM comment`)
	var sent []e2eSent
	for _, src := range h.sources {
		token := h.token("e11", src)
		sent = append(sent, h.send(t, e2eCloudSQS, e2eTierPriority, src, token, h.sample(t, src, false, token)))
	}
	repeat := sent[0]
	sent = append(sent, h.send(t, e2eCloudServiceBus, e2eTierStandard, repeat.source, repeat.token, h.sample(t, repeat.source, false, repeat.token)))
	stored := h.waitStored(t, 2*time.Minute, sent...)
	for _, s := range sent {
		checkRawBody(t, s, stored[s.deliveryID])
	}
	h.checkQueuesEmpty(t)
	// Hybrid only logs what it would have done; give the processor time to decide, then nothing may be linked.
	time.Sleep(15 * time.Second)
	for _, s := range sent {
		for _, r := range h.rows(t, s) {
			if r.IncidentID != nil {
				t.Errorf("hybrid %s: alert %s linked to %s; want nothing raised or linked", s.source, r.ID, *r.IncidentID)
			}
		}
	}
	if after := count(`SELECT count(*) FROM incident`); after != incidentsBefore {
		t.Errorf("incidents %d -> %d in hybrid, want no change", incidentsBefore, after)
	}
	if after := count(`SELECT count(*) FROM comment`); after != notesBefore {
		t.Errorf("comments %d -> %d in hybrid, want no change", notesBefore, after)
	}
	t.Logf("E11: %d alerts stored, no incident or note written", len(sent))
}

// noneUnlinked checks every alert this run sent was linked to an incident: none was dropped after its retries.
func (h *alertE2E) noneUnlinked(t *testing.T) {
	var unlinked int
	if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM alert WHERE delivery_id LIKE 'e2e:%' AND delivery_id LIKE '%-' || $1 || '-%' AND incident_id IS NULL`, h.run).Scan(&unlinked); err != nil {
		t.Fatal(err)
	}
	if unlinked != 0 {
		t.Errorf("%d alerts of this run were never linked to an incident", unlinked)
	}
}

func (h *alertE2E) sqsMessages(t *testing.T, url string) int {
	t.Helper()
	out, err := h.sqs.GetQueueAttributes(context.Background(), &awssqs.GetQueueAttributesInput{QueueUrl: aws.String(url),
		AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameApproximateNumberOfMessages, sqstypes.QueueAttributeNameApproximateNumberOfMessagesNotVisible}})
	if err != nil {
		t.Fatalf("SQS queue attributes: %v", err)
	}
	n := 0
	for _, k := range []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameApproximateNumberOfMessages, sqstypes.QueueAttributeNameApproximateNumberOfMessagesNotVisible} {
		v, _ := strconv.Atoi(out.Attributes[string(k)])
		n += v
	}
	return n
}

// sbPeek counts up to 100 messages on a Service Bus queue, or its dead-letter queue, without taking them.
func (h *alertE2E) sbPeek(t *testing.T, queue string, deadLetter bool) int {
	t.Helper()
	opts := &azservicebus.ReceiverOptions{}
	if deadLetter {
		opts.SubQueue = azservicebus.SubQueueDeadLetter
	}
	r, err := h.sb.NewReceiverForQueue(queue, opts)
	if err != nil {
		t.Fatalf("service bus receiver: %v", err)
	}
	defer func() { _ = r.Close(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	msgs, err := r.PeekMessages(ctx, 100, nil)
	if err != nil {
		t.Fatalf("peek %s: %v", queue, err)
	}
	return len(msgs)
}

func (h *alertE2E) checkQueuesEmpty(t *testing.T) {
	t.Helper()
	eventually(t, time.Minute, "queues empty", func() (bool, string) {
		n := h.sqsMessages(t, h.sqsURL[e2eTierPriority]) + h.sqsMessages(t, h.sqsURL[e2eTierStandard]) +
			h.sbPeek(t, h.sbQueue[e2eTierPriority], false) + h.sbPeek(t, h.sbQueue[e2eTierStandard], false)
		return n == 0, fmt.Sprintf("%d messages left", n)
	})
}

// deadLettered counts the messages in every dead-letter queue.
func (h *alertE2E) deadLettered(t *testing.T) int {
	t.Helper()
	return h.sqsMessages(t, h.sqsDLQ) + h.sbPeek(t, h.sbQueue[e2eTierPriority], true) + h.sbPeek(t, h.sbQueue[e2eTierStandard], true)
}

// checkNothingDeadLettered checks no message was dead-lettered since the dead-letter queues held before.
func (h *alertE2E) checkNothingDeadLettered(t *testing.T, before int) {
	t.Helper()
	if n := h.deadLettered(t) - before; n != 0 {
		t.Errorf("%d messages dead-lettered, want none", n)
	}
}

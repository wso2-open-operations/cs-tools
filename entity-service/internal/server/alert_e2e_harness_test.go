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
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertqueue/sqs"
)

// TestServeAlertE2EHarness drives the SRE alert pipeline (v2) end to end, through the three flow diagrams: it POSTs
// scrubbed sample alerts of every source to the Alert Edge, which queues them on SQS or Service Bus, and checks in the
// database what the CSM consumer and the alert processor did with them, up to the incident and its work notes,
// narrating each step on stdout so a run can be shown. Locally the edge is a stand-in (alert_e2e_edge_test.go).
// scripts/csm-compose/alert-e2e.sh runs it; skipped unless ALERT_E2E=1.
//
// ALERT_E2E_TARGET picks where:
//   - local (default; also CI): the edge stand-in, LocalStack SQS and the Service Bus emulator, a throwaway database,
//     the build under test started by the script. Every scenario runs, v2 then hybrid.
//   - dev: the dev environment's own edge (ALERT_E2E_EDGE_URL; without it, its queues), queues and database, from the
//     environment, after ALERT_E2E_DEV_CONFIRM=yes. Only the scenarios that write nothing to the database and break
//     nothing run (marked dev below); they raise real incidents there, on alerts whose service starts with "e2e-".
//
// The harness reads the database as postgres (no RLS) and writes to it only in S7 and S8 (local only), which resolve
// or age their own incidents. Every message carries a delivery_id, as the gateways set one; its alerts are found by it.
// S4, S6 and S9 send straight to the queues: they need messages a working gateway never sends.
func TestServeAlertE2EHarness(t *testing.T) {
	if os.Getenv("ALERT_E2E") != "1" {
		t.Skip("set ALERT_E2E=1 (scripts/csm-compose/alert-e2e.sh does) to run the alert end-to-end harness")
	}
	h := newAlertE2E(t)
	switch mode := os.Getenv("ALERT_E2E_MODE"); mode {
	case "v2":
		for _, sc := range []e2eScenario{
			{"S1", "every source, both tiers, both clouds", true, h.everySource, ""},
			{"S2", "one message with two alerts", true, h.twoAlertsOneMessage, ""},
			{"S3", "a repeat and a resolve attach to the open incident, each with a work note", true, h.repeatsAttach, ""},
			{"S4", "unreadable messages are dead-lettered and nothing is stored", false, h.unreadable,
				"a gateway never sends a message without a source; this checks the consumer's dead-letter path"},
			{"S5", "a resolve with nothing open raises nothing", true, h.resolveWithNothingOpen, ""},
			{"S6", "a firing alert that a later alert already resolved raises nothing", true, h.firingAlreadyResolved,
				"the gateway stamps received_at itself; the scenario sets it to send two alerts out of order"},
			{"S7", "a re-fire inside and after the related incident window", false, h.relatedIncident, ""},
			{"S8", "an old open incident: a resolve still reaches it, a new firing alert opens another", false, h.oldOpenIncident, ""},
			{"S9", "one gateway delivery id through both tiers and both clouds is stored once", false, h.gatewayDeliveryID,
				"it plays a gateway resending one request under its delivery id"},
			{"S10", "a storm of 400 standard and 40 priority alerts", false, h.storm, ""},
			{"S11", "the database is down while alerts arrive", false, h.databaseDown, ""},
			{"S13", "the edge: a gateway down, the load balancer fails over", false, h.gatewayFailover, ""},
			{"S14", "the edge: the queue refuses twice, the gateway retries", false, h.gatewayRetry, ""},
			{"S15", "the edge: the queue stays down, Chat fallback, then 503", false, h.chatFallback, ""},
		} {
			h.scenario(t, sc)
		}
		t.Run("no alert left unlinked", func(t *testing.T) { h.noneUnlinked(t) })
	case "smart":
		if h.dev {
			t.Fatal("ALERT_E2E_MODE=smart runs locally only: it raises and resolves smart incidents")
		}
		for _, sc := range []e2eScenario{
			{"S16", "smart incidents: the model groups a window, one smart incident per group, resolve cascades", false, h.smartIncident, ""},
			{"S17", "smart incidents: every alert type recovers inside its window, nothing raised, no model call", false, h.smartRecover, ""},
			{"S18", "smart incidents: the next window continues the previous one's smart incident", false, h.smartContinue, ""},
			{"S19", "smart incidents: alerts of the Default service (no service of their own) are never grouped", false, h.smartDefaultService, ""},
		} {
			h.scenario(t, sc)
		}
	case "demo":
		// ALERT_E2E_DEMO picks one narrated demo (demoScenarios) by number or key, the first when unset. Every demo but
		// D5 also runs on dev (alert-e2e.sh demo-dev): it raises real incidents there and leaves them open, and writes
		// nothing to the database itself.
		d, err := pickDemo(os.Getenv("ALERT_E2E_DEMO"), h.dev)
		if err != nil {
			t.Fatal(err)
		}
		h.scenario(t, e2eScenario{d.id, "demo: " + d.title, !d.localOnly, func(t *testing.T) { d.run(h, t) }, ""})
	case "hybrid":
		if h.dev {
			t.Fatal("ALERT_E2E_MODE=hybrid has no dev scenario yet (S12 runs locally and in CI only): run dev in v2")
		}
		h.scenario(t, e2eScenario{"S12", "hybrid stores alerts and raises nothing", false, h.hybrid, ""})
	default:
		t.Fatalf("ALERT_E2E_MODE = %q, want v2, hybrid, smart or demo", mode)
	}
}

// e2eScenario is one end-to-end scenario; dev marks the ones safe to run against the dev environment, and direct says
// why it sends straight to the queues instead of through the edge.
type e2eScenario struct {
	id, title string
	dev       bool
	fn        func(*testing.T)
	direct    string
}

// scenario runs one scenario as a subtest, narrating its start and result; on the dev target only dev scenarios run.
func (h *alertE2E) scenario(t *testing.T, sc e2eScenario) {
	t.Run(sc.id+" "+sc.title, func(t *testing.T) {
		if h.dev && !sc.dev {
			t.Skip("not run against the dev environment: it writes to the database, dead-letters or stresses the queues")
		}
		fmt.Printf("\n== %s  %s\n", sc.id, sc.title)
		switch {
		case sc.direct != "":
			say("path: queue -> CSM consumer -> alert processor (straight to the queue: %s)", sc.direct)
		case h.edge == nil && h.edgeURL == "":
			say("path: queue -> CSM consumer -> alert processor (no edge configured)")
		default:
			say("path: monitoring source -> Alert Edge -> queue -> CSM consumer -> alert processor -> incident")
		}
		start := time.Now()
		defer func() {
			took := time.Since(start).Round(100 * time.Millisecond)
			switch {
			case t.Failed():
				fmt.Printf("   FAILED %s after %s\n", sc.id, took)
			case t.Skipped():
				fmt.Printf("   SKIPPED %s after %s\n", sc.id, took)
			default:
				fmt.Printf("   PASSED %s in %s\n", sc.id, took)
			}
		}()
		sc.fn(t)
	})
}

// say narrates one step of a scenario.
func say(format string, args ...any) { fmt.Printf("   "+format+"\n", args...) }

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
	dev      bool
	clouds   []string
	db       *pgxpool.Pool
	sqs      *awssqs.Client
	sqsURL   map[string]string
	sqsDLQ   string
	sb       *azservicebus.Client
	sbQueue  map[string]string
	senders  map[string]*azservicebus.Sender
	run      string
	window   time.Duration
	samples  map[string][]byte
	sources  []string
	mu       sync.Mutex
	sequence int
	numbers  map[string]string
	// sent maps the delivery id of every message this run sent to its token.
	sent map[string]string

	edge       *e2eEdge // the stand-in edge (local target)
	edgeURL    string   // the real edge (dev target), with {source} and {tier}
	edgeHeader string   // one "Name: value" header the real edge needs
	edgeClient *http.Client
}

// e2eSent is one message the harness sent, through the edge or straight to a queue; its alerts are stored with its
// deliveryID.
type e2eSent struct {
	cloud, tier, source, token, id, deliveryID string
	body                                       []byte
	viaEdge                                    bool
	edge                                       edgeAnswer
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
	h := &alertE2E{
		sqsURL:  map[string]string{},
		sbQueue: map[string]string{},
		senders: map[string]*azservicebus.Sender{},
		// Unique per harness run, so a second run on the same database never shares a fingerprint with the first.
		run:     need("ALERT_E2E_RUN") + strconv.FormatInt(time.Now().Unix()%100000, 10),
		window:  e2eDuration(t, "ALERT_E2E_RELATED_WINDOW", 60*time.Second),
		samples: map[string][]byte{},
		numbers: map[string]string{},
		sent:    map[string]string{},
	}
	switch target := os.Getenv("ALERT_E2E_TARGET"); target {
	case "", "local":
	case "dev":
		if os.Getenv("ALERT_E2E_DEV_CONFIRM") != "yes" {
			t.Fatal("the dev target raises real incidents in the dev environment: set ALERT_E2E_DEV_CONFIRM=yes to run it")
		}
		h.dev = true
	default:
		t.Fatalf("ALERT_E2E_TARGET = %q, want local or dev", target)
	}
	poolConfig, err := pgxpool.ParseConfig(need("ALERT_E2E_DATABASE_URL"))
	if err != nil {
		t.Fatalf("ALERT_E2E_DATABASE_URL: %v", err)
	}
	// alert and the incident tables are FORCE ROW LEVEL SECURITY: a dev role without BYPASSRLS sees their rows only as
	// the internal identity. Locally the harness connects as postgres, which bypasses RLS anyway.
	poolConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SELECT set_config('app.is_internal', 'true', false)`)
		return err
	}
	db, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatalf("connect to the harness database: %v", err)
	}
	t.Cleanup(db.Close)
	h.db = db

	// SQS: LocalStack's test keys locally; on dev the given keys, or the default AWS credential chain.
	if p, s := os.Getenv("ALERT_E2E_SQS_PRIORITY_URL"), os.Getenv("ALERT_E2E_SQS_STANDARD_URL"); p != "" && s != "" {
		cfg := sqs.Config{Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: "test"}
		if h.dev {
			cfg = sqs.Config{Region: cmp.Or(os.Getenv("ALERT_E2E_SQS_REGION"), sqs.RegionOf(p)),
				AccessKeyID: os.Getenv("ALERT_E2E_SQS_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("ALERT_E2E_SQS_SECRET_ACCESS_KEY")}
		}
		client, err := sqs.NewClient(ctx, cfg)
		if err != nil {
			t.Fatalf("sqs client: %v", err)
		}
		h.sqs, h.sqsURL[e2eTierPriority], h.sqsURL[e2eTierStandard] = client, p, s
		h.sqsDLQ = os.Getenv("ALERT_E2E_SQS_DLQ_URL")
		h.clouds = append(h.clouds, e2eCloudSQS)
	}
	if conn := os.Getenv("ALERT_E2E_SERVICEBUS"); conn != "" {
		sb, err := azservicebus.NewClientFromConnectionString(conn, nil)
		if err != nil {
			t.Fatalf("service bus client: %v", err)
		}
		t.Cleanup(func() { _ = sb.Close(context.Background()) })
		h.sb = sb
		h.sbQueue[e2eTierPriority], h.sbQueue[e2eTierStandard] = need("ALERT_E2E_SB_PRIORITY"), need("ALERT_E2E_SB_STANDARD")
		for tier, q := range h.sbQueue {
			s, err := sb.NewSender(q, nil)
			if err != nil {
				t.Fatalf("service bus sender for %s: %v", q, err)
			}
			h.senders[tier] = s
		}
		h.clouds = append(h.clouds, e2eCloudServiceBus)
	}
	if len(h.clouds) == 0 && harnessNeedsQueues(h.dev, os.Getenv("ALERT_E2E_MODE"), os.Getenv("ALERT_E2E_EDGE_URL")) {
		t.Fatal("no queues to send to: set ALERT_E2E_SQS_PRIORITY_URL and _STANDARD_URL, or ALERT_E2E_SERVICEBUS and its queues")
	}
	if !h.dev && len(h.clouds) != 2 {
		t.Fatal("the local target sends through both clouds; set the SQS and the Service Bus settings")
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
	if h.dev {
		// One source is enough to prove the path in dev; every incident there is a real one.
		h.sources = strings.Split(cmp.Or(os.Getenv("ALERT_E2E_SOURCES"), "prometheus"), ",")
	}
	where := "local stack"
	if h.dev {
		where = "dev environment"
	}
	h.edgeSettings(t)
	fmt.Printf("SRE alerts v2 end to end: %s, run %s, clouds %s, %d sources\n", where, h.run,
		cmpOr(strings.Join(h.clouds, " + "), "chosen by the edge"), len(h.sources))
	fmt.Printf("  %s\n", h.edgeDescription())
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

// send is a monitoring source sending one request: through the edge (pinned to cloud's gateway on the stand-in), or
// straight to cloud's queue when the dev target has no edge.
func (h *alertE2E) send(t *testing.T, cloud, tier, source, token string, body []byte) e2eSent {
	t.Helper()
	if h.edge != nil || h.edgeURL != "" {
		return h.post(t, cloud, tier, source, token, body)
	}
	return h.queueSend(t, cloud, tier, source, token, body)
}

// queueSend puts one message straight on a queue under a delivery id of its own. An empty source sends no source
// property.
func (h *alertE2E) queueSend(t *testing.T, cloud, tier, source, token string, body []byte) e2eSent {
	t.Helper()
	return h.sendAs(t, cloud, tier, source, token, body, h.deliveryID(token))
}

// tierKnown says whether the harness chose the tier of what it sends: not when the real edge's URL leaves it out.
func (h *alertE2E) tierKnown() bool {
	return h.edge != nil || h.edgeURL == "" || strings.Contains(h.edgeURL, "{tier}")
}

// record remembers a sent message's delivery id, for noneUnlinked and findDelivery.
func (h *alertE2E) record(s e2eSent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent[s.deliveryID] = s.token
}

// sendAs puts one message on a queue under the given delivery id, as a gateway sending one request again does.
func (h *alertE2E) sendAs(t *testing.T, cloud, tier, source, token string, body []byte, deliveryID string) e2eSent {
	t.Helper()
	return h.sendAt(t, cloud, tier, source, token, body, deliveryID, time.Time{})
}

// sendAt is sendAs with the gateway's received_at property set to receivedAt (left out when zero), so a scenario can
// say which of two alerts the gateway accepted first.
func (h *alertE2E) sendAt(t *testing.T, cloud, tier, source, token string, body []byte, deliveryID string, receivedAt time.Time) e2eSent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := e2eSent{cloud: cloud, tier: tier, source: source, token: token, body: body, deliveryID: deliveryID}
	id, err := h.enqueue(ctx, cloud, tier, source, body, deliveryID, receivedAt, token+"-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("send to %s %s: %v", cloud, tier, err)
	}
	s.id = id
	h.record(s)
	return s
}

// enqueue puts one message on cloud's queue for tier with the gateway's properties (source and received_at left out
// when empty) and returns its message id. The harness and the stand-in gateways both send through it.
func (h *alertE2E) enqueue(ctx context.Context, cloud, tier, source string, body []byte, deliveryID string, receivedAt time.Time, sbMessageID string) (string, error) {
	switch cloud {
	case e2eCloudSQS:
		in := &awssqs.SendMessageInput{QueueUrl: aws.String(h.sqsURL[tier]), MessageBody: aws.String(string(body)),
			MessageAttributes: map[string]sqstypes.MessageAttributeValue{"delivery_id": stringAttribute(deliveryID)}}
		if source != "" {
			in.MessageAttributes["source"] = stringAttribute(source)
		}
		if !receivedAt.IsZero() {
			in.MessageAttributes["received_at"] = stringAttribute(receivedAt.UTC().Format(time.RFC3339Nano))
		}
		out, err := h.sqs.SendMessage(ctx, in)
		if err != nil {
			return "", err
		}
		return aws.ToString(out.MessageId), nil
	case e2eCloudServiceBus:
		m := &azservicebus.Message{Body: body, MessageID: &sbMessageID, ApplicationProperties: map[string]any{"delivery_id": deliveryID}}
		if source != "" {
			m.ApplicationProperties["source"] = source
		}
		if !receivedAt.IsZero() {
			m.ApplicationProperties["received_at"] = receivedAt.UTC().Format(time.RFC3339Nano)
		}
		if err := h.senders[tier].SendMessage(ctx, m, nil); err != nil {
			return "", err
		}
		return sbMessageID, nil
	}
	return "", fmt.Errorf("unknown cloud %q", cloud)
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
	q := `SELECT number, tier, raw_body, incident_id::text, gateway_received_on FROM alert WHERE delivery_id = $1 ORDER BY number`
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
	deadline := time.Now().Add(within)
	for {
		done, msg := check()
		if done {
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
	clouds := h.clouds
	if h.realEdge() {
		// The real edge's load balancer picks the gateway, so the cloud is what it reports, not what was asked for.
		clouds = []string{""}
	}
	for _, cloud := range clouds {
		for _, tier := range []string{e2eTierPriority, e2eTierStandard} {
			for _, src := range h.sources {
				token := h.token("s1", src, cloud, tier)
				sent = append(sent, h.send(t, cloud, tier, src, token, h.sample(t, src, false, token)))
			}
		}
	}
	if h.realEdge() {
		say("sent %d alerts through the real edge: %d sources x 2 tiers, each with its own fingerprint", len(sent), len(h.sources))
	} else {
		say("sent %d alerts: %d sources x %d clouds x 2 tiers, each with its own fingerprint", len(sent), len(h.sources), len(clouds))
	}
	say("each line: source, tier -> Alert Edge -> queue -> CSM consumer (stored, with the raw body) -> alert processor (incident)")
	decided := h.waitLinked(t, 2*time.Minute, sent...)
	incidents := map[string]string{}
	for _, s := range sent {
		rows := decided[s.deliveryID]
		checkRawBody(t, s, rows)
		for i, r := range rows {
			if h.tierKnown() && r.Tier != s.tier {
				t.Errorf("%s/%s %s alert %d: tier %s, want %s", s.cloud, s.tier, s.source, i, r.Tier, s.tier)
			}
			incidents[str(r.IncidentID)] = s.source
			say("%-13s %-8s -> %s -> consumer: stored %s (raw body %d B, as sent) -> processor: new incident %s",
				s.source, s.tier, edgeHop(s), r.ID, len(r.RawBody), h.number(t, str(r.IncidentID)))
		}
	}
	if len(incidents) != len(sent) {
		t.Errorf("incidents = %d, want one per message (%d): every message has its own fingerprint", len(incidents), len(sent))
	}
	if h.realEdge() {
		used := map[string]int{}
		for _, s := range sent {
			used[cmpOr(s.cloud, "an unknown cloud ("+s.edge.gateway+")")]++
		}
		say("clouds the real edge used: %v (both are covered only if both are listed)", used)
	}
	h.checkIncidentsAlertBorn(t, incidents)
	h.checkQueuesEmpty(t)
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

func (h *alertE2E) repeatsAttach(t *testing.T) {
	for _, cloud := range h.clouds {
		token := h.token("s3", cloud)
		first := h.send(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token))
		created := h.waitLinked(t, time.Minute, first)[first.deliveryID]
		if len(created) != 1 {
			t.Fatalf("%s: first alert = %+v, want one alert raising an incident", cloud, created)
		}
		incident := str(created[0].IncidentID)
		say("%s: firing alert -> %s -> stored %s -> new incident %s", cloud, edgeHop(first), created[0].ID, h.number(t, incident))

		repeats := []e2eSent{
			h.send(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token)),
			h.send(t, cloud, e2eTierStandard, "prometheus", token, h.sample(t, "prometheus", false, token)),
			h.send(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", true, token)),
		}
		kinds := []string{"repeat", "repeat", "resolve (OK)"}
		decided := h.waitLinked(t, time.Minute, repeats...)
		for i, s := range repeats {
			for _, r := range decided[s.deliveryID] {
				if str(r.IncidentID) != incident {
					t.Errorf("%s %s %s: incident %q; want it attached to %s", cloud, kinds[i], r.ID, str(r.IncidentID), incident)
				}
				say("%s: %s %s via %s -> attached to %s", cloud, kinds[i], r.ID, s.tier, h.number(t, str(r.IncidentID)))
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
		for _, n := range notes {
			say("%s: work note on %s: %q", cloud, h.number(t, incident), firstLine(n))
		}
	}
	h.checkQueuesEmpty(t)
}

func (h *alertE2E) unreadable(t *testing.T) {
	for _, cloud := range h.clouds {
		before := h.deadLettered(t)
		token := h.token("s4", cloud)
		cases := []struct {
			what, source string
			body         []byte
		}{
			{"no source property", "", h.sample(t, "prometheus", false, token)},
			{"an unknown source", "no-such-source", h.sample(t, "prometheus", false, token)},
			{"a body the transform refuses", "prometheus", []byte(`{"alerts": "not a list"`)},
			{"an empty alert list", "prometheus", []byte(`{"receiver":"e2e","status":"firing","alerts":[]}`)},
		}
		sent := make([]e2eSent, len(cases))
		for i, c := range cases {
			sent[i] = h.queueSend(t, cloud, e2eTierStandard, c.source, token, c.body)
		}
		eventually(t, 30*time.Second, cloud+" unreadable messages dead-lettered", func() (bool, string) {
			n := h.deadLettered(t) - before
			return n == len(cases), fmt.Sprintf("%d of %d dead-lettered", n, len(cases))
		})
		for i, c := range cases {
			if rows := h.rows(t, sent[i]); len(rows) != 0 {
				t.Errorf("%s, %s: %d alerts stored, want none: an unreadable message is only dead-lettered", cloud, c.what, len(rows))
			}
			say("%s: message with %s -> dead-lettered with its reason, nothing stored", cloud, c.what)
		}
	}
	h.checkQueuesEmpty(t)
}

func (h *alertE2E) twoAlertsOneMessage(t *testing.T) {
	cloud := h.clouds[0]
	first, second := h.token("s2a"), h.token("s2b")
	var msg map[string]any
	if err := json.Unmarshal(h.sample(t, "prometheus", false, first), &msg); err != nil {
		t.Fatal(err)
	}
	alerts, _ := msg["alerts"].([]any)
	if len(alerts) != 1 {
		t.Fatalf("the prometheus sample has %d alerts, want 1", len(alerts))
	}
	var other map[string]any
	raw, _ := json.Marshal(alerts[0])
	if err := json.Unmarshal(raw, &other); err != nil {
		t.Fatal(err)
	}
	labels, _ := other["labels"].(map[string]any)
	if labels == nil {
		t.Fatal("the prometheus sample's alert has no labels")
	}
	labels["service"] = second
	msg["alerts"] = append(alerts, other)
	body, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	s := h.send(t, cloud, e2eTierPriority, "prometheus", first, body)
	say("one request carrying two alerts (services %s and %s) -> %s", first, second, edgeHop(s))
	rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want one per alert in the message (2)", len(rows))
	}
	checkRawBody(t, s, rows)
	if str(rows[0].IncidentID) == str(rows[1].IncidentID) {
		t.Errorf("both alerts joined incident %s; they have different fingerprints, so want one incident each", str(rows[0].IncidentID))
	}
	for _, r := range rows {
		say("stored %s under the message's one delivery id (raw body %d B, as sent) -> new incident %s", r.ID, len(r.RawBody), h.number(t, str(r.IncidentID)))
	}
	h.checkQueuesEmpty(t)
}

// settled waits until the messages sent so far are decided. Locally the queues empty out (a message is acknowledged
// only once its alerts are decided); on the dev target, where other traffic shares the queues, it waits 20 s.
func (h *alertE2E) settled(t *testing.T) {
	t.Helper()
	if h.dev {
		time.Sleep(20 * time.Second)
		return
	}
	eventually(t, time.Minute, "queues empty", func() (bool, string) {
		n := h.queued(t)
		return n == 0, fmt.Sprintf("%d messages left", n)
	})
}

// staysUnlinked, on the dev target, watches an alert for 40 s more after settled and fails as soon as it is linked. The
// alert table keeps no decision, so "not decided yet" and "raised nothing" look the same; locally the empty queues say
// it was decided, while on dev, with other traffic on the queues, a decision that comes late is caught only within this
// window.
func (h *alertE2E) staysUnlinked(t *testing.T, s e2eSent) {
	t.Helper()
	if !h.dev {
		return
	}
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Second) {
		for _, r := range h.rows(t, s) {
			if r.IncidentID != nil {
				t.Fatalf("alert %s linked to %s while watched after settling; want nothing raised", r.ID, *r.IncidentID)
			}
		}
	}
}

func (h *alertE2E) resolveWithNothingOpen(t *testing.T) {
	token := h.token("s5")
	s := h.send(t, h.clouds[0], e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", true, token))
	say("sent a resolve (OK) for %s, which has no open incident", token)
	h.waitStored(t, time.Minute, s)
	h.settled(t)
	h.staysUnlinked(t, s)
	for _, r := range h.rows(t, s) {
		if r.IncidentID != nil {
			t.Errorf("resolve %s linked to %s; want nothing raised", r.ID, *r.IncidentID)
		}
		say("stored %s -> nothing raised (IGNORED): nothing open to resolve", r.ID)
	}
}

func (h *alertE2E) firingAlreadyResolved(t *testing.T) {
	cloud, token := h.clouds[0], h.token("s6")
	accepted := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	resolve := h.sendAt(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", true, token), h.deliveryID(token), accepted.Add(5*time.Second))
	h.waitStored(t, time.Minute, resolve)
	h.settled(t)
	say("resolve for %s, accepted by the gateway at %s UTC, decided first: nothing open, nothing raised", token, accepted.Add(5*time.Second).Format(time.TimeOnly))
	firing := h.sendAt(t, cloud, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token), h.deliveryID(token), accepted)
	say("firing alert for %s, accepted earlier (%s UTC) but arriving after the resolve", token, accepted.Format(time.TimeOnly))
	h.waitStored(t, time.Minute, firing)
	h.settled(t)
	h.staysUnlinked(t, firing)
	for _, r := range h.rows(t, firing) {
		if !r.ReceivedOn.Equal(accepted) {
			t.Errorf("firing alert %s: gateway_received_on %s, want the received_at sent (%s)", r.ID, r.ReceivedOn, accepted)
		}
		if r.IncidentID != nil {
			t.Errorf("firing alert %s linked to %s; a later alert already resolved it, so want nothing raised", r.ID, *r.IncidentID)
		}
		say("stored %s -> nothing raised (IGNORED): a later alert already resolved it", r.ID)
	}
}

func (h *alertE2E) oldOpenIncident(t *testing.T) {
	ctx, token := context.Background(), h.token("s8")
	send := func(resolved bool) e2eRow {
		t.Helper()
		s := h.send(t, e2eCloudSQS, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", resolved, token))
		rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
		if len(rows) != 1 {
			t.Fatalf("rows = %d, want 1", len(rows))
		}
		return rows[0]
	}
	a := send(false)
	say("firing alert %s -> new incident %s", a.ID, h.number(t, str(a.IncidentID)))
	if _, err := h.db.Exec(ctx, `UPDATE work_item SET created_on = now() - interval '11 minutes' WHERE id = $1::uuid`, str(a.IncidentID)); err != nil {
		t.Fatalf("age the incident: %v", err)
	}
	say("aged %s to 11 minutes, past ALERT_PROCESSOR_MAX_INCIDENT_AGE (10 min); it is still open", h.number(t, str(a.IncidentID)))
	r := send(true)
	if str(r.IncidentID) != str(a.IncidentID) {
		t.Errorf("resolve %s linked to %s; want the old open incident %s: a resolve reaches an incident of any age", r.ID, str(r.IncidentID), str(a.IncidentID))
	}
	say("resolve %s -> attached to the old incident %s (a resolve ignores the age cap)", r.ID, h.number(t, str(r.IncidentID)))
	b := send(false)
	if str(b.IncidentID) == str(a.IncidentID) {
		t.Errorf("firing alert %s joined the 11-minute-old incident; want a new one", b.ID)
	}
	say("firing alert %s -> new incident %s (the old one is past the age cap)", b.ID, h.number(t, str(b.IncidentID)))
	h.checkQueuesEmpty(t)
}

func (h *alertE2E) databaseDown(t *testing.T) {
	container := os.Getenv("ALERT_E2E_POSTGRES_CONTAINER")
	if container == "" {
		t.Skip("ALERT_E2E_POSTGRES_CONTAINER not set")
	}
	docker := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments, the local stack's container
			t.Fatalf("docker %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	before := h.deadLettered(t)
	docker("pause", container)
	paused := true
	t.Cleanup(func() {
		if paused {
			_ = exec.Command("docker", "unpause", container).Run() //nolint:gosec // see above
		}
	})
	var sent []e2eSent
	for _, cloud := range h.clouds {
		for i := range 3 {
			tier := e2eTierPriority
			if i == 1 {
				tier = e2eTierStandard
			}
			token := h.token("s11", cloud)
			sent = append(sent, h.send(t, cloud, tier, "prometheus", token, h.sample(t, "prometheus", false, token)))
		}
	}
	say("database paused; sent %d alerts", len(sent))
	time.Sleep(25 * time.Second)
	if n := h.queued(t); n != len(sent) {
		t.Errorf("the queues hold %d of %d messages while the database is down; none may be acknowledged", n, len(sent))
	}
	if n := h.deadLettered(t) - before; n != 0 {
		t.Errorf("%d messages dead-lettered while the database was down, want none", n)
	}
	say("after 25 s: all %d messages still on the queues, none acknowledged or dead-lettered", len(sent))
	docker("unpause", container)
	paused = false
	decided := h.waitLinked(t, 3*time.Minute, sent...)
	incidents := map[string]bool{}
	for _, s := range sent {
		rows := decided[s.deliveryID]
		if len(rows) != 1 {
			t.Errorf("%s: %d rows after the outage, want exactly one", s.token, len(rows))
		}
		for _, r := range rows {
			incidents[str(r.IncidentID)] = true
		}
	}
	if len(incidents) != len(sent) {
		t.Errorf("incidents after the outage = %d, want one per alert (%d)", len(incidents), len(sent))
	}
	say("database back: all %d alerts stored once and decided, %d incidents", len(sent), len(incidents))
	h.checkNothingDeadLettered(t, before)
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
	token := h.token("s7")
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
	say("firing alert %s -> new incident %s", a.ID, h.number(t, str(a.IncidentID)))
	resolve(str(a.IncidentID), 0)
	say("resolved %s just now", h.number(t, str(a.IncidentID)))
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
	say("re-fire %s inside the window (%s) -> new incident %s, parent %s; %s stays resolved", b.ID, h.window,
		h.number(t, str(b.IncidentID)), h.number(t, str(parent)), h.number(t, str(a.IncidentID)))

	resolve(str(a.IncidentID), h.window+30*time.Second)
	resolve(str(b.IncidentID), h.window+30*time.Second)
	c := fire()
	parent, _ = parentOf(str(c.IncidentID))
	if str(c.IncidentID) == str(b.IncidentID) || parent != nil {
		t.Errorf("re-fire after the window: incident %q, parent %q; want a new incident with no link", str(c.IncidentID), str(parent))
	}
	say("both resolved %s ago; re-fire %s after the window -> new incident %s with no link", h.window+30*time.Second, c.ID, h.number(t, str(c.IncidentID)))
	h.checkQueuesEmpty(t)
}

func (h *alertE2E) storm(t *testing.T) {
	ctx := context.Background()
	const fingerprints, perFingerprint, priorities = 40, 10, 40
	var standard, priority []e2eSent
	// burst POSTs requests through the edge 16 at a time, as many sources alerting at once do, all to the SQS gateway.
	burst := func(tier string, tokens []string) []e2eSent {
		t.Helper()
		bodies := make([][]byte, len(tokens))
		for i, tok := range tokens {
			bodies[i] = h.sample(t, "prometheus", false, tok)
		}
		out := make([]e2eSent, len(tokens))
		errs := make([]error, len(tokens))
		var wg sync.WaitGroup
		slots := make(chan struct{}, 16)
		for i := range tokens {
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				a, err := h.postEdge(ctx, e2eCloudSQS, tier, "prometheus", bodies[i])
				switch {
				case err != nil:
					errs[i] = err
				case a.status != http.StatusAccepted || a.outcome != "queued":
					errs[i] = fmt.Errorf("edge answered %d (%s): %s", a.status, a.outcome, a.detail)
				}
				out[i] = e2eSent{cloud: e2eCloudSQS, tier: tier, source: "prometheus", token: tokens[i], body: bodies[i],
					viaEdge: true, edge: a, deliveryID: a.deliveryID}
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("storm alert %s: %v", tokens[i], err)
			}
			h.record(out[i])
		}
		return out
	}
	tokens := make([]string, fingerprints)
	for i := range tokens {
		tokens[i] = h.token("s10std", strconv.Itoa(i))
	}
	for round := range perFingerprint {
		standard = append(standard, burst(e2eTierStandard, tokens)...)
		if round == perFingerprint/2 {
			pri := make([]string, priorities)
			for i := range pri {
				pri[i] = h.token("s10pri")
			}
			priority = append(priority, burst(e2eTierPriority, pri)...)
		}
	}
	all := append(slices.Clone(standard), priority...)
	say("POSTed through the edge %d standard alerts (%d fingerprints x %d) and, halfway, %d priority alerts", len(standard), fingerprints, perFingerprint, len(priority))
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
	distinct := map[string]bool{}
	for _, incidents := range incidentOf {
		for id := range incidents {
			distinct[id] = true
		}
	}
	if len(distinct) != len(incidentOf) {
		t.Errorf("%d incidents for %d fingerprints, want one each: fingerprints must not share an incident", len(distinct), len(incidentOf))
	}
	say("%d incidents for %d fingerprints; the gateway's received_at to incident created, p95: priority %s, standard %s",
		len(distinct), len(incidentOf), p95(priorityWaits).Round(time.Millisecond), p95(standardWaits).Round(time.Millisecond))
	if p := p95(priorityWaits); p > 5*time.Second {
		t.Errorf("priority p95, the gateway's received_at to incident created = %s, want under 5s", p)
	}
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
		token := h.token("s12", src)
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
	say("hybrid: %d alerts stored (raw bodies as sent), no incident or work note written; decisions only logged", len(sent))
}

// noneUnlinked checks every alert this run sent was linked to an incident: none was dropped after its retries.
func (h *alertE2E) noneUnlinked(t *testing.T) {
	var ids []string
	h.mu.Lock()
	for id, token := range h.sent {
		// S5 and S6 leave their alerts unlinked on purpose: nothing is raised for them.
		if !strings.HasPrefix(token, "e2e-s5-") && !strings.HasPrefix(token, "e2e-s6-") {
			ids = append(ids, id)
		}
	}
	h.mu.Unlock()
	var unlinked int
	if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM alert WHERE delivery_id = ANY($1) AND incident_id IS NULL`, ids).Scan(&unlinked); err != nil {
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

// sbPeek counts the messages on a Service Bus queue, or its dead-letter queue, without taking them: page by page (the
// receiver peeks on from the last message it saw), up to 10,000.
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
	n := 0
	for n < 10_000 {
		msgs, err := r.PeekMessages(ctx, 100, nil)
		if err != nil {
			t.Fatalf("peek %s: %v", queue, err)
		}
		n += len(msgs)
		if len(msgs) < 100 {
			break
		}
	}
	return n
}

// gatewayDeliveryID sends one request three times under one gateway delivery id, through the priority and standard queues
// of Service Bus and the priority queue of SQS: it must be stored once, raise one incident, and every delivery must be
// completed.
func (h *alertE2E) gatewayDeliveryID(t *testing.T) {
	token := h.token("s9")
	deliveryID := "e2e:" + token
	body := h.sample(t, "prometheus", false, token)
	deadLettered := h.deadLettered(t)
	// Up to three sends, through every configured cloud and tier, as a gateway retrying one request would.
	var routes [][2]string
	for _, cloud := range h.clouds {
		for _, tier := range []string{e2eTierPriority, e2eTierStandard} {
			if len(routes) < 3 {
				routes = append(routes, [2]string{cloud, tier})
			}
		}
	}
	var first e2eSent
	for i, r := range routes {
		s := h.sendAs(t, r[0], r[1], "prometheus", token, body, deliveryID)
		if i == 0 {
			first = s
		}
		say("sent the same request via %s %s under delivery id %s", r[0], r[1], deliveryID)
	}

	rows := h.waitLinked(t, time.Minute, first)[first.deliveryID]
	if len(rows) != 1 || str(rows[0].IncidentID) == "" {
		t.Fatalf("rows = %+v, want one alert linked to an incident", rows)
	}
	h.checkQueuesEmpty(t)
	// An empty queue is not a completed delivery: a duplicate could have ended in a dead-letter queue instead.
	h.checkNothingDeadLettered(t, deadLettered)
	// Counted by the sample's service (the token), not the delivery id, so a copy stored under another key is counted too.
	var stored, incidents int
	if err := h.db.QueryRow(context.Background(), `SELECT count(*), count(DISTINCT incident_id) FROM alert WHERE service = $1`,
		token).Scan(&stored, &incidents); err != nil {
		t.Fatal(err)
	}
	if stored != 1 || incidents != 1 {
		t.Errorf("%d rows and %d incidents for delivery id %s after %d deliveries, want 1 and 1", stored, incidents, deliveryID, len(routes))
	}
	say("%d deliveries -> %d stored alert (%s), %d incident (%s), nothing dead-lettered", len(routes), stored, rows[0].ID, incidents,
		h.number(t, str(rows[0].IncidentID)))
}

// queued counts the messages left on the alert queues of every configured cloud, taken or not.
func (h *alertE2E) queued(t *testing.T) int {
	t.Helper()
	n := 0
	if h.sqs != nil {
		n += h.sqsMessages(t, h.sqsURL[e2eTierPriority]) + h.sqsMessages(t, h.sqsURL[e2eTierStandard])
	}
	if h.sb != nil {
		n += h.sbPeek(t, h.sbQueue[e2eTierPriority], false) + h.sbPeek(t, h.sbQueue[e2eTierStandard], false)
	}
	return n
}

// checkQueuesEmpty waits until the queues are empty: every message was decided and acknowledged. On the dev target
// other traffic may be on the queues, so there it is not checked.
func (h *alertE2E) checkQueuesEmpty(t *testing.T) {
	t.Helper()
	if h.dev {
		return
	}
	eventually(t, time.Minute, "queues empty", func() (bool, string) {
		n := h.queued(t)
		return n == 0, fmt.Sprintf("%d messages left", n)
	})
	say("queues empty: every message was acknowledged")
}

// deadLettered counts the messages in every dead-letter queue the harness knows.
func (h *alertE2E) deadLettered(t *testing.T) int {
	t.Helper()
	n := 0
	if h.sqs != nil && h.sqsDLQ != "" {
		n += h.sqsMessages(t, h.sqsDLQ)
	}
	if h.sb != nil {
		n += h.sbPeek(t, h.sbQueue[e2eTierPriority], true) + h.sbPeek(t, h.sbQueue[e2eTierStandard], true)
	}
	return n
}

// number is the incident's number (INC...), for the narration.
func (h *alertE2E) number(t *testing.T, incidentID string) string {
	t.Helper()
	if incidentID == "" {
		return "no incident"
	}
	h.mu.Lock()
	n, ok := h.numbers[incidentID]
	h.mu.Unlock()
	if ok {
		return n
	}
	if err := h.db.QueryRow(context.Background(), `SELECT number FROM work_item WHERE id = $1::uuid`, incidentID).Scan(&n); err != nil {
		t.Fatalf("incident number: %v", err)
	}
	h.mu.Lock()
	h.numbers[incidentID] = n
	h.mu.Unlock()
	return n
}

// firstLine is a work note's first line, without its markup, for the narration.
func firstLine(note string) string {
	if i := strings.Index(note, "<br"); i >= 0 {
		note = note[:i]
	}
	if i := strings.Index(note, "</p>"); i >= 0 {
		note = note[:i]
	}
	return strings.TrimSpace(strings.NewReplacer("<p>", "", "<b>", "", "</b>", "").Replace(note))
}

// checkNothingDeadLettered checks no message was dead-lettered since the dead-letter queues held before.
func (h *alertE2E) checkNothingDeadLettered(t *testing.T, before int) {
	t.Helper()
	if n := h.deadLettered(t) - before; n != 0 {
		t.Errorf("%d messages dead-lettered, want none", n)
	}
}

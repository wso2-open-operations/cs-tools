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
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The Alert Edge (the first of the three flow diagrams) lives outside cs-tools: Cloudflare's load balancer in front of
// the gateways (Azure APIM, AWS API Gateway), configured there. e2eEdge is a stand-in for it that follows that diagram,
// so the suite can run the whole flow (edge -> CSM consumer -> alert processor -> incident) locally and in CI:
//
//   - a load balancer over one pool of two gateways: a gateway it cannot reach is retried on the other, and a health
//     check marks a gateway down (and up again) so it is skipped meanwhile;
//   - each gateway takes POST /alerts/{source}/{priority|standard}, puts the body as it came on its cloud's queue for
//     that tier with the properties source, received_at and delivery_id (<gateway>:<request id>), tries the send up to
//     three times and answers 202;
//   - a send that still fails is posted to Chat ("not in CSM", without the alert's body) and answered 202, and if Chat
//     fails too the failure is logged and answered 503.
//
// It is not the real edge and proves nothing about its configuration; the dev target reaches the real one through
// ALERT_E2E_EDGE_URL.

const (
	e2eGatewayAWS  = "aws-apigw"  // sends to SQS
	e2eGatewayAPIM = "azure-apim" // sends to Service Bus
	// e2eEdgeSendAttempts is how many times a gateway tries to put one request on its queue.
	e2eEdgeSendAttempts = 3
	e2eEdgeHealthEvery  = 500 * time.Millisecond
	// e2eGatewayPin is a header only the stand-in load balancer reads: it tries that gateway first, so a scenario can
	// pick the cloud an alert goes through. Without it the load balancer takes turns.
	e2eGatewayPin = "X-E2E-Gateway"
)

var errInjected = errors.New("queue refused the send (injected by the scenario)")

// gatewayFor is the stand-in gateway that sends to cloud.
func gatewayFor(cloud string) string {
	if cloud == e2eCloudServiceBus {
		return e2eGatewayAPIM
	}
	return e2eGatewayAWS
}

// cloudOf is the cloud a delivery id's gateway sends to, or "" for a gateway the harness does not know (the real edge).
func cloudOf(deliveryID string) string {
	switch strings.SplitN(deliveryID, ":", 2)[0] {
	case e2eGatewayAWS:
		return e2eCloudSQS
	case e2eGatewayAPIM:
		return e2eCloudServiceBus
	}
	return ""
}

type e2eEdge struct {
	srv      *httptest.Server
	gateways []*e2eGateway
	chat     *e2eChat
	client   *http.Client
	turn     atomic.Uint32
	// healthMu guards the health check's updates; while healthHeld, it leaves every gateway's status as it is, so a
	// scenario decides when a gateway is marked down.
	healthMu   sync.Mutex
	healthHeld bool
}

type e2eGateway struct {
	name, cloud string
	h           *alertE2E
	chat        *e2eChat
	srv         *httptest.Server
	down        atomic.Bool  // unreachable: connections are dropped and the health check fails
	healthy     atomic.Bool  // the load balancer's view, kept by its health check
	failSends   atomic.Int32 // the next n queue sends fail
	mu          sync.Mutex
	events      []string
	queued      map[string]bool // delivery ids this gateway put on its queue
}

// e2eChat stands in for the Google Chat space the edge falls back to.
type e2eChat struct {
	srv  *httptest.Server
	fail atomic.Bool
	mu   sync.Mutex
	msgs []string
}

func newE2EEdge(t *testing.T, h *alertE2E) *e2eEdge {
	t.Helper()
	e := &e2eEdge{chat: &e2eChat{}, client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}
	e.chat.srv = httptest.NewServer(e.chat)
	t.Cleanup(e.chat.srv.Close)
	for _, cloud := range []string{e2eCloudSQS, e2eCloudServiceBus} {
		g := &e2eGateway{name: gatewayFor(cloud), cloud: cloud, h: h, chat: e.chat}
		g.srv = httptest.NewServer(g)
		g.healthy.Store(true)
		t.Cleanup(g.srv.Close)
		e.gateways = append(e.gateways, g)
	}
	e.srv = httptest.NewServer(e)
	t.Cleanup(e.srv.Close)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		probe := &http.Client{Timeout: 300 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true}}
		tick := time.NewTicker(e2eEdgeHealthEvery)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			for _, g := range e.gateways {
				resp, err := probe.Get(g.srv.URL + "/health")
				ok := err == nil && resp.StatusCode == http.StatusOK
				if resp != nil {
					_ = resp.Body.Close()
				}
				e.healthMu.Lock()
				if !e.healthHeld {
					g.healthy.Store(ok)
				}
				e.healthMu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
	return e
}

// holdHealth stops (or resumes) the health check's updates; once it returns, no update lands until it is resumed.
func (e *e2eEdge) holdHealth(held bool) {
	e.healthMu.Lock()
	defer e.healthMu.Unlock()
	e.healthHeld = held
}

func (e *e2eEdge) gateway(name string) *e2eGateway {
	for _, g := range e.gateways {
		if g.name == name {
			return g
		}
	}
	return nil
}

// ServeHTTP is the load balancer: the pinned (or next) gateway first, then the other; a gateway the health check marked
// down is skipped, and one it cannot reach is retried on the other. X-Edge-Route says what it skipped or retried.
func (e *e2eEdge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	first := int(e.turn.Add(1)) % len(e.gateways)
	for i, g := range e.gateways {
		if g.name == r.Header.Get(e2eGatewayPin) {
			first = i
		}
	}
	var route []string
	for i := range e.gateways {
		g := e.gateways[(first+i)%len(e.gateways)]
		if !g.healthy.Load() {
			route = append(route, g.name+" marked down by the health check, skipped")
			continue
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, g.srv.URL+r.URL.Path, bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		resp, err := e.client.Do(req)
		if err != nil {
			route = append(route, g.name+" unreachable, retried on the other gateway")
			continue
		}
		answer, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.Header().Set("X-Edge-Route", strings.Join(route, "; "))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(answer)
		return
	}
	w.Header().Set("X-Edge-Route", strings.Join(route, "; "))
	http.Error(w, "no gateway reachable", http.StatusServiceUnavailable)
}

func (g *e2eGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.down.Load() {
		// Unreachable: drop the connection without an answer, as a gateway that is down does.
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if r.URL.Path == "/health" {
		w.WriteHeader(http.StatusOK)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if r.Method != http.MethodPost || len(parts) != 3 || parts[0] != "alerts" || (parts[2] != e2eTierPriority && parts[2] != e2eTierStandard) {
		http.Error(w, "want POST /alerts/{source}/{priority|standard}", http.StatusNotFound)
		return
	}
	source, tier := parts[1], parts[2]
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	deliveryID := g.name + ":" + requestID()
	receivedAt := time.Now().UTC()
	attempts := 0
	var sendErr error
	for attempts < e2eEdgeSendAttempts {
		attempts++
		if sendErr = g.send(r.Context(), tier, source, body, deliveryID, receivedAt); sendErr == nil {
			break
		}
		time.Sleep(time.Duration(attempts) * 100 * time.Millisecond)
	}
	w.Header().Set("X-Edge-Gateway", g.name)
	w.Header().Set("X-Delivery-Id", deliveryID)
	w.Header().Set("X-Edge-Attempts", strconv.Itoa(attempts))
	if sendErr == nil {
		w.Header().Set("X-Edge-Outcome", "queued")
		w.WriteHeader(http.StatusAccepted)
		return
	}
	// Not in CSM: on-call hears of it in Chat. The alert's body is not posted or logged.
	msg := fmt.Sprintf("Not in CSM: a %s alert (%s, %s) could not be queued after %d tries", source, tier, deliveryID, attempts)
	if err := g.chat.post(r.Context(), msg); err != nil {
		g.event("failure: " + msg + "; Chat: " + err.Error())
		w.Header().Set("X-Edge-Outcome", "failed")
		http.Error(w, "alert not queued and Chat unavailable", http.StatusServiceUnavailable)
		return
	}
	g.event("posted to Chat: " + msg)
	w.Header().Set("X-Edge-Outcome", "chat")
	w.WriteHeader(http.StatusAccepted)
}

func (g *e2eGateway) send(ctx context.Context, tier, source string, body []byte, deliveryID string, receivedAt time.Time) error {
	for {
		n := g.failSends.Load()
		if n <= 0 {
			break
		}
		if g.failSends.CompareAndSwap(n, n-1) {
			return errInjected
		}
	}
	if _, err := g.h.enqueue(ctx, g.cloud, tier, source, body, deliveryID, receivedAt, deliveryID); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.queued == nil {
		g.queued = map[string]bool{}
	}
	g.queued[deliveryID] = true
	return nil
}

// wasQueued says whether this gateway put deliveryID on its queue.
func (g *e2eGateway) wasQueued(deliveryID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.queued[deliveryID]
}

func (g *e2eGateway) event(e string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.events = append(g.events, e)
}

func (g *e2eGateway) lastEvent() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.events) == 0 {
		return ""
	}
	return g.events[len(g.events)-1]
}

// setDown takes the gateway down (connections dropped, health check failing) or brings it back.
func (g *e2eGateway) setDown(down bool) { g.down.Store(down) }

func (c *e2eChat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if c.fail.Load() {
		http.Error(w, "chat unavailable", http.StatusServiceUnavailable)
		return
	}
	var m struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	c.msgs = append(c.msgs, m.Text)
	c.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (c *e2eChat) post(ctx context.Context, text string) error {
	b, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.srv.URL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("chat answered %d", resp.StatusCode)
	}
	return nil
}

func (c *e2eChat) messages() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.msgs...)
}

func requestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// edgeAnswer is what the edge answered one POST: its status and, from the stand-in, which gateway took it and how.
type edgeAnswer struct {
	status             int
	gateway, outcome   string
	route              string
	attempts           int
	deliveryID, detail string
}

// postEdge POSTs one monitoring source's request to the edge: the stand-in (pinned to cloud's gateway) or, on the dev
// target, the real edge at ALERT_E2E_EDGE_URL. It returns an error only when the edge could not be asked at all.
func (h *alertE2E) postEdge(ctx context.Context, cloud, tier, source string, body []byte) (edgeAnswer, error) {
	target := h.edgeURL
	if h.edge != nil {
		target = h.edge.srv.URL + "/alerts/{source}/{tier}"
	}
	target = strings.NewReplacer("{source}", source, "{tier}", tier).Replace(target)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return edgeAnswer{}, fmt.Errorf("POST to %s: the edge URL does not parse", edgeLabel(target))
	}
	req.Header.Set("Content-Type", "application/json")
	if h.edge != nil && cloud != "" {
		req.Header.Set(e2eGatewayPin, gatewayFor(cloud))
	}
	if name, value, ok := strings.Cut(h.edgeHeader, ":"); ok {
		req.Header.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}
	resp, err := h.edgeClient.Do(req)
	if err != nil {
		// A *url.Error's text carries the whole URL, which may hold a key; only its cause is shown.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return edgeAnswer{}, fmt.Errorf("POST to %s: %v", edgeLabel(target), err)
	}
	defer func() { _ = resp.Body.Close() }()
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	a := edgeAnswer{status: resp.StatusCode, gateway: resp.Header.Get("X-Edge-Gateway"), outcome: resp.Header.Get("X-Edge-Outcome"),
		route: resp.Header.Get("X-Edge-Route"), deliveryID: resp.Header.Get("X-Delivery-Id"), detail: strings.TrimSpace(string(detail))}
	a.attempts, _ = strconv.Atoi(resp.Header.Get("X-Edge-Attempts"))
	return a, nil
}

// post sends one monitoring source's request through the edge and fails the test unless the edge queued it (202).
func (h *alertE2E) post(t *testing.T, cloud, tier, source, token string, body []byte) e2eSent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := h.postEdge(ctx, cloud, tier, source, body)
	if err != nil {
		t.Fatalf("edge: %v", err)
	}
	if a.status != http.StatusAccepted || (a.outcome != "" && a.outcome != "queued") {
		t.Fatalf("edge answered %d (%s) for a %s %s alert: %s", a.status, a.outcome, source, tier, a.detail)
	}
	s := e2eSent{cloud: cloud, tier: tier, source: source, token: token, body: body, viaEdge: true, edge: a, deliveryID: a.deliveryID}
	if s.deliveryID == "" {
		// The real edge does not say which delivery id its gateway gave the request; find it by the alert's service.
		s.deliveryID = h.findDelivery(t, token)
	}
	if c := cloudOf(s.deliveryID); c != "" || h.realEdge() {
		// On the real edge an unknown gateway leaves the cloud unknown rather than the one asked for.
		s.cloud = c
	}
	if s.edge.gateway == "" {
		s.edge.gateway, _, _ = strings.Cut(s.deliveryID, ":")
	}
	h.record(s)
	return s
}

// findDelivery waits for the alert whose service is token and whose delivery id this run has not seen, and returns that
// delivery id: the one the real edge's gateway gave the request just sent.
func (h *alertE2E) findDelivery(t *testing.T, token string) string {
	t.Helper()
	var id string
	eventually(t, time.Minute, "alert from the edge stored", func() (bool, string) {
		h.mu.Lock()
		seen := make([]string, 0, len(h.sent))
		for d := range h.sent {
			seen = append(seen, d)
		}
		h.mu.Unlock()
		err := h.db.QueryRow(context.Background(), `SELECT delivery_id FROM alert WHERE service = $1 AND NOT (delivery_id = ANY($2))
			ORDER BY number LIMIT 1`, token, seen).Scan(&id)
		return err == nil, fmt.Sprintf("no new alert for service %s yet", token)
	})
	return id
}

// edgeHop narrates the edge's part of one alert's way: the gateway that took it, what the load balancer skipped, the
// tries, and the queue it was put on.
func edgeHop(s e2eSent) string {
	if !s.viaEdge {
		return "queue " + s.cloud + " " + s.tier
	}
	hop := "edge " + s.edge.gateway + " 202"
	if s.edge.attempts > 1 {
		hop += fmt.Sprintf(" after %d tries", s.edge.attempts)
	}
	if s.edge.route != "" {
		hop += " (" + s.edge.route + ")"
	}
	return hop + " -> " + cmpOr(s.cloud, "unknown queue") + " " + s.tier
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// gatewayFailover: a gateway that is down. The load balancer retries a request it cannot deliver on the other gateway,
// the health check then marks the gateway down so requests skip it, and once it is back it takes requests again.
func (h *alertE2E) gatewayFailover(t *testing.T) {
	aws := h.edge.gateway(e2eGatewayAWS)
	// The health check is held while the gateway goes down, so the first request finds it still marked up and must be
	// retried on the other gateway; the check is let go only for the second step.
	h.edge.holdHealth(true)
	t.Cleanup(func() { h.edge.holdHealth(false) })
	aws.setDown(true)
	t.Cleanup(func() { aws.setDown(false) })
	say("took %s down (connections dropped, health check failing), health check held", e2eGatewayAWS)

	through := func(step, wantGateway, wantRoute string) {
		t.Helper()
		token := h.token("s13")
		s := h.post(t, e2eCloudSQS, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token))
		if s.edge.gateway != wantGateway {
			t.Errorf("%s: answered by %s, want %s", step, s.edge.gateway, wantGateway)
		}
		if s.edge.route != wantRoute {
			t.Errorf("%s: load balancer route %q, want %q", step, s.edge.route, wantRoute)
		}
		rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
		if len(rows) != 1 {
			t.Fatalf("%s: %d alerts stored, want 1", step, len(rows))
		}
		checkRawBody(t, s, rows)
		say("%s: POST for %s -> %s -> consumer: stored %s -> processor: new incident %s", step, e2eGatewayAWS, edgeHop(s), rows[0].ID,
			h.number(t, str(rows[0].IncidentID)))
	}
	if !aws.healthy.Load() {
		t.Fatalf("%s marked down before the first request, with the health check held", e2eGatewayAWS)
	}
	through("at once", e2eGatewayAPIM, e2eGatewayAWS+" unreachable, retried on the other gateway")
	h.edge.holdHealth(false)
	eventually(t, 10*time.Second, "health check marks the gateway down", func() (bool, string) {
		return !aws.healthy.Load(), e2eGatewayAWS + " still marked up"
	})
	say("health check marked %s down", e2eGatewayAWS)
	through("while marked down", e2eGatewayAPIM, e2eGatewayAWS+" marked down by the health check, skipped")
	aws.setDown(false)
	eventually(t, 10*time.Second, "health check marks the gateway up", func() (bool, string) {
		return aws.healthy.Load(), e2eGatewayAWS + " still marked down"
	})
	say("%s back up; health check marked it up", e2eGatewayAWS)
	through("back up", e2eGatewayAWS, "")
	h.checkQueuesEmpty(t)
}

// gatewayRetry: the queue refuses a gateway's first two sends; the third goes through and the alert arrives once.
func (h *alertE2E) gatewayRetry(t *testing.T) {
	chatBefore := len(h.edge.chat.messages())
	h.edge.gateway(e2eGatewayAWS).failSends.Store(2)
	token := h.token("s14")
	s := h.post(t, e2eCloudSQS, e2eTierPriority, "prometheus", token, h.sample(t, "prometheus", false, token))
	if s.edge.attempts != 3 {
		t.Errorf("gateway tries = %d, want 3 (two refused, the third queued)", s.edge.attempts)
	}
	rows := h.waitLinked(t, time.Minute, s)[s.deliveryID]
	if len(rows) != 1 {
		t.Fatalf("%d alerts stored, want exactly 1", len(rows))
	}
	if n := len(h.edge.chat.messages()) - chatBefore; n != 0 {
		t.Errorf("%d Chat posts, want none: the alert was queued", n)
	}
	say("queue refused %s's first two sends -> %s -> consumer: stored %s once -> processor: new incident %s; nothing posted to Chat",
		e2eGatewayAWS, edgeHop(s), rows[0].ID, h.number(t, str(rows[0].IncidentID)))
	h.checkQueuesEmpty(t)
}

// chatFallback: the queue refuses every try. The gateway posts "not in CSM" to Chat without the alert's body and answers
// 202; nothing reaches CSM. With Chat down too, the failure is logged and the edge answers 503.
func (h *alertE2E) chatFallback(t *testing.T) {
	g := h.edge.gateway(e2eGatewayAWS)
	ask := func(token string) (edgeAnswer, []byte) {
		t.Helper()
		g.failSends.Store(e2eEdgeSendAttempts)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		body := h.sample(t, "prometheus", false, token)
		a, err := h.postEdge(ctx, e2eCloudSQS, e2eTierPriority, "prometheus", body)
		if err != nil {
			t.Fatalf("edge: %v", err)
		}
		return a, body
	}
	nothingStored := func(token, deliveryID string) {
		t.Helper()
		// First at the queue boundary: the gateway never put it on a queue, so no slow consumer can store it later.
		if g.wasQueued(deliveryID) {
			t.Errorf("%s was put on the queue; want it never queued", deliveryID)
		}
		time.Sleep(3 * time.Second)
		var n int
		if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM alert WHERE service = $1 OR delivery_id = $2`, token, deliveryID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d alerts stored for %s, want none: the edge never queued it", n, deliveryID)
		}
	}

	before := len(h.edge.chat.messages())
	token := h.token("s15")
	a, body := ask(token)
	if a.status != http.StatusAccepted || a.outcome != "chat" || a.attempts != e2eEdgeSendAttempts {
		t.Errorf("edge answered %d (%s) after %d tries; want 202 (chat) after %d", a.status, a.outcome, a.attempts, e2eEdgeSendAttempts)
	}
	msgs := h.edge.chat.messages()[before:]
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Not in CSM") || !strings.Contains(msgs[0], a.deliveryID) {
		t.Errorf("Chat got %q; want one \"Not in CSM\" post naming %s", msgs, a.deliveryID)
	}
	// Without the body: neither the body itself nor its service (the token, found only in the body) is in the post.
	for _, m := range msgs {
		if strings.Contains(m, string(body)) || strings.Contains(m, token) {
			t.Errorf("Chat post %q carries the alert's body", m)
		}
	}
	nothingStored(token, a.deliveryID)
	say("queue refused all %d of %s's tries -> Chat: %q -> edge answered 202; nothing stored in CSM", a.attempts, e2eGatewayAWS, firstOf(msgs))

	h.edge.chat.fail.Store(true)
	t.Cleanup(func() { h.edge.chat.fail.Store(false) })
	before = len(h.edge.chat.messages())
	token = h.token("s15")
	a, _ = ask(token)
	if a.status != http.StatusServiceUnavailable || a.outcome != "failed" {
		t.Errorf("with Chat down the edge answered %d (%s); want 503 (failed)", a.status, a.outcome)
	}
	if n := len(h.edge.chat.messages()) - before; n != 0 {
		t.Errorf("%d Chat posts recorded while Chat was down", n)
	}
	if ev := g.lastEvent(); !strings.HasPrefix(ev, "failure: ") || !strings.Contains(ev, a.deliveryID) {
		t.Errorf("gateway's last event = %q; want the failure logged for %s", ev, a.deliveryID)
	}
	nothingStored(token, a.deliveryID)
	h.edge.chat.fail.Store(false)
	say("queue and Chat both down -> failure event logged (%s) -> edge answered 503, so the source sends again; nothing stored", a.deliveryID)
	h.checkQueuesEmpty(t)
}

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// edgeSettings reads the edge's settings: the stand-in locally, and on the dev target the real edge when
// ALERT_E2E_EDGE_URL is set (else alerts go straight to the dev queues).
func (h *alertE2E) edgeSettings(t *testing.T) {
	t.Helper()
	h.edgeClient = &http.Client{Timeout: 30 * time.Second}
	if !h.dev {
		h.edge = newE2EEdge(t, h)
		return
	}
	h.edgeURL = os.Getenv("ALERT_E2E_EDGE_URL")
	h.edgeHeader = os.Getenv("ALERT_E2E_EDGE_HEADER")
	if h.edgeURL != "" && !strings.Contains(h.edgeURL, "{source}") {
		t.Fatalf("ALERT_E2E_EDGE_URL (%s) has no {source}: want the monitoring sources' URL with {source} (and {tier}, if the tier is in the URL)",
			edgeLabel(h.edgeURL))
	}
}

// realEdge says the alerts go through the real edge, whose load balancer picks the gateway (and so the cloud).
func (h *alertE2E) realEdge() bool { return h.edge == nil && h.edgeURL != "" }

// edgeLabel is the edge URL as it may be shown: scheme, host and path, without a user, password or query, which may
// hold a key.
func edgeLabel(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "the edge URL (not shown)"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// edgeDescription is the banner's line for the edge in use.
func (h *alertE2E) edgeDescription() string {
	switch {
	case h.edge != nil:
		return "edge stand-in (load balancer, " + e2eGatewayAWS + " -> SQS, " + e2eGatewayAPIM + " -> Service Bus, Chat fallback)"
	case h.edgeURL != "":
		return "the real edge at " + edgeLabel(h.edgeURL)
	}
	return "no edge (ALERT_E2E_EDGE_URL not set): alerts go straight to the queues"
}

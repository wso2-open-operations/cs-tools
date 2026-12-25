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

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/aichatagent"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// These tests cover the rule that a conversation id taken from the request is
// checked against the project of the request, with the caller's own access,
// before the AI chat agent is called for it.

const otherProjectID = "44444444-4444-4444-4444-444444444444"

func summaryRequest(projectID string) *http.Request {
	req := authed(httptest.NewRequest(http.MethodGet,
		"/projects/"+projectID+"/conversations/"+testConversationID+"/summary", nil))
	req.SetPathValue("id", projectID)
	req.SetPathValue("conversationId", testConversationID)
	return req
}

func sendMessageRequest(projectID string) *http.Request {
	req := authed(httptest.NewRequest(http.MethodPost,
		"/projects/"+projectID+"/conversations/"+testConversationID+"/messages",
		strings.NewReader(`{"message":"hi"}`)))
	req.SetPathValue("projectId", projectID)
	req.SetPathValue("conversationId", testConversationID)
	return req
}

// outOfScopeConversations are the two ways a conversation is outside the
// request's project: it sits under another project, or the caller cannot read
// it at all.
func outOfScopeConversations() map[string]*convEntity {
	return map[string]*convEntity{
		"conversation of another project":    {conversationProjectID: otherProjectID},
		"conversation the caller cannot see": {conversationErr: &apierror.Error{StatusCode: http.StatusNotFound}},
	}
}

func TestGetConversationSummary_RefusesAConversationOutsideTheProject(t *testing.T) {
	for name, ent := range outOfScopeConversations() {
		t.Run(name, func(t *testing.T) {
			ai := &chatSpy{summary: aichatagent.ConversationSummaryResponse{
				ConversationID: testConversationID, MessagesExchanged: 7,
			}}
			h := NewAIChatHandler(ai, ent)

			rec := httptest.NewRecorder()
			h.GetConversationSummary(rec, summaryRequest(testProjectID))

			if ai.summaryCalls != 0 {
				t.Errorf("agent summary calls = %d, want 0", ai.summaryCalls)
			}
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
			}
			if body := rec.Body.String(); strings.Contains(body, "messagesExchanged") {
				t.Errorf("response carries the summary: %s", body)
			}
		})
	}
}

func TestGetConversationSummary_ReturnsTheSummaryForAConversationOfTheProject(t *testing.T) {
	ai := &chatSpy{summary: aichatagent.ConversationSummaryResponse{
		ConversationID: testConversationID, MessagesExchanged: 7,
	}}
	h := NewAIChatHandler(ai, &convEntity{})

	rec := httptest.NewRecorder()
	h.GetConversationSummary(rec, summaryRequest(testProjectID))

	if rec.Code != http.StatusOK || ai.summaryCalls != 1 {
		t.Fatalf("status = %d, agent summary calls = %d, want %d and 1", rec.Code, ai.summaryCalls, http.StatusOK)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"messagesExchanged":7`) {
		t.Errorf("response = %s, want the summary", body)
	}
}

func TestSendConversationMessage_RefusesAConversationOutsideTheProject(t *testing.T) {
	for name, ent := range outOfScopeConversations() {
		t.Run(name, func(t *testing.T) {
			ai := &chatSpy{}
			h := NewAIChatHandler(ai, ent)

			rec := httptest.NewRecorder()
			h.SendConversationMessage(rec, sendMessageRequest(testProjectID))

			if ai.chatCalls != 0 {
				t.Errorf("agent chat calls = %d, want 0", ai.chatCalls)
			}
			if ent.commentCalls != 0 {
				t.Errorf("comments created = %d, want 0", ent.commentCalls)
			}
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
			}
		})
	}
}

// dialChat opens a chat connection scoped to testProjectID.
func dialChat(t *testing.T, e *stubEntity, ai *stubStreamer) *websocket.Conn {
	t.Helper()
	e.project = entity.ProjectDetailsView{ID: testProjectID, Account: entity.ProjectAccountRef{ID: testAccountID}}
	h := NewWebSocketHandler(ai, e, &stubValidator{accept: "good-token"}, nil)
	s := httptest.NewServer(http.HandlerFunc(h.HandleWebSocket))
	t.Cleanup(s.Close)

	dialer := websocket.Dialer{Subprotocols: []string{"cs-customer-portal", "good-token"}}
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(s.URL, "http")+"/ws?sessionId="+testProjectID, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func writeChatJSON(t *testing.T, conn *websocket.Conn, v map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write message failed: %v", err)
	}
}

func readChatEvent(t *testing.T, conn *websocket.Conn) wsEvent {
	t.Helper()
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read message failed: %v", err)
	}
	var evt wsEvent
	if err := json.Unmarshal(data, &evt); err != nil {
		t.Fatalf("unmarshal event failed: %v", err)
	}
	return evt
}

// pingPong returns once the handler has finished every earlier frame: the read
// loop is sequential, so the pong cannot be written before then.
func pingPong(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	writeChatJSON(t, conn, map[string]any{"type": "ping"})
	for readChatEvent(t, conn).Type != "pong" {
	}
}

func outOfScopeChatEntities() map[string]*stubEntity {
	return map[string]*stubEntity{
		"conversation of another project": {conversation: entity.ConversationDetails{
			ID: testConversationID, Project: &entity.EntityRef{ID: otherProjectID},
		}},
		"conversation the caller cannot see": {conversationErr: &apierror.Error{StatusCode: http.StatusNotFound}},
	}
}

func TestHandleWebSocket_RefusesAConversationOutsideTheProject(t *testing.T) {
	for name, e := range outOfScopeChatEntities() {
		t.Run(name, func(t *testing.T) {
			ai := &stubStreamer{}
			conn := dialChat(t, e, ai)

			writeChatJSON(t, conn, map[string]any{
				"type": "user_message", "conversationId": testConversationID, "message": "hi",
			})
			if evt := readChatEvent(t, conn); evt.Type != "error" {
				t.Errorf("event type = %q, want error", evt.Type)
			}
			// A refused id must not become the connection's conversation either.
			writeChatJSON(t, conn, map[string]any{"type": "feedback", "rating": "up"})
			pingPong(t, conn)

			if got := ai.getCalls(); got != 0 {
				t.Errorf("agent stream calls = %d, want 0", got)
			}
			if got := ai.getSideCalls(); got != 0 {
				t.Errorf("agent side-channel calls = %d, want 0", got)
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			if len(e.commentsCreated) != 0 {
				t.Errorf("comments created = %d, want 0", len(e.commentsCreated))
			}
		})
	}
}

func TestHandleWebSocket_SideChannelRefusesAConversationOutsideTheProject(t *testing.T) {
	for name, e := range outOfScopeChatEntities() {
		t.Run(name, func(t *testing.T) {
			ai := &stubStreamer{}
			conn := dialChat(t, e, ai)

			writeChatJSON(t, conn, map[string]any{
				"type": "feedback", "conversationId": testConversationID, "rating": "up",
			})
			pingPong(t, conn)

			if got := ai.getSideCalls(); got != 0 {
				t.Errorf("agent side-channel calls = %d, want 0", got)
			}
		})
	}
}

func TestHandleWebSocket_ContinuesAConversationOfTheProject(t *testing.T) {
	e := &stubEntity{conversation: entity.ConversationDetails{
		ID: testConversationID, Project: &entity.EntityRef{ID: testProjectID},
	}}
	ai := &stubStreamer{}
	conn := dialChat(t, e, ai)

	writeChatJSON(t, conn, map[string]any{
		"type": "user_message", "conversationId": testConversationID, "message": "hi",
	})
	for readChatEvent(t, conn).Type != "final" {
	}
	writeChatJSON(t, conn, map[string]any{
		"type": "feedback", "conversationId": testConversationID, "rating": "up",
	})
	pingPong(t, conn)

	if got, want := ai.getLastSessionID(), testProjectID+":"+testConversationID; got != want {
		t.Errorf("agent session = %q, want %q", got, want)
	}
	if got := ai.getSideCalls(); got != 1 {
		t.Errorf("agent side-channel calls = %d, want 1", got)
	}
}

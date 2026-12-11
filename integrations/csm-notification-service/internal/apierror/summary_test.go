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

package apierror

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestStatusSummary_NeverCarriesTheResponseBody(t *testing.T) {
	if got := StatusSummary(fmt.Errorf("post: %w",
		&Error{StatusCode: 400, Body: `{"card":"Customer Title"}`})); got != "upstream returned 400" {
		t.Errorf("StatusSummary = %q, want the status code only", got)
	}
	if got := StatusSummary(errors.New("dial tcp: timeout")); strings.Contains(got, "dial") {
		t.Errorf("StatusSummary = %q, want the error type only", got)
	}
}

// A timeout or cancellation says so, so on-call can tell a slow Chat from
// anything else; any other failure names only its type.
func TestStatusSummary_NamesTimeoutsAndCancellations(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("post: %w", context.DeadlineExceeded), "timeout"},
		{&url.Error{Op: "Post", URL: "https://chat.example", Err: timeoutErr{}}, "timeout"},
		{fmt.Errorf("post: %w", context.Canceled), "canceled"},
		{errors.New("connection reset"), "request failed (*errors.errorString)"},
	}
	for _, tt := range tests {
		if got := StatusSummary(tt.err); got != tt.want {
			t.Errorf("StatusSummary(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

// A network failure names its step in fixed words, never the error's own
// text (which can carry a webhook URL), as the Chat client returns it: the
// url.Error stripped and the rest wrapped.
func TestStatusSummary_NamesTheNetworkStep(t *testing.T) {
	wrap := func(e error) error { return fmt.Errorf("notifications: post google chat message: %w", e) }
	secret := "https://chat.example/v1/spaces/X/messages?key=k&token=secret"
	tests := []struct {
		err  error
		want string
	}{
		{wrap(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: secret}}),
			"network error: DNS lookup failed"},
		{wrap(&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}),
			"network error: connection refused"},
		{wrap(&net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}),
			"network error: connection reset"},
		{wrap(&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}),
			"network error: network unreachable"},
		{wrap(io.ErrUnexpectedEOF), "network error: connection closed"},
		{wrap(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}),
			"network error: TLS handshake failed"},
		{wrap(&net.OpError{Op: "write", Net: "tcp", Err: errors.New(secret)}), "network error: write failed"},
	}
	for _, tt := range tests {
		got := StatusSummary(tt.err)
		if got != tt.want {
			t.Errorf("StatusSummary(%v) = %q, want %q", tt.err, got, tt.want)
		}
		if strings.Contains(got, "secret") || strings.Contains(got, "chat.example") {
			t.Errorf("StatusSummary leaked the URL: %q", got)
		}
	}
}

// A real refused connection, as the Chat client meets it, reads as refused.
func TestStatusSummary_RealRefusedConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("cannot open a local port:", err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens there now
	_, err = http.Post("http://"+addr+"/v1/spaces/X/messages", "application/json", nil)
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = fmt.Errorf("notifications: post google chat message: %w", urlErr.Err)
	}
	if got := StatusSummary(err); got != "network error: connection refused" {
		t.Errorf("StatusSummary(%v) = %q, want connection refused", err, got)
	}
}

// timeoutErr is a net.Error that timed out, as a client timeout is.
type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestPermanent(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{&Error{StatusCode: 400}, true},
		{&Error{StatusCode: 403}, true},
		{&Error{StatusCode: 404}, true},
		{&Error{StatusCode: 408}, false},
		{&Error{StatusCode: 429}, false},
		{&Error{StatusCode: 500}, false},
		{&Error{StatusCode: 503}, false},
		{errors.New("connection reset"), false},
		{fmt.Errorf("wrapped: %w", &Error{StatusCode: 404}), true},
	}
	for _, tt := range tests {
		if got := Permanent(tt.err); got != tt.want {
			t.Errorf("Permanent(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}

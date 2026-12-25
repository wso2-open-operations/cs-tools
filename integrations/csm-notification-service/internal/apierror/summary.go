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
	"syscall"
)

// StatusSummary describes err in fixed words, never its own text: the status
// code, a timeout, a cancellation, which network step failed (DNS lookup,
// connection refused or reset, TLS), or the error's type for anything else.
// A Google Chat error body can quote the card's text, and a network error's
// text can carry a webhook URL, so a failed Chat post is logged with this,
// never with err.
func StatusSummary(err error) string {
	var (
		apiErr  *Error
		netErr  net.Error
		dnsErr  *net.DNSError
		certErr *tls.CertificateVerificationError
		recErr  tls.RecordHeaderError
		opErr   *net.OpError
	)
	switch {
	case errors.As(err, &apiErr):
		return fmt.Sprintf("upstream returned %d", apiErr.StatusCode)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.As(err, &dnsErr):
		return "network error: DNS lookup failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "network error: connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "network error: connection reset"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "network error: network unreachable"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "network error: connection closed"
	case errors.As(err, &certErr), errors.As(err, &recErr):
		return "network error: TLS handshake failed"
	case errors.As(err, &opErr):
		return "network error: " + opErr.Op + " failed"
	default:
		return fmt.Sprintf("request failed (%T)", err)
	}
}

// Permanent reports whether err is an upstream 4xx that a retry cannot fix,
// such as a deleted Chat space (404) or a revoked webhook (403). A timeout
// (408), a rate limit (429), a 5xx and any error without a status are worth
// retrying.
func Permanent(err error) bool {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return false
	}
	c := apiErr.StatusCode
	return c >= 400 && c < 500 && c != http.StatusRequestTimeout && c != http.StatusTooManyRequests
}

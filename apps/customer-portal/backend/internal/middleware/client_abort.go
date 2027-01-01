// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package middleware

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sync/atomic"
)

// StatusClientClosedRequest is the status recorded when the client went away
// before the response was written. net/http has no constant for it.
const StatusClientClosedRequest = 499

type inboundContextKey struct{}

// inboundRequest is what is remembered about a request as it arrived.
type inboundRequest struct {
	ctx context.Context
	// readDeadlineHit is set when reading the body ran into this server's own
	// read deadline. net/http cancels the request context for that too, so the
	// context alone cannot tell it from a client that went away.
	readDeadlineHit atomic.Bool
}

type deadlineBody struct {
	io.ReadCloser
	inbound *inboundRequest
}

func (b deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		b.inbound.readDeadlineHit.Store(true)
	}
	return n, err
}

// trackInbound returns a copy of r that remembers its own context, so a
// cancellation by the client can be told apart from one this service caused.
func trackInbound(r *http.Request) *http.Request {
	inbound := &inboundRequest{ctx: r.Context()}
	r = r.WithContext(context.WithValue(r.Context(), inboundContextKey{}, inbound))
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = deadlineBody{ReadCloser: r.Body, inbound: inbound}
	}
	return r
}

// clientAborted reports whether ctx was cancelled because the client cancelled
// the request. It is false for a deadline (including the server's deadline for
// reading the body), for a context this service cancelled while the client was
// still there, and for work detached from the request with
// context.WithoutCancel: a failure in any of those is still a server failure.
func clientAborted(ctx context.Context) bool {
	inbound, ok := ctx.Value(inboundContextKey{}).(*inboundRequest)
	return ok && ctx.Err() == context.Canceled && inbound.ctx.Err() == context.Canceled &&
		!inbound.readDeadlineHit.Load()
}

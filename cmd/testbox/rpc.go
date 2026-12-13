package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// dialTimeout bounds one WebSocket handshake. The box is on
// this machine, so a handshake that has not finished by then is not going to.
const dialTimeout = 10 * time.Second

// rpcConn is one JSON-RPC 2.0 over WebSocket connection. Both ends this
// package talks to speak it: the installer on :8080/ws and middleware on
// /api/current.
type rpcConn struct {
	ws   *websocket.Conn
	next int64
	// notify receives calls the server makes on us (installer progress,
	// middleware collection updates). Nil discards them.
	notify func(method string, params json.RawMessage)
}

// rpcError is a JSON-RPC error object. Its presence in an error chain is how
// callers tell "the server answered no" from "the connection broke".
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *rpcError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("jsonrpc error %d", e.Code)
	}
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// rpcFrame is any frame either server sends: a reply to one of our calls, or
// a call of its own, which carries a method.
type rpcFrame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// selfSignedClient returns an HTTP client that accepts any certificate.
//
// A freshly installed TrueNAS serves a certificate it generated for itself a
// minute earlier, so there is nothing to check it against. That is acceptable
// here because every connection goes to a throwaway VM on loopback, see the
// endpoints in main.go.
func selfSignedClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		// nosemgrep: problem-based-packs.insecure-transport.go-stdlib.bypass-tls-verification.bypass-tls-verification -- a self-generated certificate on loopback, see comment above
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, //nolint:gosec // a self-generated certificate on loopback, see comment above
	}}
}

// dial opens a connection. hc may be nil for a plaintext (non-TLS) endpoint.
func dial(ctx context.Context, endpoint string, hc *http.Client) (*rpcConn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	ws, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: hc}) //nolint:bodyclose // the library owns the body; its docs say never to close it
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", endpoint, err)
	}
	// pool.query and disk listings exceed the library's 32KiB default.
	ws.SetReadLimit(32 << 20)
	return &rpcConn{ws: ws}, nil
}

// close drops the connection. The error is discarded on purpose: every caller
// is finished with the stream, and a failed close of a finished stream
// changes nothing it could act on.
func (c *rpcConn) close() { _ = c.ws.CloseNow() }

// call sends one request and reads frames until its reply arrives, decoding
// the result into out when out is non-nil. ctx bounds the whole exchange.
//
// A frame carrying a method is the server calling us, not answering, and goes
// to notify. Matching on the absence of a method rather than on the id alone
// matters for the installer, whose progress reports can carry an id of their
// own.
func (c *rpcConn) call(ctx context.Context, method string, out any, params ...any) error {
	c.next++
	want := strconv.FormatInt(c.next, 10)

	if params == nil {
		// Both servers want an array. Middleware rejects a null outright.
		params = []any{}
	}
	req := map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params}
	if err := wsjson.Write(ctx, c.ws, req); err != nil {
		return fmt.Errorf("%s: write: %w", method, err)
	}

	for {
		var f rpcFrame
		if err := wsjson.Read(ctx, c.ws, &f); err != nil {
			return fmt.Errorf("%s: read: %w", method, err)
		}
		if f.Method != "" {
			if c.notify != nil {
				c.notify(f.Method, f.Params)
			}
			continue
		}
		if string(f.ID) != want {
			continue
		}
		if f.Error != nil {
			return fmt.Errorf("%s: %w", method, f.Error)
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(f.Result, out); err != nil {
			return fmt.Errorf("%s: decoding result: %w", method, err)
		}
		return nil
	}
}

// sleep waits for d or until ctx ends, whichever comes first.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

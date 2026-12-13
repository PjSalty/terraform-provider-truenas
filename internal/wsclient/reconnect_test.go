package wsclient

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReconnectIfNeeded_alreadyHealthy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ts := NewTestServer(t, func(ctx context.Context, method string, params []interface{}) (interface{}, *RPCError) {
		return "ok", nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Conn is alive after NewClient; reconnectIfNeeded should see
	// healthy and return nil without redialing.
	if err := c.reconnectIfNeeded(ctx); err != nil {
		t.Errorf("expected nil for healthy conn, got %v", err)
	}
}

func TestReconnectIfNeeded_clientClosed(t *testing.T) {
	c := &Client{
		closed:  make(chan struct{}),
		pending: make(map[uint64]chan *rpcResponse),
	}
	close(c.closed)
	err := c.reconnectIfNeeded(context.Background())
	if !errors.Is(err, ErrShuttingDown) {
		t.Errorf("expected ErrShuttingDown, got %v", err)
	}
}

func TestReconnectIfNeeded_redialSuccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ts := NewTestServer(t, func(ctx context.Context, method string, params []interface{}) (interface{}, *RPCError) {
		return "ok", nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Force-drop the conn to simulate a transport failure.
	c.connMu.Lock()
	if c.conn != nil {
		// Mimic what a dropped conn would look like to recvLoop's
		// post-Read isClosing check, then nil out conn so reconnect
		// observes the unhealthy state.
		c.conn = nil
	}
	c.connMu.Unlock()

	if err := c.reconnectIfNeeded(ctx); err != nil {
		t.Errorf("expected redial to succeed, got %v", err)
	}

	c.connMu.Lock()
	healthy := c.conn != nil
	c.connMu.Unlock()
	if !healthy {
		t.Error("conn should be healthy after reconnect")
	}
}

func TestReconnectIfNeeded_dialFailure(t *testing.T) {
	// Client points at a URL that will never accept connections.
	c := &Client{
		baseURL:        "http://127.0.0.1:1",
		apiKey:         "k",
		closed:         make(chan struct{}),
		pending:        make(map[uint64]chan *rpcResponse),
		dialTimeout:    100 * time.Millisecond,
		requestTimeout: time.Second,
		RetryPolicy:    RetryPolicy{MaxAttempts: 2, BaseDelay: 10 * time.Millisecond, MaxDelay: 50 * time.Millisecond},
	}
	c.lifetime, c.lifetimeCancel = context.WithCancel(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := c.reconnectIfNeeded(ctx)
	if err == nil {
		t.Fatal("expected redial failure, got nil")
	}
	// Either the deadline or a wrapped dial error is acceptable -
	// both prove the redial loop ran out without success.
}

func TestReconnectIfNeeded_ctxCanceled(t *testing.T) {
	c := &Client{
		baseURL:        "http://127.0.0.1:1",
		apiKey:         "k",
		closed:         make(chan struct{}),
		pending:        make(map[uint64]chan *rpcResponse),
		dialTimeout:    10 * time.Second,
		requestTimeout: time.Second,
		RetryPolicy:    RetryPolicy{MaxAttempts: 5, BaseDelay: 50 * time.Millisecond, MaxDelay: 200 * time.Millisecond},
	}
	c.lifetime, c.lifetimeCancel = context.WithCancel(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	err := c.reconnectIfNeeded(ctx)
	if err == nil {
		t.Fatal("expected ctx-canceled error, got nil")
	}
}

// TestReconnectIfNeeded_deadlineExceeded covers the time.Now().After
// (deadline) branch. dialTimeout = 50ms gives each dial enough time
// to return "connection refused" without surfacing as a deadline
// error; cumulative elapsed across 2-3 iterations crosses the 50ms
// deadline and exits via the deadline-after check.
func TestReconnectIfNeeded_deadlineExceeded(t *testing.T) {
	c := &Client{
		baseURL:        "http://127.0.0.1:1",
		closed:         make(chan struct{}),
		pending:        make(map[uint64]chan *rpcResponse),
		dialTimeout:    50 * time.Millisecond,
		requestTimeout: time.Second,
		// Short backoff so we cycle several times before the deadline.
		RetryPolicy: RetryPolicy{MaxAttempts: 10, BaseDelay: 5 * time.Millisecond, MaxDelay: 15 * time.Millisecond},
	}
	c.lifetime, c.lifetimeCancel = context.WithCancel(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := c.reconnectIfNeeded(ctx)
	if err == nil {
		t.Fatal("expected reconnect failure, got nil")
	}
	// Deadline-exceeded surfaces as ErrConnectionLost. ctx.DeadlineExceeded
	// is acceptable if the dial returns it (subsequent dials wrap into
	// the same error path either way).
	if !errors.Is(err, ErrConnectionLost) && !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected ErrConnectionLost or DeadlineExceeded, got %v", err)
	}
}

// TestReconnectIfNeeded_authFailure covers the dialErr = authErr path:
// dial succeeds against a live server but the server returns false to
// auth.login_with_api_key.
func TestReconnectIfNeeded_authFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ts := NewTestServerWithOptions(t, func(ctx context.Context, method string, params []interface{}) (interface{}, *RPCError) {
		if method == "auth.login_with_api_key" {
			return false, nil
		}
		return nil, nil
	}, TestServerOptions{SkipAuth: true})

	// Build a Client that already considers itself unhealthy, then
	// point its baseURL at the auth-rejecting test server. reconnect
	// will redial successfully but then fail at the auth step.
	c := &Client{
		baseURL:        ts.URL(),
		apiKey:         "k",
		closed:         make(chan struct{}),
		pending:        make(map[uint64]chan *rpcResponse),
		dialTimeout:    1 * time.Second,
		requestTimeout: time.Second,
		RetryPolicy:    RetryPolicy{MaxAttempts: 1, BaseDelay: 10 * time.Millisecond, MaxDelay: 50 * time.Millisecond},
	}
	c.lifetime, c.lifetimeCancel = context.WithCancel(context.Background())

	err := c.reconnectIfNeeded(ctx)
	if !errors.Is(err, ErrConnectionLost) || !strings.Contains(err.Error(), "invalid API key") {
		t.Errorf("err = %v, want ErrConnectionLost with the reason", err)
	}
	// A conn without a login must not pass for a healthy one.
	waitForDrop(t, c)
}

// TestCall_reconnectsIdleConnection: TrueNAS 25.10 closes a connection after 60
// quiet seconds. The next call must work, also one that is never retried, and
// must run once.
func TestCall_reconnectsIdleConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	created := atomic.Int64{}
	ts := NewTestServer(t, func(context.Context, string, []interface{}) (interface{}, *RPCError) {
		return created.Add(1), nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ts.CloseConnection()
	waitForDrop(t, c)

	if _, err := c.Call(ctx, "pool.dataset.create", nil, CallOptions{}); err != nil {
		t.Errorf("a create on a connection that was closed while idle: %v", err)
	}
	if n := created.Load(); n != 1 {
		t.Errorf("the create ran %d times, want 1", n)
	}
}

// TestCall_waitsForLogin: while one caller reconnects, the others must not send
// anything on the new conn before its login is done.
func TestCall_waitsForLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var c *Client
	logins, early := atomic.Int64{}, atomic.Int64{}
	second := make(chan error, 1)
	create := func() error {
		_, err := c.Call(ctx, "pool.dataset.create", nil, CallOptions{})
		return err
	}
	ts := NewTestServerWithOptions(t, func(_ context.Context, method string, _ []interface{}) (interface{}, *RPCError) {
		if method == "auth.login_with_api_key" && logins.Add(1) == 2 {
			go func() { second <- create() }()
			time.Sleep(100 * time.Millisecond)
			c.pendingMu.Lock()
			early.Store(int64(len(c.pending)) - 1) // 1 is the login
			c.pendingMu.Unlock()
		}
		return true, nil
	}, TestServerOptions{SkipAuth: true})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ts.CloseConnection()
	waitForDrop(t, c)

	if err := create(); err != nil {
		t.Errorf("first call: %v", err)
	}
	if err := <-second; err != nil {
		t.Errorf("second call: %v", err)
	}
	if n := early.Load(); n != 0 {
		t.Errorf("%d calls were sent before the login was done", n)
	}
	if n := logins.Load(); n != 2 {
		t.Errorf("%d logins, want 2: one at the start and one for both calls", n)
	}
}

// TestRecvLoop_replacedConn: the end of a conn that was already replaced is no
// reason to fail the calls on its successor.
func TestRecvLoop_replacedConn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	started, release := make(chan struct{}), make(chan struct{})
	ts := NewTestServer(t, func(context.Context, string, []interface{}) (interface{}, *RPCError) {
		close(started)
		<-release
		return "ok", nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old := c.conn
	ended := make(chan struct{})
	if err := c.dial(ctx, "ws"+strings.TrimPrefix(ts.URL(), "http")+"/api/current"); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(ended)
		<-started
		_ = old.CloseNow()
		c.recvLoop(ctx, old) // returns at once, as the loop dial started does
		close(release)
	}()

	if _, err := c.Call(ctx, "pool.dataset.create", nil, CallOptions{}); err != nil {
		t.Errorf("a call on the new conn: %v", err)
	}
	<-ended
}

// TestReconnectIfNeeded_dialDeadlineExceeded covers the ctx-error
// early-return inside the reconnect loop. Server accepts TCP but
// blocks the upgrade so dialCtx times out → DeadlineExceeded.
func TestReconnectIfNeeded_dialDeadlineExceeded(t *testing.T) {
	srv := newRawHTTPTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Accept the upgrade slowly so dialCtx times out first.
		<-r.Context().Done()
	}))

	c := &Client{
		baseURL:        srv.URL,
		closed:         make(chan struct{}),
		pending:        make(map[uint64]chan *rpcResponse),
		dialTimeout:    20 * time.Millisecond,
		requestTimeout: time.Second,
		RetryPolicy:    RetryPolicy{MaxAttempts: 1, BaseDelay: 5 * time.Millisecond, MaxDelay: 10 * time.Millisecond},
	}
	c.lifetime, c.lifetimeCancel = context.WithCancel(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := c.reconnectIfNeeded(ctx)
	if err == nil {
		t.Fatal("expected reconnect failure on dial timeout")
	}
}

// TestReconnectIfNeeded_concurrentDoubleCheck covers the post-mutex
// double-check branch (line 53-55): goroutine A holds reconnectMu and
// reconnects; goroutine B parks on the mutex, then on entry sees the
// conn already healthy and returns nil without redialing.
func TestReconnectIfNeeded_concurrentDoubleCheck(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ts := NewTestServer(t, func(ctx context.Context, method string, params []interface{}) (interface{}, *RPCError) {
		return "ok", nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Force unhealthy.
	c.connMu.Lock()
	c.conn = nil
	c.connMu.Unlock()

	// Spawn two goroutines simultaneously. Whichever wins reconnectMu
	// reconnects; the other observes healthy conn after grabbing the
	// mutex and returns via the double-check branch.
	type res struct{ err error }
	resCh := make(chan res, 2)
	for i := 0; i < 2; i++ {
		go func() {
			resCh <- res{c.reconnectIfNeeded(ctx)}
		}()
	}

	for i := 0; i < 2; i++ {
		select {
		case r := <-resCh:
			if r.err != nil {
				t.Errorf("reconnect %d: unexpected err %v", i, r.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("reconnect did not return within 5s")
		}
	}
}

func TestReconnectIfNeeded_badURL(t *testing.T) {
	c := &Client{
		baseURL:        "ftp://invalid-scheme",
		closed:         make(chan struct{}),
		pending:        make(map[uint64]chan *rpcResponse),
		dialTimeout:    100 * time.Millisecond,
		requestTimeout: time.Second,
	}
	err := c.reconnectIfNeeded(context.Background())
	if err == nil {
		t.Fatal("expected URL-parse error, got nil")
	}
}

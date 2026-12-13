package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const gibBytes = int64(1) << 30

// liveLayout is what the installer reported on a real box.
// The boot disk is attached first and is the LAST disk in the
// guest, which is the whole reason the target is chosen by size.
func liveLayout() []Disk {
	return []Disk{
		{Name: "sda", Size: 20 * gibBytes, Model: "QEMU HARDDISK"},
		{Name: "sdb", Size: 20 * gibBytes, Model: "QEMU HARDDISK"},
		{Name: "sdc", Size: 32 * gibBytes, Model: "QEMU HARDDISK"},
	}
}

func TestPickBootDisk(t *testing.T) {
	member := func(pool string) []ZFSMember { return []ZFSMember{{Name: "x3", Pool: pool}} }
	cases := []struct {
		name    string
		disks   []Disk
		pick    string
		size    int64
		want    string
		wantErr string
	}{
		{name: "by size, not by position", disks: liveLayout(), size: 32 * gibBytes, want: "sdc"},
		{name: "explicit name wins over size", disks: liveLayout(), pick: "sda", size: 32 * gibBytes, want: "sda"},
		{name: "no disk of that size", disks: liveLayout(), size: 64 * gibBytes, wantErr: "found 0"},
		{name: "size is ambiguous", disks: liveLayout(), size: 20 * gibBytes, wantErr: "found 2"},
		{name: "unknown name", disks: liveLayout(), pick: "nvme0n1", wantErr: `no disk named "nvme0n1"`},
		{
			name: "target holds a data pool",
			disks: []Disk{
				{Name: "sda", Size: 32 * gibBytes, ZFSMembers: member("tank")},
			},
			size: 32 * gibBytes, wantErr: `member of pool "tank"`,
		},
		{
			name: "reinstall over an old boot pool is fine",
			disks: []Disk{
				{Name: "sda", Size: 32 * gibBytes, ZFSMembers: member("boot-pool")},
				{Name: "sdb", Size: 20 * gibBytes},
			},
			size: 32 * gibBytes, want: "sda",
		},
		{
			name: "a second boot pool elsewhere",
			disks: []Disk{
				{Name: "sda", Size: 32 * gibBytes},
				{Name: "sdb", Size: 20 * gibBytes, ZFSMembers: member("boot-pool")},
			},
			size: 32 * gibBytes, wantErr: "also carries a boot-pool",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PickBootDisk(tc.disks, tc.pick, tc.size)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Name != tc.want {
				t.Errorf("picked %q, want %q", got.Name, tc.want)
			}
		})
	}
}

// fakeRPC is a scripted JSON-RPC over WebSocket server standing in for the
// installer or for middleware. It exercises the real transport on purpose: a
// stub would not catch a mis-shaped parameter list or a progress frame
// mistaken for a reply.
type fakeRPC struct {
	mu    sync.Mutex
	calls []fakeCall
	// handle answers one call. hangUp drops the connection without replying.
	handle func(method string, params []json.RawMessage, notify func(method string, params any)) (result any, rpcErr *rpcError, hangUp bool)
}

type fakeCall struct {
	Method string
	Params []json.RawMessage
}

func (f *fakeRPC) serve(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow() //nolint:errcheck // test server teardown
	ctx := r.Context()
	for {
		var req struct {
			ID     int64             `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := wsjson.Read(ctx, ws, &req); err != nil {
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, fakeCall{req.Method, req.Params})
		f.mu.Unlock()

		// The server's own calls carry an id too, as the installer's can, so
		// the client has to tell them from replies by the method.
		notify := func(method string, params any) {
			_ = wsjson.Write(ctx, ws, map[string]any{"jsonrpc": "2.0", "id": "srv-1", "method": method, "params": params})
		}
		result, rpcErr, hangUp := f.handle(req.Method, req.Params, notify)
		if hangUp {
			return
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
		if rpcErr != nil {
			resp = map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": rpcErr}
		}
		if err := wsjson.Write(ctx, ws, resp); err != nil {
			return
		}
	}
}

// methods returns the names of the calls received so far, in order.
func (f *fakeRPC) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.Method
	}
	return out
}

// param decodes the first parameter of the first call to method into out.
func (f *fakeRPC) param(t *testing.T, method string, out any) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Method != method {
			continue
		}
		if len(c.Params) == 0 {
			t.Fatalf("%s was called without parameters", method)
		}
		if err := json.Unmarshal(c.Params[0], out); err != nil {
			t.Fatalf("decoding the %s parameter: %v", method, err)
		}
		return
	}
	t.Fatalf("%s was never called", method)
}

// startInstaller serves f the way the installer does: plaintext, on /ws.
func startInstaller(t *testing.T, f *fakeRPC) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return "ws://" + srv.Listener.Addr().String() + "/ws"
}

// startMiddleware serves f the way an installed box does: TLS with a
// certificate nobody can verify.
func startMiddleware(t *testing.T, f *fakeRPC) string {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return "wss://" + srv.Listener.Addr().String() + "/api/current"
}

func fastPolling(t *testing.T) {
	t.Helper()
	oldPoll, oldJob := pollInterval, jobPollInterval
	pollInterval, jobPollInterval = 5*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { pollInterval, jobPollInterval = oldPoll, oldJob })
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func discard(string, ...any) {}

func TestInstall(t *testing.T) {
	var progress []string
	f := &fakeRPC{}
	f.handle = func(method string, _ []json.RawMessage, notify func(string, any)) (any, *rpcError, bool) {
		switch method {
		case "is_adopted":
			return false, nil, false
		case "system_info":
			return map[string]any{"version": "25.10.7", "installation_running": false, "installation_completed": false, "installation_error": nil}, nil, false
		case "list_disks":
			return liveLayout(), nil, false
		case "install":
			notify("installation_progress", []any{map[string]any{"progress": 0.0, "message": "Creating boot pool"}})
			notify("installation_progress", []any{map[string]any{"progress": 0.5, "message": "Extracting"}})
			return nil, nil, false
		case restartMethod:
			// The box goes down before it can answer.
			return nil, nil, true
		}
		return nil, &rpcError{Code: -32601, Message: "unexpected " + method}, false
	}

	err := Install(testContext(t), InstallOptions{
		Endpoint:      startInstaller(t, f),
		BootDiskBytes: 32 * gibBytes,
		Password:      "correct horse",
		Logf: func(format string, args ...any) {
			if strings.Contains(format, "%%") {
				progress = append(progress, args[1].(string))
			}
		},
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	want := []string{"is_adopted", "system_info", "list_disks", "install", restartMethod}
	if got := f.methods(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	var sent struct {
		Disks          []string `json:"disks"`
		SetPMBR        *bool    `json:"set_pmbr"`
		Authentication struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"authentication"`
	}
	f.param(t, "install", &sent)
	if !reflect.DeepEqual(sent.Disks, []string{"sdc"}) {
		t.Errorf("installed onto %v, want the 32 GiB disk sdc", sent.Disks)
	}
	if sent.SetPMBR == nil || *sent.SetPMBR {
		t.Errorf("set_pmbr = %v, want an explicit false (the installer requires the field)", sent.SetPMBR)
	}
	if sent.Authentication.Username != AdminUser || sent.Authentication.Password != "correct horse" {
		t.Errorf("authentication = %+v", sent.Authentication)
	}
	if !reflect.DeepEqual(progress, []string{"Creating boot pool", "Extracting"}) {
		t.Errorf("progress lines = %v", progress)
	}
}

// A dropped stream must not restart the installation or abandon the box: the
// installer keeps working, so the client reconnects and waits for its verdict.
func TestInstallSurvivesADroppedConnection(t *testing.T) {
	fastPolling(t)
	var mu sync.Mutex
	polls := 0
	f := &fakeRPC{}
	f.handle = func(method string, _ []json.RawMessage, _ func(string, any)) (any, *rpcError, bool) {
		mu.Lock()
		defer mu.Unlock()
		info := func(running, completed bool) map[string]any {
			return map[string]any{"version": "25.10.7", "installation_running": running, "installation_completed": completed, "installation_error": nil}
		}
		switch method {
		case "is_adopted":
			return false, nil, false
		case "system_info":
			polls++
			switch {
			case polls == 1:
				return info(false, false), nil, false
			case polls < 4:
				return info(true, false), nil, false
			}
			return info(false, true), nil, false
		case "list_disks":
			return liveLayout(), nil, false
		case "install":
			return nil, nil, true
		case restartMethod:
			return nil, nil, false
		}
		return nil, &rpcError{Code: -32601, Message: "unexpected " + method}, false
	}

	err := Install(testContext(t), InstallOptions{Endpoint: startInstaller(t, f), BootDiskBytes: 32 * gibBytes, Password: "pw-123456", Logf: discard})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	count := map[string]int{}
	for _, m := range f.methods() {
		count[m]++
	}
	if count["install"] != 1 {
		t.Errorf("install was sent %d times, want exactly once", count["install"])
	}
	if count[restartMethod] != 1 {
		t.Errorf("%s was sent %d times, want once, after the installation completed", restartMethod, count[restartMethod])
	}
}

func TestInstallRefusals(t *testing.T) {
	cases := []struct {
		name    string
		adopted bool
		install *rpcError
		wantErr string
	}{
		{name: "adopted by someone else", adopted: true, wantErr: "adopted by another client"},
		{name: "installer reports a failure", install: &rpcError{Code: -32602, Message: "Command sgdisk failed"}, wantErr: "installation failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeRPC{}
			f.handle = func(method string, _ []json.RawMessage, _ func(string, any)) (any, *rpcError, bool) {
				switch method {
				case "is_adopted":
					return tc.adopted, nil, false
				case "system_info":
					return map[string]any{"version": "25.10.7"}, nil, false
				case "list_disks":
					return liveLayout(), nil, false
				case "install":
					return nil, tc.install, false
				}
				return nil, nil, false
			}
			err := Install(testContext(t), InstallOptions{Endpoint: startInstaller(t, f), BootDiskBytes: 32 * gibBytes, Password: "pw-123456", Logf: discard})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
			for _, m := range f.methods() {
				if m == restartMethod {
					t.Errorf("%s was sent although the installation did not succeed", restartMethod)
				}
			}
		})
	}
}

// middleware is a scripted installed box.
type middleware struct {
	mu       sync.Mutex
	password string
	pools    []string
	keyID    int64 // 0: no key yet
	jobPolls int
}

func (m *middleware) handle(method string, params []json.RawMessage, _ func(string, any)) (any, *rpcError, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch method {
	case "auth.login_ex":
		var cred struct {
			Mechanism string `json:"mechanism"`
			Username  string `json:"username"`
			Password  string `json:"password"`
			APIKey    string `json:"api_key"`
		}
		_ = json.Unmarshal(params[0], &cred)
		ok := cred.Username == AdminUser &&
			((cred.Mechanism == "PASSWORD_PLAIN" && cred.Password == m.password) ||
				(cred.Mechanism == "API_KEY_PLAIN" && m.keyID != 0 && cred.APIKey == "7-minted"))
		if !ok {
			return map[string]any{"response_type": "AUTH_ERR"}, nil, false
		}
		return map[string]any{"response_type": "SUCCESS"}, nil, false
	case "system.ready":
		return true, nil, false
	case "pool.query":
		rows := []map[string]any{}
		for _, p := range m.pools {
			rows = append(rows, map[string]any{"name": p})
		}
		return rows, nil, false
	case "disk.get_unused":
		return []map[string]any{{"name": "sdb", "size": 20 * gibBytes}, {"name": "sda", "size": 20 * gibBytes}}, nil, false
	case "pool.create":
		return 41, nil, false
	case "core.get_jobs":
		m.jobPolls++
		if m.jobPolls < 3 {
			return []map[string]any{{"id": 41, "state": "RUNNING"}}, nil, false
		}
		return []map[string]any{{"id": 41, "state": "SUCCESS"}}, nil, false
	case "api_key.query":
		if m.keyID == 0 {
			return []any{}, nil, false
		}
		return []map[string]any{{"id": m.keyID, "name": "acceptance"}}, nil, false
	case "api_key.create", "api_key.update":
		m.keyID = 7
		return map[string]any{"id": 7, "name": "acceptance", "key": "7-minted"}, nil, false
	}
	return nil, &rpcError{Code: -32601, Message: "unexpected " + method}, false
}

func TestProvisionFreshBox(t *testing.T) {
	fastPolling(t)
	m := &middleware{password: "pw-123456"}
	f := &fakeRPC{handle: m.handle}

	key, err := Provision(testContext(t), ProvisionOptions{
		Endpoint: startMiddleware(t, f), Password: "pw-123456", Pool: "test", KeyName: "acceptance",
		BootTimeout: 10 * time.Second, Logf: discard,
	})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if key != "7-minted" {
		t.Errorf("key = %q", key)
	}

	var pool struct {
		Name     string `json:"name"`
		Topology struct {
			Data []struct {
				Type  string   `json:"type"`
				Disks []string `json:"disks"`
			} `json:"data"`
		} `json:"topology"`
	}
	f.param(t, "pool.create", &pool)
	if pool.Name != "test" || len(pool.Topology.Data) != 1 || pool.Topology.Data[0].Type != "MIRROR" ||
		!reflect.DeepEqual(pool.Topology.Data[0].Disks, []string{"sda", "sdb"}) {
		t.Errorf("pool.create = %+v, want one MIRROR vdev of the two unused disks", pool)
	}
	var created struct {
		Username string `json:"username"`
	}
	f.param(t, "api_key.create", &created)
	if created.Username != AdminUser {
		t.Errorf("key owner = %q, want %q", created.Username, AdminUser)
	}
	// The last thing on the wire is the proof the key works by itself.
	calls := f.methods()
	if n := len(calls); n < 2 || calls[n-2] != "auth.login_ex" || calls[n-1] != "system.ready" {
		t.Errorf("the run did not end by authenticating with the new key: %v", calls)
	}
}

// A second run against a box that is already set up must leave the pool alone
// and rotate the existing key rather than pile up a new one.
func TestProvisionIsIdempotent(t *testing.T) {
	fastPolling(t)
	m := &middleware{password: "pw-123456", pools: []string{"test"}, keyID: 7}
	f := &fakeRPC{handle: m.handle}

	key, err := Provision(testContext(t), ProvisionOptions{
		Endpoint: startMiddleware(t, f), Password: "pw-123456", Pool: "test", KeyName: "acceptance",
		BootTimeout: 10 * time.Second, Logf: discard,
	})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if key != "7-minted" {
		t.Errorf("key = %q", key)
	}
	for _, method := range f.methods() {
		switch method {
		case "pool.create", "disk.get_unused", "api_key.create":
			t.Errorf("%s was called on a box that already has the pool and the key", method)
		}
	}
	var id int64
	f.param(t, "api_key.update", &id)
	if id != 7 {
		t.Errorf("reset key id %d, want the existing key 7", id)
	}
}

// A wrong password is an answer, not an outage: give up after a few refusals
// instead of waiting out the whole boot timeout, and touch nothing.
func TestProvisionWrongPassword(t *testing.T) {
	fastPolling(t)
	m := &middleware{password: "the real one"}
	f := &fakeRPC{handle: m.handle}

	_, err := Provision(testContext(t), ProvisionOptions{
		Endpoint: startMiddleware(t, f), Password: "not it", Pool: "test", KeyName: "acceptance",
		BootTimeout: time.Hour, Logf: discard,
	})
	if !errors.Is(err, errRejected) {
		t.Fatalf("err = %v, want errRejected", err)
	}
	calls := f.methods()
	if len(calls) != maxRejections {
		t.Errorf("made %d calls, want %d login attempts and nothing else: %v", len(calls), maxRejections, calls)
	}
}

// A server that ignores the query filter hands back every pool. Some other
// pool existing must not be mistaken for the one asked for.
func TestProvisionIsNotFooledByAnotherPool(t *testing.T) {
	fastPolling(t)
	m := &middleware{password: "pw-123456", pools: []string{"tank"}}
	f := &fakeRPC{handle: m.handle}

	_, err := Provision(testContext(t), ProvisionOptions{
		Endpoint: startMiddleware(t, f), Password: "pw-123456", Pool: "test", KeyName: "acceptance",
		BootTimeout: 10 * time.Second, Logf: discard,
	})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	created := false
	for _, method := range f.methods() {
		created = created || method == "pool.create"
	}
	if !created {
		t.Errorf("pool %q was not created although only %q exists", "test", "tank")
	}
}

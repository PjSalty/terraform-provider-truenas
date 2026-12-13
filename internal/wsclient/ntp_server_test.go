package wsclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

func TestNTPServer_calls(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server := map[string]interface{}{"id": 4, "address": "ntp.example.com", "iburst": true, "minpoll": 6, "maxpoll": 10}
	version := "TrueNAS-25.10.8"
	var method, sent string
	var answer interface{}
	ts := NewTestServer(t, func(_ context.Context, m string, params []interface{}) (interface{}, *RPCError) {
		if m == "system.info" {
			return map[string]interface{}{"version": version}, nil
		}
		if params == nil {
			params = []interface{}{} // how a call without arguments goes out
		}
		b, _ := json.Marshal(params)
		method, sent = m, string(b)
		if answer == nil {
			return nil, &RPCError{Code: CodeInternalError, Message: "boom"}
		}
		return answer, nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}

	req := &types.NTPServerRequest{Address: "ntp.example.com", IBurst: true, MinPoll: 6, MaxPoll: 10}
	const body = `{"address":"ntp.example.com","burst":false,"force":false,"iburst":true,"maxpoll":10,"minpoll":6,"prefer":false}`
	for _, tc := range []struct {
		method, params string
		answer         interface{}
		call           func() error
	}{
		{"system.ntpserver.get_instance", `[4]`, server, func() error { _, err := c.GetNTPServer(ctx, 4); return err }},
		{"system.ntpserver.query", `[]`, []interface{}{server}, func() error { _, err := c.ListNTPServers(ctx); return err }},
		{"system.ntpserver.create", `[` + body + `]`, server, func() error { _, err := c.CreateNTPServer(ctx, req); return err }},
		{"system.ntpserver.update", `[4,` + body + `]`, server, func() error { _, err := c.UpdateNTPServer(ctx, 4, req); return err }},
		{"system.ntpserver.delete", `[4]`, true, func() error { return c.DeleteNTPServer(ctx, 4) }},
	} {
		answer = tc.answer
		if err := tc.call(); err != nil {
			t.Errorf("%s: %v", tc.method, err)
		}
		if method != tc.method || sent != tc.params {
			t.Errorf("sent %s %s, want %s %s", method, sent, tc.method, tc.params)
		}
		answer = nil
		if err := tc.call(); err == nil || !strings.Contains(err.Error(), "NTP server") {
			t.Errorf("%s: a failed call should say what failed, got %v", tc.method, err)
		}
		if tc.method == "system.ntpserver.delete" {
			continue
		}
		answer = "not an object"
		if err := tc.call(); err == nil || !strings.Contains(err.Error(), "parsing") {
			t.Errorf("%s: expected a parse error, got %v", tc.method, err)
		}
	}

	// nts reaches a 27.0 server and never an older one.
	on := true
	req.NTS = &on
	answer, sent = server, ""
	for _, call := range []func() error{
		func() error { _, err := c.CreateNTPServer(ctx, req); return err },
		func() error { _, err := c.UpdateNTPServer(ctx, 4, req); return err },
	} {
		if err := call(); err == nil || !strings.Contains(err.Error(), "nts requires TrueNAS 27.0") {
			t.Errorf("nts on 25.10: %v", err)
		}
	}
	if sent != "" {
		t.Errorf("a refused request was sent anyway: %s", sent)
	}
	version = "TrueNAS-27.0.0"
	c, err = ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateNTPServer(ctx, req); err != nil || !strings.Contains(sent, `"nts":true`) {
		t.Errorf("nts on 27.0: sent %s, %v", sent, err)
	}
}

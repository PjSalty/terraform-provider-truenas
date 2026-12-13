package wsclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

func TestSystemSecurity_calls(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	on := true
	version, sent := "TrueNAS-25.10.8", ""
	// answer is what config returns and what the update job ends with.
	var answer interface{}
	ts := NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *RPCError) {
		switch method {
		case "system.info":
			return map[string]interface{}{"version": version}, nil
		case "core.get_jobs":
			return []interface{}{map[string]interface{}{"id": 9, "state": "SUCCESS", "result": answer}}, nil
		}
		b, _ := json.Marshal(params)
		sent = method + " " + string(b)
		if answer == nil {
			return nil, &RPCError{Code: CodeInternalError, Message: "boom"}
		}
		if method == "system.security.update" {
			return 9, nil
		}
		return answer, nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}

	update := func(req types.SystemSecurityUpdateRequest) func() (*types.SystemSecurity, error) {
		return func() (*types.SystemSecurity, error) { return c.UpdateSystemSecurity(ctx, &req) }
	}
	for name, call := range map[string]func() (*types.SystemSecurity, error){
		"config": func() (*types.SystemSecurity, error) { return c.GetSystemSecurity(ctx) },
		"update": update(types.SystemSecurityUpdateRequest{EnableFIPS: &on}),
	} {
		answer = map[string]interface{}{"enable_fips": true, "min_password_length": 15}
		cfg, err := call()
		if err != nil || !cfg.EnableFIPS || cfg.RequireNTS != nil || cfg.MinPasswordLength == nil || *cfg.MinPasswordLength != 15 {
			t.Errorf("%s: %+v, %v", name, cfg, err)
		}
		if !strings.HasPrefix(sent, "system.security."+name) {
			t.Errorf("%s called %s", name, sent)
		}
		answer = "not an object"
		if _, err := call(); err == nil || !strings.Contains(err.Error(), "parsing") {
			t.Errorf("%s: expected a parse error, got %v", name, err)
		}
		answer = nil
		if _, err := call(); err == nil || !strings.Contains(err.Error(), "system security") {
			t.Errorf("%s: a failed call should say what failed, got %v", name, err)
		}
	}

	// require_nts reaches a 27.0 server and never an older one.
	answer, sent = map[string]interface{}{"require_nts": true}, ""
	if _, err := update(types.SystemSecurityUpdateRequest{RequireNTS: &on})(); err == nil ||
		!strings.Contains(err.Error(), "require_nts requires TrueNAS 27.0") || sent != "" {
		t.Errorf("require_nts on 25.10: sent %q, %v", sent, err)
	}
	version = "TrueNAS-27.0.0"
	if c, err = ts.NewClient(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := update(types.SystemSecurityUpdateRequest{RequireNTS: &on})()
	if err != nil || cfg.RequireNTS == nil || !*cfg.RequireNTS || sent != `system.security.update [{"require_nts":true}]` {
		t.Errorf("require_nts on 27.0: sent %s, %+v, %v", sent, cfg, err)
	}
}

package wsclient

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

func TestDockerConfig_calls(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	version, sent := "TrueNAS-25.10.8", ""
	// answer is what config returns and what the update job ends with.
	var answer interface{}
	ts := NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *RPCError) {
		switch method {
		case "system.info":
			if version == "" {
				return nil, &RPCError{Code: CodeInternalError, Message: "no version"}
			}
			return map[string]interface{}{"version": version}, nil
		case "core.get_jobs":
			return []interface{}{map[string]interface{}{"id": 9, "state": "SUCCESS", "result": answer}}, nil
		}
		b, _ := json.Marshal(params)
		sent = method + " " + string(b)
		if answer == nil {
			return nil, &RPCError{Code: CodeInternalError, Message: "boom"}
		}
		if method == "docker.update" {
			return 9, nil
		}
		return answer, nil
	})

	insecure := types.DockerRegistryMirror{URL: "http://b.example.com/", Insecure: true}
	secure := types.DockerRegistryMirror{URL: "https://a.example.com/"}
	req := types.DockerConfigUpdateRequest{RegistryMirrors: []types.DockerRegistryMirror{secure, insecure}}

	for _, tc := range []struct {
		version, body string
		answer        map[string]interface{}
		mirrors       []types.DockerRegistryMirror
		split, nvidia bool
	}{
		{
			version: "TrueNAS-25.10.8",
			body:    `{"insecure_registry_mirrors":["http://b.example.com/"],"secure_registry_mirrors":["https://a.example.com/"]}`,
			answer: map[string]interface{}{"pool": "tank", "nvidia": true,
				"secure_registry_mirrors": []string{secure.URL}, "insecure_registry_mirrors": []string{insecure.URL}},
			mirrors: []types.DockerRegistryMirror{insecure, secure}, split: true, nvidia: true,
		},
		{
			version: "TrueNAS-27.0.0",
			body:    `{"registry_mirrors":[{"insecure":false,"url":"https://a.example.com/"},{"insecure":true,"url":"http://b.example.com/"}]}`,
			// 27.0 still sends nvidia, which its API hides and which
			// truenas_system_advanced manages there.
			answer: map[string]interface{}{"pool": "tank", "nvidia": true, "registry_mirrors": []interface{}{
				map[string]interface{}{"url": secure.URL, "insecure": false}, map[string]interface{}{"url": insecure.URL, "insecure": true}}},
			mirrors: []types.DockerRegistryMirror{secure, insecure},
		},
	} {
		version = tc.version
		c, err := ts.NewClient(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for name, call := range map[string]func() (*types.DockerConfig, error){
			"config": func() (*types.DockerConfig, error) { return c.GetDockerConfig(ctx) },
			"update": func() (*types.DockerConfig, error) { return c.UpdateDockerConfig(ctx, &req) },
		} {
			answer = tc.answer
			cfg, err := call()
			if err != nil || cfg.Pool == nil || *cfg.Pool != "tank" || !reflect.DeepEqual(cfg.RegistryMirrors, tc.mirrors) ||
				cfg.SplitMirrors != tc.split || (cfg.NVIDIA != nil) != tc.nvidia {
				t.Errorf("%s %s: %+v, %v", tc.version, name, cfg, err)
			}
			if name == "update" && sent != "docker.update ["+tc.body+"]" {
				t.Errorf("%s sent %s\nwant %s", tc.version, sent, tc.body)
			}
			answer = "not an object"
			if _, err := call(); err == nil || !strings.Contains(err.Error(), "parsing docker config") {
				t.Errorf("%s: expected a parse error, got %v", name, err)
			}
			answer = nil
			if _, err := call(); err == nil || !strings.Contains(err.Error(), "ting docker config") {
				t.Errorf("%s: a failed call should say what failed, got %v", name, err)
			}
		}
	}
	// The caller's request stays as it was, so that it can be sent again.
	if req.SecureRegistryMirrors != nil || len(req.RegistryMirrors) != 2 {
		t.Errorf("the request was changed: %+v", req)
	}

	// nvidia reaches a 25.10 server, and never one that has it elsewhere.
	on := true
	for v, want := range map[string]string{"TrueNAS-25.10.8": `docker.update [{"nvidia":true}]`, "TrueNAS-27.0.0": ""} {
		version, sent, answer = v, "", map[string]interface{}{"nvidia": true}
		c, err := ts.NewClient(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.UpdateDockerConfig(ctx, &types.DockerConfigUpdateRequest{NVIDIA: &on})
		if sent != want || (err == nil) != (want != "") || err != nil && !strings.Contains(err.Error(), "truenas_system_advanced") {
			t.Errorf("nvidia on %s sent %q, %v", v, sent, err)
		}
	}

	// Without the version the form of the mirrors is not known, so nothing is
	// sent on a guess.
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	version, sent = "", ""
	if _, err := c.GetDockerConfig(ctx); err == nil || sent != "" {
		t.Errorf("config without a version sent %q, %v", sent, err)
	}
	if _, err := c.UpdateDockerConfig(ctx, &req); err == nil || sent != "" {
		t.Errorf("update without a version sent %q, %v", sent, err)
	}
}

package resources

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// The fake server applies the rule TrueNAS has: MASTER needs a driver and a
// port, SLAVE needs a remote host.
func TestUPSConfigResource_Delete_KeepsAnAcceptedMode(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		mode, remotehost, driver, port string
		wantMode                       interface{}
		wantWarnings                   int
	}{
		"slave without a driver": {"SLAVE", "192.0.2.7", "", "", nil, 1},
		"slave with a driver":    {"SLAVE", "192.0.2.7", "usbhid-ups", "auto", "MASTER", 0},
		"master":                 {"MASTER", "", "usbhid-ups", "auto", "MASTER", 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server := map[string]interface{}{
				"id": 1, "mode": tc.mode, "remotehost": tc.remotehost, "driver": tc.driver, "port": tc.port,
			}
			var sent map[string]interface{}
			ts := wsclient.NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
				if method != "ups.update" {
					return nil, &wsclient.RPCError{Code: wsclient.CodeMethodNotFound, Message: method}
				}
				sent, _ = params[0].(map[string]interface{})
				for k, v := range sent {
					server[k] = v
				}
				if server["mode"] == "MASTER" && (server["driver"] == "" || server["port"] == "") ||
					server["mode"] == "SLAVE" && server["remotehost"] == "" {
					return nil, &wsclient.RPCError{Code: -32602, Message: "This field is required"}
				}
				return server, nil
			})
			c, err := ts.NewClient(ctx)
			if err != nil {
				t.Fatal(err)
			}
			r := &UPSConfigResource{client: c}
			state := stateFromValues(t, ctx, schemaOf(t, ctx, r), map[string]tftypes.Value{
				"id": str("1"), "mode": str(tc.mode), "remotehost": str(tc.remotehost),
				"driver": str(tc.driver), "port": str(tc.port),
			})
			resp := &resource.DeleteResponse{State: state}
			r.Delete(ctx, resource.DeleteRequest{State: state}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("Delete: %v", resp.Diagnostics)
			}
			if sent["mode"] != tc.wantMode {
				t.Errorf("sent mode %v, want %v", sent["mode"], tc.wantMode)
			}
			if got := resp.Diagnostics.WarningsCount(); got != tc.wantWarnings {
				t.Errorf("%d warnings, want %d: %v", got, tc.wantWarnings, resp.Diagnostics)
			}
		})
	}
}

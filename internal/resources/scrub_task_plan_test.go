package resources_test

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A task goes when its pool goes, so the one in state cannot follow a pool
// that is replaced.
func TestScrubTaskPlan_anotherPoolReplaces(t *testing.T) {
	for _, tc := range []struct {
		name string
		pool tftypes.Value
		want []string
	}{
		{"the same pool", tfInt(1), nil},
		{"another pool", tfInt(2), []string{"pool"}},
		{"a pool that is replaced", tftypes.NewValue(tftypes.Number, tftypes.UnknownValue), []string{"pool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			prior := map[string]tftypes.Value{"id": tfString("4"), "pool": tfInt(1), "pool_name": tfString("tank"), "threshold": tfInt(35)}
			resp := newResourcePlanner(ctx, t, "truenas_scrub_task").respond(ctx, t, prior, map[string]tftypes.Value{"pool": tc.pool}, nil)
			if got := replaced(resp); !slices.Equal(got, tc.want) {
				t.Errorf("replaced by %v, want %v", got, tc.want)
			}
		})
	}
}

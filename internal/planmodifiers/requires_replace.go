// Package planmodifiers provides custom terraform-plugin-framework plan modifiers
// for TrueNAS provider resources.
package planmodifiers

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ReplaceModifier works on every attribute type that needs it.
type ReplaceModifier interface {
	planmodifier.Bool
	planmodifier.Int64
	planmodifier.Map
	planmodifier.Object
	planmodifier.String
}

// RequiresReplaceIfChanged replaces the resource for a change from one value
// to another. Unlike the framework's RequiresReplace, it keeps the resource
// when the state has no value. Use it for arguments TrueNAS does not report:
// an import leaves them empty in state, and with RequiresReplace the first
// apply would destroy what was just imported.
//
// ModifyPlan cannot do this. It can add a reason to replace, but it does not
// see the ones the attributes gave, so it cannot take one back.
func RequiresReplaceIfChanged() ReplaceModifier {
	return requiresReplaceIfChanged{}
}

// Changed reports whether both values are set and differ. A planned value that
// is not known yet counts as a change.
func Changed(before, after attr.Value) bool {
	return isSet(before) && isSet(after) && !after.Equal(before)
}

// isSet treats an empty string as missing, the way the resources do.
func isSet(v attr.Value) bool {
	return !v.IsNull() && !v.Equal(types.StringValue(""))
}

type requiresReplaceIfChanged struct{}

func (requiresReplaceIfChanged) Description(_ context.Context) string {
	return "Replaces the resource when a value that is in state changes. A value that is missing from state, " +
		"as after an import, is saved without replacing anything."
}

func (m requiresReplaceIfChanged) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (requiresReplaceIfChanged) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	resp.RequiresReplace = Changed(req.StateValue, req.PlanValue)
}

func (requiresReplaceIfChanged) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	resp.RequiresReplace = Changed(req.StateValue, req.PlanValue)
}

func (requiresReplaceIfChanged) PlanModifyMap(_ context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	resp.RequiresReplace = Changed(req.StateValue, req.PlanValue)
}

func (requiresReplaceIfChanged) PlanModifyObject(_ context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	resp.RequiresReplace = Changed(req.StateValue, req.PlanValue)
}

func (requiresReplaceIfChanged) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	resp.RequiresReplace = Changed(req.StateValue, req.PlanValue)
}

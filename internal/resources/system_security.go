package resources

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/flex"
	"github.com/PjSalty/terraform-provider-truenas/internal/fwresource"
	"github.com/PjSalty/terraform-provider-truenas/internal/planhelpers"
	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// systemSecuritySingletonID is the fixed identifier for
// truenas_system_security. TrueNAS has exactly one security configuration.
const systemSecuritySingletonID = "system_security"

var (
	_ resource.Resource                   = &SystemSecurityResource{}
	_ resource.ResourceWithImportState    = &SystemSecurityResource{}
	_ resource.ResourceWithModifyPlan     = &SystemSecurityResource{}
	_ resource.ResourceWithValidateConfig = &SystemSecurityResource{}
)

// SystemSecurityResource manages the system-wide security configuration.
type SystemSecurityResource struct {
	client *wsclient.Client
}

// SystemSecurityResourceModel describes the resource data model.
type SystemSecurityResourceModel struct {
	ID                        types.String   `tfsdk:"id"`
	EnableFIPS                types.Bool     `tfsdk:"enable_fips"`
	EnableGPOSSTIG            types.Bool     `tfsdk:"enable_gpos_stig"`
	RequireNTS                types.Bool     `tfsdk:"require_nts"`
	MinPasswordAge            types.Int64    `tfsdk:"min_password_age"`
	MaxPasswordAge            types.Int64    `tfsdk:"max_password_age"`
	PasswordComplexityRuleset types.Set      `tfsdk:"password_complexity_ruleset"`
	MinPasswordLength         types.Int64    `tfsdk:"min_password_length"`
	PasswordHistoryLength     types.Int64    `tfsdk:"password_history_length"`
	Timeouts                  timeouts.Value `tfsdk:"timeouts"`
}

// NewSystemSecurityResource returns a new SystemSecurityResource factory.
func NewSystemSecurityResource() resource.Resource {
	return &SystemSecurityResource{}
}

func (r *SystemSecurityResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_system_security"
}

func (r *SystemSecurityResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	// Nothing here has a default. A setting that is not configured keeps the
	// value it has, so adding this resource for one setting cannot turn
	// another one off.
	flag := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{
			Description: description,
			Optional:    true,
			Computed:    true,
			PlanModifiers: []planmodifier.Bool{
				boolplanmodifier.UseStateForUnknown(),
			},
		}
	}
	rule := func(description string, validators ...validator.Int64) schema.Int64Attribute {
		return schema.Int64Attribute{
			Description: description + " 0 means there is no such rule. Needs an Enterprise license.",
			Optional:    true,
			Computed:    true,
			Validators:  validators,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(),
			},
		}
	}
	zeroOr := func(v validator.Int64) validator.Int64 {
		return int64validator.Any(int64validator.OneOf(0), v)
	}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
		Description: "Manages the system-wide security settings on TrueNAS SCALE. Singleton resource. " +
			"A setting that is not configured keeps the value it has.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Always system_security.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"enable_fips": flag("Turn FIPS mode on. TrueNAS asks for a restart after a change. Needs an " +
				"Enterprise license."),
			"enable_gpos_stig": flag("Turn the General Purpose Operating System STIG mode on. TrueNAS asks for " +
				"a restart after a change. Needs enable_fips and an Enterprise license."),
			"require_nts": flag("Set the clock only from time servers with Network Time Security. At least one " +
				"such server has to be configured first. Requires TrueNAS 27.0 or newer; null on an older server."),
			"min_password_age": rule("The number of days before a user can change a new password.",
				int64validator.AtLeast(0)),
			"max_password_age": rule("The number of days until a password expires, 7 to 365. The user cannot log in "+
				"after that.", zeroOr(int64validator.Between(7, 365))),
			"password_complexity_ruleset": schema.SetAttribute{
				Description: "The kinds of characters a password needs: UPPER, LOWER, NUMBER, SPECIAL. An empty set " +
					"means there is no such rule. Needs an Enterprise license.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Validators: []validator.Set{
					setvalidator.ValueStringsAre(stringvalidator.OneOf("UPPER", "LOWER", "NUMBER", "SPECIAL")),
				},
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
			},
			"min_password_length": rule("The shortest password allowed, at least 8.",
				zeroOr(int64validator.AtLeast(8))),
			"password_history_length": rule("How many earlier passwords cannot be used again, at most 10.",
				int64validator.Between(0, 10)),
		},
	}
}

func (r *SystemSecurityResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := fwresource.ConfigureClient(req, resp); ok {
		r.client = c
	}
}

// ValidateConfig refuses STIG mode together with a password rule that is
// switched off. TrueNAS would set that rule to its own value without an error,
// and Terraform would fail the apply after STIG mode is already on.
func (r *SystemSecurityResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config SystemSecurityResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !config.EnableGPOSSTIG.ValueBool() {
		return
	}

	rules := config.PasswordComplexityRuleset
	for name, off := range map[string]bool{
		"min_password_age":            config.MinPasswordAge.Equal(types.Int64Value(0)),
		"max_password_age":            config.MaxPasswordAge.Equal(types.Int64Value(0)),
		"min_password_length":         config.MinPasswordLength.Equal(types.Int64Value(0)),
		"password_history_length":     config.PasswordHistoryLength.Equal(types.Int64Value(0)),
		"password_complexity_ruleset": !rules.IsNull() && !rules.IsUnknown() && len(rules.Elements()) == 0,
	} {
		if off {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid Password Rule",
				name+" cannot be switched off while enable_gpos_stig is true: STIG mode needs every password rule. "+
					"Give it a value, or leave it out and TrueNAS sets it.")
		}
	}
}

// ModifyPlan leaves open what TrueNAS decides when STIG mode is turned on: it
// then sets every password rule that has no value. A plan that kept the old,
// empty value would not match the result, and Terraform fails such an apply.
//
// On a destroy it says that require_nts is about to be turned off.
func (r *SystemSecurityResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		return // a create, where nothing is planned yet
	}

	var config, plan, state SystemSecurityResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if req.Plan.Raw.IsNull() {
		if state.RequireNTS.ValueBool() {
			resp.Diagnostics.AddWarning("Destroy turns require_nts off",
				"TrueNAS will accept time servers without NTS again, unless a server with nts remains. "+
					"FIPS mode, STIG mode and the password rules stay as they are.")
		}
		return
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	stays := state.EnableGPOSSTIG.ValueBool() || plan.EnableGPOSSTIG.Equal(types.BoolValue(false))
	if resp.Diagnostics.HasError() || stays {
		return
	}

	for _, rule := range []struct {
		configured types.Int64
		planned    *types.Int64
	}{
		{config.MinPasswordAge, &plan.MinPasswordAge},
		{config.MaxPasswordAge, &plan.MaxPasswordAge},
		{config.MinPasswordLength, &plan.MinPasswordLength},
		{config.PasswordHistoryLength, &plan.PasswordHistoryLength},
	} {
		if rule.configured.IsNull() && rule.planned.ValueInt64() == 0 {
			*rule.planned = types.Int64Unknown()
		}
	}
	if config.PasswordComplexityRuleset.IsNull() && len(plan.PasswordComplexityRuleset.Elements()) == 0 {
		plan.PasswordComplexityRuleset = types.SetUnknown(types.StringType)
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

// updateRequest is the request form of the plan. A setting the plan does not
// know is left out, and TrueNAS keeps its value. After the first apply the plan
// knows all of them from state, and an update sends back what TrueNAS has.
func (m *SystemSecurityResourceModel) updateRequest(ctx context.Context, diags *diag.Diagnostics) *truenas.SystemSecurityUpdateRequest {
	req := &truenas.SystemSecurityUpdateRequest{
		EnableFIPS:            flex.BoolFromPointer(m.EnableFIPS),
		EnableGPOSSTIG:        flex.BoolFromPointer(m.EnableGPOSSTIG),
		RequireNTS:            flex.BoolFromPointer(m.RequireNTS),
		MinPasswordAge:        nullIfZero(m.MinPasswordAge),
		MaxPasswordAge:        nullIfZero(m.MaxPasswordAge),
		MinPasswordLength:     nullIfZero(m.MinPasswordLength),
		PasswordHistoryLength: nullIfZero(m.PasswordHistoryLength),
	}
	if rules := stringSetRequest(ctx, m.PasswordComplexityRuleset, diags); rules != nil {
		req.PasswordComplexityRuleset = *rules
	}
	return req
}

// read takes over what TrueNAS stores. A rule that is off is 0, or an empty
// set, so that state says the same as a configuration that turns it off.
func (m *SystemSecurityResourceModel) read(cfg *truenas.SystemSecurity) {
	m.ID = types.StringValue(systemSecuritySingletonID)
	m.EnableFIPS = types.BoolValue(cfg.EnableFIPS)
	m.EnableGPOSSTIG = types.BoolValue(cfg.EnableGPOSSTIG)
	m.RequireNTS = types.BoolPointerValue(cfg.RequireNTS)
	m.MinPasswordAge = types.Int64Value(int64(valueOrZero(cfg.MinPasswordAge)))
	m.MaxPasswordAge = types.Int64Value(int64(valueOrZero(cfg.MaxPasswordAge)))
	m.PasswordComplexityRuleset = stringSetValue(cfg.PasswordComplexityRuleset)
	m.MinPasswordLength = types.Int64Value(int64(valueOrZero(cfg.MinPasswordLength)))
	m.PasswordHistoryLength = types.Int64Value(int64(valueOrZero(cfg.PasswordHistoryLength)))
}

func (r *SystemSecurityResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create SystemSecurity start")

	var plan SystemSecurityResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	updateReq := plan.updateRequest(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	cfg, err := r.client.UpdateSystemSecurity(ctx, updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating System Security Config", err.Error())
		return
	}

	plan.read(cfg)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	tflog.Trace(ctx, "Create SystemSecurity success")
}

func (r *SystemSecurityResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read SystemSecurity start")

	var state SystemSecurityResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	cfg, err := r.client.GetSystemSecurity(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading System Security Config", err.Error())
		return
	}

	state.read(cfg)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	tflog.Trace(ctx, "Read SystemSecurity success")
}

func (r *SystemSecurityResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update SystemSecurity start")

	var plan SystemSecurityResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	updateReq := plan.updateRequest(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	cfg, err := r.client.UpdateSystemSecurity(ctx, updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating System Security Config", err.Error())
		return
	}

	plan.read(cfg)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	tflog.Trace(ctx, "Update SystemSecurity success")
}

// Delete turns require_nts off and leaves everything else alone. While
// require_nts is on, TrueNAS does not delete the last time server with NTS, so
// destroying both would stop halfway. Nothing depends on FIPS mode, STIG mode
// or the password rules, so taking the resource away does not turn those off.
func (r *SystemSecurityResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete SystemSecurity start")

	var state SystemSecurityResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !state.RequireNTS.ValueBool() {
		return
	}

	ctx, cancel := planhelpers.WithDeleteTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	off := false
	if _, err := r.client.UpdateSystemSecurity(ctx, &truenas.SystemSecurityUpdateRequest{RequireNTS: &off}); err != nil {
		resp.Diagnostics.AddError("Error Resetting System Security Config", err.Error())
		return
	}
	tflog.Trace(ctx, "Delete SystemSecurity success")
}

func (r *SystemSecurityResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != systemSecuritySingletonID {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("truenas_system_security is a singleton; the import ID must be %q, got %q",
				systemSecuritySingletonID, req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

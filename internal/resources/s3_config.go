package resources

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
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

// s3ConfigSingletonID is the fixed identifier for truenas_s3_config. TrueNAS
// has exactly one S3 service configuration, so the ID is a constant.
const s3ConfigSingletonID = "s3_config"

var (
	_ resource.Resource                = &S3ConfigResource{}
	_ resource.ResourceWithImportState = &S3ConfigResource{}
)

// S3ConfigResource manages the configuration of the S3 service, which
// TrueNAS added in 27.0.
type S3ConfigResource struct {
	client *wsclient.Client
}

// S3ConfigResourceModel describes the resource data model.
type S3ConfigResourceModel struct {
	ID                   types.String   `tfsdk:"id"`
	Listeners            types.List     `tfsdk:"listeners"`
	Servers              types.Int64    `tfsdk:"servers"`
	Certificate          types.Int64    `tfsdk:"certificate"`
	Region               types.String   `tfsdk:"region"`
	LogLevel             types.String   `tfsdk:"log_level"`
	DefaultAudit         types.Set      `tfsdk:"default_audit"`
	DefaultAuditOverflow types.String   `tfsdk:"default_audit_overflow"`
	GlobalGrants         types.Set      `tfsdk:"global_grants"`
	ManagedRootDataset   types.String   `tfsdk:"managed_root_dataset"`
	Timeouts             timeouts.Value `tfsdk:"timeouts"`
}

// S3ListenerModel is one entry of listeners.
type S3ListenerModel struct {
	Address types.String `tfsdk:"address"`
	Port    types.Int64  `tfsdk:"port"`
	TLS     types.Bool   `tfsdk:"tls"`
}

// S3GrantModel is one entry of global_grants, and of a bucket's grants.
type S3GrantModel struct {
	PrincipalType types.String `tfsdk:"principal_type"`
	XID           types.Int64  `tfsdk:"xid"`
	Access        types.String `tfsdk:"access"`
}

var (
	s3ListenerType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"address": types.StringType,
		"port":    types.Int64Type,
		"tls":     types.BoolType,
	}}
	s3GrantType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"principal_type": types.StringType,
		"xid":            types.Int64Type,
		"access":         types.StringType,
	}}
)

// s3GrantAttributes is the schema of one grant.
func s3GrantAttributes() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{
		Attributes: map[string]schema.Attribute{
			"principal_type": schema.StringAttribute{
				Description: "Who the grant is for: `USER`, `GROUP`, or `EVERYONE` for everyone with a valid access key.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.OneOf("USER", "GROUP", "EVERYONE")},
			},
			"xid": schema.Int64Attribute{
				Description: "The uid of the user or the gid of the group. Required for `USER` and " +
					"`GROUP`, and not allowed for `EVERYONE`.",
				Optional:   true,
				Validators: []validator.Int64{int64validator.AtLeast(0)},
			},
			"access": schema.StringAttribute{
				Description: "What is allowed: `READONLY`, `WRITEONLY` or `READWRITE`. `DENY` refuses everything, " +
					"also to the owner of the bucket.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("READONLY", "WRITEONLY", "READWRITE", "DENY")},
			},
		},
	}
}

// NewS3ConfigResource returns a new S3ConfigResource factory.
func NewS3ConfigResource() resource.Resource {
	return &S3ConfigResource{}
}

func (r *S3ConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_config"
}

func (r *S3ConfigResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
		Description: "Manages the configuration of the S3 service on TrueNAS SCALE. This is a singleton, " +
			"TrueNAS has exactly one. Requires TrueNAS 27.0 or newer. A setting left out of the " +
			"configuration keeps its current value. To start the service, use truenas_service with " +
			"service = \"s3\".",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Fixed singleton identifier. Always \"s3_config\".",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"listeners": schema.ListNestedAttribute{
				Description: "The addresses the service listens on, at most 8. An empty list listens on " +
					"every IPv4 address, port 9000, without TLS. A change restarts the service.",
				Optional:   true,
				Computed:   true,
				Validators: []validator.List{listvalidator.SizeAtMost(8)},
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseNonNullStateForUnknown(),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"address": schema.StringAttribute{
							Description: "An address of this system, or `0.0.0.0` or `::` for all of them.",
							Required:    true,
							Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"port": schema.Int64Attribute{
							Description: "The TCP port. Defaults to `9000`.",
							Optional:    true,
							Computed:    true,
							Default:     int64default.StaticInt64(9000),
							Validators:  []validator.Int64{int64validator.Between(1, 65535)},
						},
						"tls": schema.BoolAttribute{
							Description: "Whether to serve this address over TLS, with `certificate`. " +
								"Defaults to `false`.",
							Optional: true,
							Computed: true,
							Default:  booldefault.StaticBool(false),
						},
					},
				},
			},
			"servers": keptInt64("Number of server threads, 1 to 12 and not more than the system has CPUs. "+
				"TrueNAS defaults to `1`.", int64validator.Between(1, 12)),
			"certificate": keptInt64("ID of the certificate for the TLS listeners. `0` means the "+
				"certificate of the web interface.", int64validator.AtLeast(0)),
			"region": keptString("The region name the service reports, up to 63 lowercase letters, " +
				"digits and hyphens. May be empty."),
			"log_level": keptString("How much the service logs. TrueNAS defaults to `NOTICE`.",
				stringvalidator.OneOf("ERROR", "WARNING", "NOTICE", "INFO", "DEBUG")),
			"default_audit": keptStringSet("The S3 actions to audit on every bucket that has no `audit` of " +
				"its own, such as `PutObject`, or `[\"ALL\"]` for every action. Needs a TrueNAS license " +
				"that includes S3 auditing."),
			"default_audit_overflow": keptString("What happens when audit records come in faster than they can "+
				"be written: `DROP` loses the record, `BACKPRESSURE` tells the client to try again. TrueNAS defaults "+
				"to `DROP`; `BACKPRESSURE` needs a license that includes S3 auditing.",
				stringvalidator.OneOf("DROP", "BACKPRESSURE")),
			"global_grants": schema.SetNestedAttribute{
				Description: "Access that applies to every bucket, at most one grant for each user, group " +
					"or everyone. A `DENY` here outranks every grant of a bucket.",
				Optional:     true,
				Computed:     true,
				NestedObject: s3GrantAttributes(),
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"managed_root_dataset": keptString("An existing dataset under which TrueNAS creates the datasets " +
				"of buckets that name none, including buckets an S3 client creates. Empty refuses " +
				"bucket creation by S3 clients."),
		},
	}
}

func (r *S3ConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := fwresource.ConfigureClient(req, resp); ok {
		r.client = c
	}
}

// s3GrantsRequest is the request form of a set of grants. A null or unknown
// set gives nil, which leaves the key out; an empty one gives an empty list,
// which removes every grant.
func s3GrantsRequest(ctx context.Context, s types.Set, diags *diag.Diagnostics) []truenas.S3Grant {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	var models []S3GrantModel
	diags.Append(s.ElementsAs(ctx, &models, false)...)
	grants := make([]truenas.S3Grant, 0, len(models))
	for _, m := range models {
		grants = append(grants, truenas.S3Grant{
			PrincipalType: m.PrincipalType.ValueString(),
			XID:           flex.Int64FromPointer(m.XID),
			Access:        m.Access.ValueString(),
		})
	}
	return grants
}

// s3GrantsValue is the state form of the grants TrueNAS returned.
func s3GrantsValue(grants []truenas.S3Grant) types.Set {
	values := make([]attr.Value, 0, len(grants))
	for _, g := range grants {
		values = append(values, types.ObjectValueMust(s3GrantType.AttrTypes, map[string]attr.Value{
			"principal_type": types.StringValue(g.PrincipalType),
			"xid":            flex.Int64PointerValue(g.XID),
			"access":         types.StringValue(g.Access),
		}))
	}
	return types.SetValueMust(s3GrantType, values)
}

// updateRequest is the request form of the plan. A setting the plan does not
// know is left out, and TrueNAS keeps its value.
func (r *S3ConfigResource) updateRequest(ctx context.Context, plan *S3ConfigResourceModel, diags *diag.Diagnostics) *truenas.S3ConfigUpdateRequest {
	req := &truenas.S3ConfigUpdateRequest{
		Servers:              flex.Int64FromPointer(plan.Servers),
		Certificate:          nullIfZero(plan.Certificate),
		Region:               flex.StringFromPointer(plan.Region),
		LogLevel:             flex.StringFromPointer(plan.LogLevel),
		DefaultAuditOverflow: flex.StringFromPointer(plan.DefaultAuditOverflow),
		GlobalGrants:         s3GrantsRequest(ctx, plan.GlobalGrants, diags),
		ManagedRootDataset:   flex.StringFromPointer(plan.ManagedRootDataset),
	}
	if actions := stringSetRequest(ctx, plan.DefaultAudit, diags); actions != nil {
		req.DefaultAudit = *actions
	}
	if !plan.Listeners.IsNull() && !plan.Listeners.IsUnknown() {
		var models []S3ListenerModel
		diags.Append(plan.Listeners.ElementsAs(ctx, &models, false)...)
		req.Listeners = make([]truenas.S3Listener, 0, len(models))
		for _, m := range models {
			req.Listeners = append(req.Listeners, truenas.S3Listener{
				Address: m.Address.ValueString(),
				Port:    int(m.Port.ValueInt64()),
				TLS:     m.TLS.ValueBool(),
			})
		}
	}
	return req
}

// setS3ConfigModel populates the model from what TrueNAS returned. A null
// certificate is the empty value 0, so state is never null there.
func setS3ConfigModel(model *S3ConfigResourceModel, cfg *truenas.S3Config) {
	listeners := make([]attr.Value, 0, len(cfg.Listeners))
	for _, l := range cfg.Listeners {
		listeners = append(listeners, types.ObjectValueMust(s3ListenerType.AttrTypes, map[string]attr.Value{
			"address": types.StringValue(l.Address),
			"port":    types.Int64Value(int64(l.Port)),
			"tls":     types.BoolValue(l.TLS),
		}))
	}

	model.ID = types.StringValue(s3ConfigSingletonID)
	model.Listeners = types.ListValueMust(s3ListenerType, listeners)
	model.Servers = types.Int64Value(int64(cfg.Servers))
	model.Certificate = types.Int64Value(int64(valueOrZero(cfg.Certificate)))
	model.Region = types.StringValue(cfg.Region)
	model.LogLevel = types.StringValue(cfg.LogLevel)
	model.DefaultAudit = stringSetValue(cfg.DefaultAudit)
	model.DefaultAuditOverflow = types.StringValue(cfg.DefaultAuditOverflow)
	model.GlobalGrants = s3GrantsValue(cfg.GlobalGrants)
	model.ManagedRootDataset = types.StringValue(cfg.ManagedRootDataset)
}

func (r *S3ConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create S3Config start")

	var plan S3ConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	updateReq := r.updateRequest(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	cfg, err := r.client.UpdateS3Config(ctx, updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating S3 Config", err.Error())
		return
	}

	setS3ConfigModel(&plan, cfg)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	tflog.Trace(ctx, "Create S3Config success")
}

func (r *S3ConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read S3Config start")

	var state S3ConfigResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	cfg, err := r.client.GetS3Config(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading S3 Config", err.Error())
		return
	}

	setS3ConfigModel(&state, cfg)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	tflog.Trace(ctx, "Read S3Config success")
}

func (r *S3ConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update S3Config start")

	var plan S3ConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	updateReq := r.updateRequest(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	cfg, err := r.client.UpdateS3Config(ctx, updateReq)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating S3 Config", err.Error())
		return
	}

	setS3ConfigModel(&plan, cfg)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	tflog.Trace(ctx, "Update S3Config success")
}

// Delete is a no-op. The S3 configuration is a singleton that always exists;
// removing the resource stops Terraform managing it. It does not put the
// defaults back, because that would move the service to another address while
// clients are using it.
func (r *S3ConfigResource) Delete(ctx context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete S3Config: no-op, singleton config is not removable")
}

func (r *S3ConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != s3ConfigSingletonID {
		resp.Diagnostics.AddError(
			"Invalid Import ID",
			fmt.Sprintf("truenas_s3_config is a singleton; the import ID must be %q, got %q",
				s3ConfigSingletonID, req.ID),
		)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

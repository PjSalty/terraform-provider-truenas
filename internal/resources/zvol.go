package resources

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"

	"github.com/PjSalty/terraform-provider-truenas/internal/planhelpers"
	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

var (
	_ resource.Resource                = &ZvolResource{}
	_ resource.ResourceWithImportState = &ZvolResource{}
	_ resource.ResourceWithModifyPlan  = &ZvolResource{}
)

// ZvolResource manages a TrueNAS ZFS volume (zvol).
type ZvolResource struct {
	client *wsclient.Client
}

// ZvolResourceModel describes the resource data model.
type ZvolResourceModel struct {
	ID             types.String   `tfsdk:"id"`
	Name           types.String   `tfsdk:"name"`
	Pool           types.String   `tfsdk:"pool"`
	Volsize        types.Int64    `tfsdk:"volsize"`
	Volblocksize   types.String   `tfsdk:"volblocksize"`
	Deduplication  types.String   `tfsdk:"deduplication"`
	Compression    types.String   `tfsdk:"compression"`
	Comments       types.String   `tfsdk:"comments"`
	Refreservation types.Int64    `tfsdk:"refreservation"`
	Timeouts       timeouts.Value `tfsdk:"timeouts"`
}

func NewZvolResource() resource.Resource {
	return &ZvolResource{}
}

func (r *ZvolResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_zvol"
}

func (r *ZvolResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true})}, Description: "Manages a ZFS volume (zvol) on TrueNAS SCALE.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The full zvol path (e.g., tank/myvol).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The name of the zvol (without pool prefix).",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 120),
				},
			},
			"pool": schema.StringAttribute{
				Description: "The pool to create the zvol in.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 50),
				},
			},
			"volsize": schema.Int64Attribute{
				Description: "The size of the zvol in bytes.",
				Required:    true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
			},
			"refreservation": schema.Int64Attribute{
				Description: "Space guaranteed to the zvol itself, in bytes. Unset, TrueNAS " +
					"reserves the full volume (thick provisioning) and the value is read " +
					"back. Set 0 for a thin zvol. Changed in place, without replacing the zvol.",
				Optional: true,
				Computed: true,
				Validators: []validator.Int64{
					int64validator.AtLeast(0),
				},
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"volblocksize": schema.StringAttribute{
				Description: "The block size of the zvol (e.g., 4K, 8K, 16K, 32K, 64K, 128K).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("16K"),
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.OneOf("512", "1K", "2K", "4K", "8K", "16K", "32K", "64K", "128K"),
				},
			},
			"deduplication": schema.StringAttribute{
				Description: "Deduplication setting (ON, OFF, VERIFY).",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("ON", "OFF", "VERIFY"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"compression": schema.StringAttribute{
				Description: "Compression algorithm (OFF, LZ4, GZIP, ZSTD, ZLE, LZJB).",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.OneOf(
						// A zvol is a dataset with type VOLUME, so it takes the same compression set.
						// Kept identical to truenas_dataset on purpose.
						"OFF", "ON", "INHERIT", "LZ4", "LZJB", "ZLE", "GZIP", "GZIP-1", "GZIP-9", "ZSTD", "ZSTD-FAST",
						"ZSTD-1", "ZSTD-2", "ZSTD-3", "ZSTD-4", "ZSTD-5", "ZSTD-6", "ZSTD-7", "ZSTD-8", "ZSTD-9",
						"ZSTD-10", "ZSTD-11", "ZSTD-12", "ZSTD-13", "ZSTD-14", "ZSTD-15", "ZSTD-16", "ZSTD-17",
						"ZSTD-18", "ZSTD-19", "ZSTD-FAST-1", "ZSTD-FAST-2", "ZSTD-FAST-3", "ZSTD-FAST-4", "ZSTD-FAST-5",
						"ZSTD-FAST-6", "ZSTD-FAST-7", "ZSTD-FAST-8", "ZSTD-FAST-9", "ZSTD-FAST-10", "ZSTD-FAST-20",
						"ZSTD-FAST-30", "ZSTD-FAST-40", "ZSTD-FAST-50", "ZSTD-FAST-60", "ZSTD-FAST-70", "ZSTD-FAST-80",
						"ZSTD-FAST-90", "ZSTD-FAST-100", "ZSTD-FAST-500", "ZSTD-FAST-1000",
					),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"comments": schema.StringAttribute{
				Description: "User-provided comments for the zvol.",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(0, 1024),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *ZvolResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*wsclient.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *wsclient.Client, got: %T", req.ProviderData),
		)
		return
	}
	r.client = c
}

func (r *ZvolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create Zvol start")

	var plan ZvolResourceModel
	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	fullName := plan.Pool.ValueString() + "/" + plan.Name.ValueString()

	createReq := &truenas.ZvolCreateRequest{
		Name:    fullName,
		Volsize: plan.Volsize.ValueInt64(),
	}

	if !plan.Volblocksize.IsNull() && !plan.Volblocksize.IsUnknown() {
		createReq.Volblocksize = plan.Volblocksize.ValueString()
	}
	if !plan.Deduplication.IsNull() {
		createReq.Deduplication = plan.Deduplication.ValueString()
	}
	if !plan.Compression.IsNull() {
		createReq.Compression = plan.Compression.ValueString()
	}
	if !plan.Comments.IsNull() {
		createReq.Comments = plan.Comments.ValueString()
	}
	if !plan.Refreservation.IsNull() && !plan.Refreservation.IsUnknown() {
		v := plan.Refreservation.ValueInt64()
		createReq.Refreservation = &v
	}

	tflog.Debug(ctx, "Creating zvol", map[string]interface{}{
		"name": fullName,
	})

	dataset, err := r.client.CreateZvol(ctx, createReq)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Creating Zvol",
			fmt.Sprintf("Could not create zvol %q: %s", fullName, err),
		)
		return
	}

	r.mapResponseToModel(dataset, &plan)

	diags = resp.State.Set(ctx, plan)
	resp.Diagnostics.Append(diags...)
	tflog.Trace(ctx, "Create Zvol success")
}

func (r *ZvolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read Zvol start")

	var state ZvolResourceModel
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	dataset, err := r.client.GetZvol(ctx, state.ID.ValueString())
	if err != nil {
		if wsclient.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Error Reading Zvol",
			fmt.Sprintf("Could not read zvol %q: %s", state.ID.ValueString(), err),
		)
		return
	}

	r.mapResponseToModel(dataset, &state)

	diags = resp.State.Set(ctx, state)
	resp.Diagnostics.Append(diags...)
	tflog.Trace(ctx, "Read Zvol success")
}

func (r *ZvolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update Zvol start")

	var plan ZvolResourceModel
	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	var state ZvolResourceModel
	diags = req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq := &truenas.ZvolUpdateRequest{}

	if !plan.Volsize.IsNull() {
		updateReq.Volsize = plan.Volsize.ValueInt64()
	}
	if !plan.Deduplication.IsNull() {
		updateReq.Deduplication = plan.Deduplication.ValueString()
	}
	if !plan.Compression.IsNull() {
		updateReq.Compression = plan.Compression.ValueString()
	}
	if !plan.Comments.IsUnknown() && !plan.Comments.Equal(state.Comments) {
		updateReq.Comments = plan.Comments.ValueStringPointer()
	}
	// A changed value is sent, and so is a pinned one whenever volsize
	// changes: ZFS can rewrite a reservation equal to the automatic one on
	// resize. An unchanged, unpinned read-back value is never re-sent, or it
	// would pin a thick zvol's automatic reservation (ModifyPlan has already
	// made an unpinned value unknown on resize, so it is skipped here).
	if !plan.Refreservation.IsNull() && !plan.Refreservation.IsUnknown() &&
		(!plan.Refreservation.Equal(state.Refreservation) || !plan.Volsize.Equal(state.Volsize)) {
		v := plan.Refreservation.ValueInt64()
		updateReq.Refreservation = &v
	}

	dataset, err := r.client.UpdateZvol(ctx, state.ID.ValueString(), updateReq)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Updating Zvol",
			fmt.Sprintf("Could not update zvol %q: %s", state.ID.ValueString(), err),
		)
		return
	}

	r.mapResponseToModel(dataset, &plan)

	diags = resp.State.Set(ctx, plan)
	resp.Diagnostics.Append(diags...)
	tflog.Trace(ctx, "Update Zvol success")
}

func (r *ZvolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete Zvol start")

	var state ZvolResourceModel
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithDeleteTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	tflog.Debug(ctx, "Deleting zvol", map[string]interface{}{
		"id": state.ID.ValueString(),
	})

	err := r.client.DeleteZvol(ctx, state.ID.ValueString())
	if err != nil {
		if wsclient.IsNotFound(err) {
			tflog.Warn(ctx, "Zvol already deleted, removing from state", map[string]interface{}{"id": state.ID.ValueString()})
			return
		}
		resp.Diagnostics.AddError(
			"Error Deleting Zvol",
			fmt.Sprintf("Could not delete zvol %q: %s", state.ID.ValueString(), err),
		)
		return
	}
	tflog.Trace(ctx, "Delete Zvol success")
}

// ModifyPlan emits a plan-time Warning whenever the plan would
// destroy this resource, so operators see the destructive intent
// before running apply. Non-blocking (use destroy_protection for
// the blocking rail). See internal/planhelpers/destroy_warning.go.
func (r *ZvolResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planhelpers.WarnOnDestroy(ctx, req, resp, "truenas_zvol")
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	// ZFS recomputes the automatic reservation of a thick zvol when volsize
	// changes. Unless the configuration pins refreservation, the value kept
	// from state would no longer be true after apply.
	var config, plan, state ZvolResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Refreservation.IsNull() && !plan.Volsize.Equal(state.Volsize) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("refreservation"), types.Int64Unknown())...)
	}
}

func (r *ZvolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// mapResponseToModel maps the dataset API response to the zvol Terraform model.
func (r *ZvolResource) mapResponseToModel(dataset *truenas.DatasetResponse, model *ZvolResourceModel) {
	model.ID = types.StringValue(dataset.ID)

	// Parse pool and name from the full path
	parts := strings.SplitN(dataset.ID, "/", 2)
	if len(parts) >= 2 {
		model.Pool = types.StringValue(parts[0])
		model.Name = types.StringValue(parts[1])
	}

	// Zvol-specific properties.
	if v := dataset.GetVolsize(); v > 0 {
		model.Volsize = types.Int64Value(v)
	}
	if v := dataset.GetVolblocksize(); v != "" {
		model.Volblocksize = types.StringValue(v)
	}

	if dataset.Deduplication != nil {
		model.Deduplication = types.StringValue(dataset.Deduplication.Value)
	}
	if dataset.Compression != nil {
		model.Compression = types.StringValue(dataset.Compression.Value)
	}
	// SCALE 25.10+ moved comments from top-level `comments` (always null)
	// to `user_properties.comments`. GetComments() handles both shapes.
	model.Comments = types.StringValue(dataset.GetComments())
	if v, ok := dataset.GetRefreservation(); ok {
		model.Refreservation = types.Int64Value(v)
	} else if model.Refreservation.IsUnknown() {
		model.Refreservation = types.Int64Null()
	}
}

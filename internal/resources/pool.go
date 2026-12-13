package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"

	"github.com/PjSalty/terraform-provider-truenas/internal/planhelpers"
	"github.com/PjSalty/terraform-provider-truenas/internal/planmodifiers"
	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

var (
	_ resource.Resource                = &PoolResource{}
	_ resource.ResourceWithImportState = &PoolResource{}
	_ resource.ResourceWithModifyPlan  = &PoolResource{}
)

// PoolResource manages the lifecycle of a ZFS pool on TrueNAS SCALE.
//
// The TrueNAS /pool topology schema is a deeply-nested structure with
// discriminated unions (MIRROR/RAIDZ*/DRAID*/STRIPE) per vdev class
// (data/cache/log/spares/special/dedup). Modeling that as a nested
// Terraform Block would require dozens of schema attributes and a lot
// of translation code for very little gain since pool creation is
// typically a one-shot operation. We instead accept `topology_json` as
// a raw JSON string that is passed through to the API verbatim, with
// the tradeoff that schema validation happens server-side.
type PoolResource struct {
	client *wsclient.Client
}

// PoolResourceModel describes the pool resource data model.
type PoolResourceModel struct {
	ID                    types.String   `tfsdk:"id"`
	Name                  types.String   `tfsdk:"name"`
	TopologyJSON          types.String   `tfsdk:"topology_json"`
	Encryption            types.Bool     `tfsdk:"encryption"`
	EncryptionOptionsJSON types.String   `tfsdk:"encryption_options_json"`
	ForceTopology         types.Bool     `tfsdk:"force_topology"`
	Deduplication         types.String   `tfsdk:"deduplication"`
	Checksum              types.String   `tfsdk:"checksum"`
	AllowDuplicateSerials types.Bool     `tfsdk:"allow_duplicate_serials"`
	GUID                  types.String   `tfsdk:"guid"`
	Path                  types.String   `tfsdk:"path"`
	Status                types.String   `tfsdk:"status"`
	Healthy               types.Bool     `tfsdk:"healthy"`
	Timeouts              timeouts.Value `tfsdk:"timeouts"`
}

func NewPoolResource() resource.Resource {
	return &PoolResource{}
}

func (r *PoolResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_pool"
}

func (r *PoolResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a ZFS pool on TrueNAS SCALE. Creation is asynchronous and " +
			"the topology is passed through to the API as a raw JSON object to avoid " +
			"modeling the deeply-nested discriminated-union schema. " +
			"Pool creation with encryption can be slow; raise `create` in the `timeouts` block if it times out." + "\n\n" +
			"**Stability: Beta.** Import and read verified live. Full create/destroy cycle has not been observed because the test environment has a single pool that cannot be destroyed. Pool creation uses a deeply-nested topology schema expressed as JSON; the format matches the TrueNAS REST API.",
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true,
				Read:   true,
				Update: true,
				Delete: true,
			}),
		},
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The numeric ID of the pool, assigned by TrueNAS.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The name of the pool (1-50 characters).",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 50),
				},
			},
			"topology_json": schema.StringAttribute{
				Description: "The pool topology as a raw JSON object. Must contain at least a " +
					"`data` key with a list of vdev definitions (e.g. " +
					`{"data":[{"type":"MIRROR","disks":["sda","sdb"]}]}` + "). " +
					"May also contain cache, log, spares, special, and dedup keys. " +
					"Required on create. TrueNAS does not report it, so after an import the " +
					"configured value is saved without a check and the pool stays as it is. " +
					"Changing a saved value forces a new pool, which destroys all data in it.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					planmodifiers.JSONEquivalent(),
					planmodifiers.RequiresReplaceIfChanged(),
				},
			},
			"encryption": schema.BoolAttribute{
				Description: "Whether to create a ZFS-encrypted root dataset for this pool.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			// New in TrueNAS 27.0. It only skips a check while the pool is
			// created, so changing it later is no reason to replace the pool.
			"force_topology": schema.BoolAttribute{
				Description: "Bypass topology policy validation, allowing data vdevs that differ in " +
					"type or width from the rest of the pool. Requires TrueNAS 27.0 or newer; it is " +
					"only sent when set, so leaving it unset is safe on any version. Only used " +
					"when the pool is created.",
				Optional: true,
			},
			"encryption_options_json": schema.StringAttribute{
				Description: "Optional encryption options as a raw JSON object " +
					"(generate_key, passphrase, key, pbkdf2iters). " +
					"`algorithm` is accepted only on TrueNAS 25.10 and older; it was removed in 27.0. " +
					"On 27.0 and newer `pbkdf2iters` must be at least 1300000. " +
					"Keys are validated against the connected server before the pool is created. " +
					"Changing a saved value forces a new pool, which destroys all data in it.",
				Optional:  true,
				Sensitive: true,
				PlanModifiers: []planmodifier.String{
					planmodifiers.JSONEquivalent(),
					planmodifiers.RequiresReplaceIfChanged(),
				},
			},
			"deduplication": schema.StringAttribute{
				Description: "Deduplication mode: ON, VERIFY, OFF, or unset.",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("ON", "VERIFY", "OFF"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"checksum": schema.StringAttribute{
				Description: "Checksum algorithm: ON, OFF, FLETCHER2, FLETCHER4, SHA256, SHA512, SKEIN, EDONR, BLAKE3.",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("ON", "OFF", "FLETCHER2", "FLETCHER4", "SHA256", "SHA512", "SKEIN", "EDONR", "BLAKE3"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"allow_duplicate_serials": schema.BoolAttribute{
				Description: "Whether to allow disks with duplicate serial numbers in this pool.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"guid": schema.StringAttribute{
				Description: "The ZFS GUID of the pool.",
				Computed:    true,
			},
			"path": schema.StringAttribute{
				Description: "The filesystem mount path of the pool.",
				Computed:    true,
			},
			"status": schema.StringAttribute{
				Description: "The current status of the pool (ONLINE, DEGRADED, FAULTED, ...).",
				Computed:    true,
			},
			"healthy": schema.BoolAttribute{
				Description: "Whether the pool is in a healthy state.",
				Computed:    true,
			},
		},
	}
}

func (r *PoolResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *PoolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create Pool start")

	var plan PoolResourceModel
	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	// Validate the raw JSON up-front so Terraform fails with a clean error
	// before hitting the API.
	var topology json.RawMessage
	if err := json.Unmarshal([]byte(plan.TopologyJSON.ValueString()), &topology); err != nil {
		resp.Diagnostics.AddError(
			"Invalid topology_json",
			fmt.Sprintf("topology_json must be valid JSON: %s", err),
		)
		return
	}

	createReq := &truenas.PoolCreateRequest{
		Name:     plan.Name.ValueString(),
		Topology: topology,
	}
	if !plan.Encryption.IsNull() && !plan.Encryption.IsUnknown() {
		createReq.Encryption = plan.Encryption.ValueBool()
	}
	// Only sent when explicitly set. The field does not exist before 27.0
	// and those models reject unknown keys, so an unset attribute must emit
	// nothing rather than a default false.
	if !plan.ForceTopology.IsNull() && !plan.ForceTopology.IsUnknown() {
		ft := plan.ForceTopology.ValueBool()
		createReq.ForceTopology = &ft
	}
	if !plan.EncryptionOptionsJSON.IsNull() && !plan.EncryptionOptionsJSON.IsUnknown() && plan.EncryptionOptionsJSON.ValueString() != "" {
		var opts map[string]interface{}
		if err := json.Unmarshal([]byte(plan.EncryptionOptionsJSON.ValueString()), &opts); err != nil {
			resp.Diagnostics.AddError(
				"Invalid encryption_options_json",
				fmt.Sprintf("encryption_options_json must be valid JSON object: %s", err),
			)
			return
		}
		// Validated against the connected server before the call. The map is
		// a raw passthrough into a strict, extra="forbid" submodel, so an
		// out-of-date key is a hard ValidationError partway through creating
		// a pool. Better to refuse here with the key and the version named.
		if err := r.client.ValidatePoolEncryptionOptions(ctx, opts); err != nil {
			resp.Diagnostics.AddError("Invalid encryption_options_json", err.Error())
			return
		}
		createReq.EncryptionOptions = opts
	}
	if !plan.Deduplication.IsNull() && !plan.Deduplication.IsUnknown() {
		createReq.Deduplication = plan.Deduplication.ValueString()
	}
	if !plan.Checksum.IsNull() && !plan.Checksum.IsUnknown() {
		createReq.Checksum = plan.Checksum.ValueString()
	}
	if !plan.AllowDuplicateSerials.IsNull() && !plan.AllowDuplicateSerials.IsUnknown() {
		createReq.AllowDuplicateSerials = plan.AllowDuplicateSerials.ValueBool()
	}

	tflog.Debug(ctx, "Creating pool", map[string]interface{}{"name": createReq.Name})

	pool, err := r.client.CreatePool(ctx, createReq)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Creating Pool",
			fmt.Sprintf("Could not create pool %q: %s", createReq.Name, err),
		)
		return
	}

	r.mapResponseToModel(pool, &plan)

	diags = resp.State.Set(ctx, plan)
	resp.Diagnostics.Append(diags...)
	tflog.Trace(ctx, "Create Pool success")
}

func (r *PoolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read Pool start")

	var state PoolResourceModel
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Could not parse pool ID: %s", err))
		return
	}

	pool, err := r.client.GetPool(ctx, id)
	if err != nil {
		if wsclient.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Error Reading Pool",
			fmt.Sprintf("Could not read pool %d: %s", id, err),
		)
		return
	}

	r.mapResponseToModel(pool, &state)

	diags = resp.State.Set(ctx, state)
	resp.Diagnostics.Append(diags...)
	tflog.Trace(ctx, "Read Pool success")
}

func (r *PoolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update Pool start")

	// Nothing is sent: every argument is used only when the pool is created.
	// The new values are saved, and ModifyPlan has warned about them.
	var plan PoolResourceModel
	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(plan.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Could not parse pool ID: %s", err))
		return
	}
	pool, err := r.client.GetPool(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Reading Pool",
			fmt.Sprintf("Could not read pool %d: %s", id, err),
		)
		return
	}
	r.mapResponseToModel(pool, &plan)

	diags = resp.State.Set(ctx, plan)
	resp.Diagnostics.Append(diags...)
	tflog.Trace(ctx, "Update Pool success")
}

func (r *PoolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete Pool start")

	var state PoolResourceModel
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithDeleteTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Could not parse pool ID: %s", err))
		return
	}

	tflog.Debug(ctx, "Exporting/destroying pool", map[string]interface{}{"id": id})

	err = r.client.ExportPool(ctx, id, &truenas.PoolExportRequest{
		Cascade:         true,
		RestartServices: false,
		Destroy:         true,
	})
	if err != nil {
		if wsclient.IsNotFound(err) {
			tflog.Warn(ctx, "Pool already deleted, removing from state", map[string]interface{}{"id": id})
			return
		}
		resp.Diagnostics.AddError(
			"Error Destroying Pool",
			fmt.Sprintf("Could not destroy pool %d: %s", id, err),
		)
		return
	}
	tflog.Trace(ctx, "Delete Pool success")
}

// poolCreateOnly are the arguments TrueNAS uses only when it creates a pool.
// The value says whether a change replaces the pool, as the schema has it.
var poolCreateOnly = []struct {
	name     string
	replaces bool
}{
	{"topology_json", true},
	{"encryption", false},
	{"encryption_options_json", true},
	{"force_topology", false},
	{"deduplication", false},
	{"checksum", false},
	{"allow_duplicate_serials", false},
}

// ModifyPlan warns when the plan destroys the pool, on its own or to replace
// it, and when it changes an argument that has no effect on an existing pool.
func (r *PoolResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planhelpers.WarnOnDestroy(ctx, req, resp, "truenas_pool")
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}

	values := func(arg string) (before, after attr.Value) {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(arg), &before)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(arg), &after)...)
		return before, after
	}
	var destroys, unused []string
	name, newName := values("name")
	if !newName.Equal(name) {
		destroys = append(destroys, "name")
	}
	for _, arg := range poolCreateOnly {
		before, after := values(arg.name)
		switch {
		case arg.replaces && planmodifiers.Changed(before, after):
			destroys = append(destroys, arg.name)
		case !after.Equal(before):
			unused = append(unused, arg.name)
		}
	}

	switch {
	case len(destroys) > 0:
		resp.Diagnostics.AddWarning(
			fmt.Sprintf("Plan will DESTROY the pool %s and all data in it", name),
			fmt.Sprintf("Changing %s replaces the pool: TrueNAS destroys it with every dataset, "+
				"snapshot and share on it, and creates an empty one. To keep the pool, restore the "+
				"previous value. Setting `destroy_protection = true` on the provider blocks the destroy.",
				strings.Join(destroys, ", ")),
		)
	case len(unused) > 0:
		resp.Diagnostics.AddWarning(
			fmt.Sprintf("The pool %s stays as it is", name),
			fmt.Sprintf("TrueNAS uses %s only when it creates a pool. The new value is saved in the "+
				"Terraform state, and the provider does not check whether it matches the pool.",
				strings.Join(unused, ", ")),
		)
	}
}

func (r *PoolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	// Validate ID is numeric before passing through.
	if _, err := strconv.Atoi(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Pool ID must be numeric: %s", err))
		return
	}
	// Delegate to the standard passthrough helper so the framework sets up
	// the `id` attribute and a properly-typed null `timeouts` block. Read
	// is called afterward by the framework to populate the rest of state.
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *PoolResource) mapResponseToModel(pool *truenas.Pool, model *PoolResourceModel) {
	model.ID = types.StringValue(strconv.Itoa(pool.ID))
	model.Name = types.StringValue(pool.Name)
	model.GUID = types.StringValue(pool.GUID)
	model.Path = types.StringValue(pool.Path)
	model.Status = types.StringValue(pool.Status)
	model.Healthy = types.BoolValue(pool.Healthy)

	// Optional+Computed fields: populate with defaults if unset
	if model.Encryption.IsNull() || model.Encryption.IsUnknown() {
		model.Encryption = types.BoolValue(false)
	}
	if model.Deduplication.IsNull() || model.Deduplication.IsUnknown() {
		model.Deduplication = types.StringValue("")
	}
	if model.Checksum.IsNull() || model.Checksum.IsUnknown() {
		model.Checksum = types.StringValue("")
	}
	if model.AllowDuplicateSerials.IsNull() || model.AllowDuplicateSerials.IsUnknown() {
		model.AllowDuplicateSerials = types.BoolValue(false)
	}
}

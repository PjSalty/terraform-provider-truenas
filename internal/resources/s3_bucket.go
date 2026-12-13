package resources

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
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

const (
	s3LayoutDataset     = "DATASET"
	s3ModelMultiproto   = "MULTIPROTOCOL"
	s3OwnerObjectWriter = "OBJECT_WRITER"
)

var (
	_ resource.Resource                   = &S3BucketResource{}
	_ resource.ResourceWithImportState    = &S3BucketResource{}
	_ resource.ResourceWithModifyPlan     = &S3BucketResource{}
	_ resource.ResourceWithValidateConfig = &S3BucketResource{}
)

// S3BucketResource manages a bucket of the S3 service, which TrueNAS added in
// 27.0. The API calls it an S3 share (sharing.s3).
type S3BucketResource struct {
	client *wsclient.Client
}

// S3BucketResourceModel describes the resource data model.
type S3BucketResourceModel struct {
	ID                    types.String   `tfsdk:"id"`
	Name                  types.String   `tfsdk:"name"`
	Dataset               types.String   `tfsdk:"dataset"`
	Layout                types.String   `tfsdk:"layout"`
	Enabled               types.Bool     `tfsdk:"enabled"`
	Owner                 types.String   `tfsdk:"owner"`
	Grants                types.Set      `tfsdk:"grants"`
	PermissionsModel      types.String   `tfsdk:"permissions_model"`
	ObjectOwnership       types.String   `tfsdk:"object_ownership"`
	Versioning            types.String   `tfsdk:"versioning"`
	SnapshotVersions      types.Set      `tfsdk:"snapshot_versions"`
	SnapshotVersionsMax   types.Int64    `tfsdk:"snapshot_versions_max"`
	MultipartETag         types.String   `tfsdk:"multipart_etag"`
	ObjectLock            types.Bool     `tfsdk:"object_lock"`
	ObjectLockDefaultMode types.String   `tfsdk:"object_lock_default_mode"`
	ObjectLockDefaultDays types.Int64    `tfsdk:"object_lock_default_days"`
	Audit                 types.Set      `tfsdk:"audit"`
	AuditOverflow         types.String   `tfsdk:"audit_overflow"`
	Timeouts              timeouts.Value `tfsdk:"timeouts"`
}

// NewS3BucketResource returns a new S3BucketResource factory.
func NewS3BucketResource() resource.Resource {
	return &S3BucketResource{}
}

func (r *S3BucketResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_bucket"
}

func (r *S3BucketResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
		Description: "Manages a bucket of the S3 service on TrueNAS SCALE. Requires TrueNAS 27.0 or newer. " +
			"Destroying the resource stops serving the bucket and leaves its dataset, with every object " +
			"in it, in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The numeric ID of the bucket.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The bucket name, 3 to 63 lowercase letters, digits, dots and hyphens, " +
					"starting and ending with a letter or digit.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`),
						"must be 3 to 63 lowercase letters, digits, dots and hyphens, starting and ending "+
							"with a letter or digit"),
				},
			},
			"dataset": schema.StringAttribute{
				Description: "The dataset that holds the bucket, such as `tank/photos`. With the `BUCKET` " +
					"layout TrueNAS creates it, so it must not exist yet; left out, it is created under " +
					"the managed_root_dataset of truenas_s3_config. With the `DATASET` layout it is " +
					"required and must exist. Changing it replaces the bucket.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"layout": schema.StringAttribute{
				Description: "`BUCKET` for a dataset that belongs to the S3 service, or `DATASET` to serve " +
					"the files of an existing dataset read-only. Defaults to `BUCKET`. Changing it " +
					"replaces the bucket.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("BUCKET"),
				Validators: []validator.String{stringvalidator.OneOf("BUCKET", s3LayoutDataset)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the bucket is served. Defaults to `true`.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"owner": schema.StringAttribute{
				Description: "The local or directory account that owns the bucket. It cannot be root.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"grants": schema.SetNestedAttribute{
				Description: "Who may use the bucket besides its owner, at most one grant for each user, " +
					"group or everyone. Left out, there are no grants, and one added elsewhere is " +
					"removed by the next apply.",
				Optional:     true,
				Computed:     true,
				Default:      setdefault.StaticValue(types.SetValueMust(s3GrantType, []attr.Value{})),
				NestedObject: s3GrantAttributes(),
			},
			"permissions_model": keptString("What decides who may read and write: `S3` for the grants alone, or "+
				"`MULTIPROTOCOL` for the grants and the file permissions together, for a bucket whose files "+
				"are also shared over SMB or NFS. TrueNAS defaults to `S3`, and to `MULTIPROTOCOL` for the "+
				"`DATASET` layout.",
				stringvalidator.OneOf("S3", s3ModelMultiproto)),
			"object_ownership": keptString("Who owns an uploaded object: `BUCKET_OWNER_ENFORCED`, "+
				"`BUCKET_OWNER_PREFERRED` or `OBJECT_WRITER`. TrueNAS defaults to `BUCKET_OWNER_ENFORCED`. "+
				"A `MULTIPROTOCOL` bucket always has `OBJECT_WRITER`, and moving one to `S3` requires "+
				"this setting.",
				stringvalidator.OneOf("BUCKET_OWNER_ENFORCED", "BUCKET_OWNER_PREFERRED", s3OwnerObjectWriter)),
			"versioning": keptString("`OFF`, `ENABLED` or `SUSPENDED`. TrueNAS defaults to `OFF`. Once "+
				"enabled it can be suspended and not turned off. Needs a TrueNAS license that includes S3 "+
				"versioning, and the `BUCKET` layout.",
				stringvalidator.OneOf("OFF", "ENABLED", "SUSPENDED")),
			"snapshot_versions": keptStringSet("Names of ZFS snapshots, with `*` and `?` as wildcards, whose " +
				"files are offered as older object versions. Requires versioning to be `ENABLED` or `SUSPENDED`."),
			"snapshot_versions_max": keptInt64("How many of the newest of those snapshots one listing of object "+
				"versions covers. TrueNAS defaults to `64`.", int64validator.AtLeast(1)),
			"multipart_etag": keptString("The ETag of an object uploaded in parts: `MINTED` for an opaque value, or "+
				"`COMPOSITE` for the standard S3 form, which some clients compute and compare. TrueNAS "+
				"defaults to `MINTED`.",
				stringvalidator.OneOf("MINTED", "COMPOSITE")),
			"object_lock": keptBool("Whether objects can be locked against change and deletion. It cannot be " +
				"turned off again. Requires versioning to be `ENABLED` and the `S3` permissions model."),
			"object_lock_default_mode": schema.StringAttribute{
				Description: "The lock new objects get: `GOVERNANCE` or `COMPLIANCE`. Set together with " +
					"`object_lock_default_days`. Left out, new objects are not locked.",
				Optional: true,
				Validators: []validator.String{
					stringvalidator.OneOf("GOVERNANCE", "COMPLIANCE"),
					stringvalidator.AlsoRequires(path.MatchRoot("object_lock_default_days")),
				},
			},
			"object_lock_default_days": schema.Int64Attribute{
				Description: "How many days that lock lasts, 1 to 36500.",
				Optional:    true,
				Validators: []validator.Int64{
					int64validator.Between(1, 36500),
					int64validator.AlsoRequires(path.MatchRoot("object_lock_default_mode")),
				},
			},
			"audit": schema.SetAttribute{
				Description: "The S3 actions to audit on this bucket, or `[\"ALL\"]` for every action. An " +
					"empty set audits nothing. Left out, the bucket follows the default_audit of " +
					"truenas_s3_config. Needs a TrueNAS license that includes S3 auditing.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"audit_overflow": schema.StringAttribute{
				Description: "What happens when audit records come in faster than they can be written: " +
					"`DROP` or `BACKPRESSURE`. Left out, the bucket follows truenas_s3_config. Needs the " +
					"same license as `audit`.",
				Optional:   true,
				Validators: []validator.String{stringvalidator.OneOf("DROP", "BACKPRESSURE")},
			},
		},
	}
}

func (r *S3BucketResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := fwresource.ConfigureClient(req, resp); ok {
		r.client = c
	}
}

// ValidateConfig refuses a DATASET bucket without a dataset, and an object
// ownership that TrueNAS would replace: a MULTIPROTOCOL bucket always reads
// back as OBJECT_WRITER.
func (r *S3BucketResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg S3BucketResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	datasetLayout := cfg.Layout.ValueString() == s3LayoutDataset
	if datasetLayout && cfg.Dataset.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("dataset"), "Missing Dataset",
			"A bucket with the DATASET layout serves an existing dataset, so dataset is required.")
	}

	multiprotocol := cfg.PermissionsModel.ValueString() == s3ModelMultiproto ||
		(datasetLayout && cfg.PermissionsModel.IsNull())
	ownership := cfg.ObjectOwnership
	if multiprotocol && !ownership.IsNull() && !ownership.IsUnknown() && ownership.ValueString() != s3OwnerObjectWriter {
		resp.Diagnostics.AddAttributeError(path.Root("object_ownership"), "Unsupported Object Ownership",
			fmt.Sprintf("A bucket with the MULTIPROTOCOL permissions model always has the object ownership "+
				"OBJECT_WRITER, so %s cannot be set. Leave object_ownership out.", ownership.ValueString()))
	}
}

// ModifyPlan warns when the plan removes the bucket, and settles the object
// ownership when the permissions model of an existing bucket changes. The
// plan would otherwise carry the old ownership along: TrueNAS replaces it when
// a bucket becomes MULTIPROTOCOL, and refuses to guess one when a bucket stops
// being that.
func (r *S3BucketResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planhelpers.WarnOnDestroy(ctx, req, resp, "truenas_s3_bucket")
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}

	var cfg, plan, state S3BucketResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A bucket that is replaced starts from the defaults of a new one.
	replaced := !plan.Layout.Equal(state.Layout) || !plan.Dataset.Equal(state.Dataset)
	if replaced || plan.PermissionsModel.IsUnknown() || plan.PermissionsModel.Equal(state.PermissionsModel) ||
		!cfg.ObjectOwnership.IsNull() {
		return
	}
	if plan.PermissionsModel.ValueString() == s3ModelMultiproto {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("object_ownership"), s3OwnerObjectWriter)...)
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root("object_ownership"), "Missing Object Ownership",
		"Moving a bucket from the MULTIPROTOCOL permissions model to S3 requires object_ownership. Set it to "+
			"BUCKET_OWNER_ENFORCED, the default of a new bucket, unless you need object ACLs.")
}

// options is the request form of the settings a create and an update share. A
// setting the plan does not know is left out.
func (r *S3BucketResource) options(ctx context.Context, plan *S3BucketResourceModel, diags *diag.Diagnostics) truenas.S3BucketOptions {
	opts := truenas.S3BucketOptions{
		Name:                  plan.Name.ValueString(),
		Enabled:               plan.Enabled.ValueBool(),
		Owner:                 plan.Owner.ValueString(),
		Grants:                s3GrantsRequest(ctx, plan.Grants, diags),
		PermissionsModel:      flex.StringFromPointer(plan.PermissionsModel),
		ObjectOwnership:       flex.StringFromPointer(plan.ObjectOwnership),
		Versioning:            flex.StringFromPointer(plan.Versioning),
		SnapshotVersions:      stringSetRequest(ctx, plan.SnapshotVersions, diags),
		SnapshotVersionsMax:   flex.Int64FromPointer(plan.SnapshotVersionsMax),
		MultipartETag:         flex.StringFromPointer(plan.MultipartETag),
		ObjectLock:            flex.BoolFromPointer(plan.ObjectLock),
		ObjectLockDefaultMode: flex.StringFromPointer(plan.ObjectLockDefaultMode),
		ObjectLockDefaultDays: flex.Int64FromPointer(plan.ObjectLockDefaultDays),
		AuditOverflow:         flex.StringFromPointer(plan.AuditOverflow),
	}
	if actions := stringSetRequest(ctx, plan.Audit, diags); actions != nil {
		mask := truenas.S3AuditMask(*actions)
		opts.Audit = &mask
	}
	return opts
}

func (r *S3BucketResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create S3Bucket start")

	var plan S3BucketResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	createReq := &truenas.S3BucketCreateRequest{
		S3BucketOptions: r.options(ctx, &plan, &resp.Diagnostics),
		Dataset:         flex.StringFromPointer(plan.Dataset),
		Layout:          flex.StringFromPointer(plan.Layout),
	}
	if resp.Diagnostics.HasError() {
		return
	}

	bucket, err := r.client.CreateS3Bucket(ctx, createReq)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Creating S3 Bucket",
			fmt.Sprintf("Could not create S3 bucket %q: %s", plan.Name.ValueString(), err),
		)
		return
	}

	r.mapResponseToModel(bucket, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	tflog.Trace(ctx, "Create S3Bucket success")
}

func (r *S3BucketResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read S3Bucket start")

	var state S3BucketResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 bucket ID must be numeric: %s", err))
		return
	}

	bucket, err := r.client.GetS3Bucket(ctx, id)
	if err != nil {
		if wsclient.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Error Reading S3 Bucket",
			fmt.Sprintf("Could not read S3 bucket %d: %s", id, err),
		)
		return
	}

	r.mapResponseToModel(bucket, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	tflog.Trace(ctx, "Read S3Bucket success")
}

func (r *S3BucketResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update S3Bucket start")

	var plan, state S3BucketResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 bucket ID must be numeric: %s", err))
		return
	}

	updateReq := &truenas.S3BucketUpdateRequest{S3BucketOptions: r.options(ctx, &plan, &resp.Diagnostics)}
	if resp.Diagnostics.HasError() {
		return
	}

	bucket, err := r.client.UpdateS3Bucket(ctx, id, updateReq)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Updating S3 Bucket",
			fmt.Sprintf("Could not update S3 bucket %d: %s", id, err),
		)
		return
	}

	r.mapResponseToModel(bucket, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	tflog.Trace(ctx, "Update S3Bucket success")
}

// Delete takes the bucket out of service. TrueNAS leaves the dataset and its
// objects where they are.
func (r *S3BucketResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete S3Bucket start")

	var state S3BucketResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithDeleteTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 bucket ID must be numeric: %s", err))
		return
	}

	if err := r.client.DeleteS3Bucket(ctx, id); err != nil {
		if wsclient.IsNotFound(err) {
			tflog.Trace(ctx, "Delete S3Bucket: already absent")
			return
		}
		resp.Diagnostics.AddError(
			"Error Deleting S3 Bucket",
			fmt.Sprintf("Could not delete S3 bucket %d: %s", id, err),
		)
		return
	}
	tflog.Trace(ctx, "Delete S3Bucket success")
}

func (r *S3BucketResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.Atoi(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 bucket ID must be numeric: %s", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// mapResponseToModel writes the server's view into the model.
func (r *S3BucketResource) mapResponseToModel(bucket *truenas.S3Bucket, model *S3BucketResourceModel) {
	model.ID = types.StringValue(strconv.Itoa(bucket.ID))
	model.Name = types.StringValue(bucket.Name)
	model.Dataset = types.StringValue(bucket.Dataset)
	model.Layout = types.StringValue(bucket.Layout)
	model.Enabled = types.BoolValue(bucket.Enabled)
	model.Owner = keepSameName(model.Owner, bucket.Owner)
	model.Grants = s3GrantsValue(bucket.Grants)
	model.PermissionsModel = types.StringValue(bucket.PermissionsModel)
	model.ObjectOwnership = types.StringValue(bucket.ObjectOwnership)
	model.Versioning = types.StringValue(bucket.Versioning)
	model.SnapshotVersions = stringSetValue(bucket.SnapshotVersions)
	model.SnapshotVersionsMax = types.Int64Value(int64(bucket.SnapshotVersionsMax))
	model.MultipartETag = types.StringValue(bucket.MultipartETag)
	model.ObjectLock = types.BoolValue(bucket.ObjectLock)
	model.ObjectLockDefaultMode = flex.StringPointerValue(bucket.ObjectLockDefaultMode)
	model.ObjectLockDefaultDays = flex.Int64PointerValue(bucket.ObjectLockDefaultDays)
	model.AuditOverflow = flex.StringPointerValue(bucket.AuditOverflow)
	model.Audit = types.SetNull(types.StringType)
	if bucket.Audit != nil {
		model.Audit = stringSetValue(bucket.Audit)
	}
}

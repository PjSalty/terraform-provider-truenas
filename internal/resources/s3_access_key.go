package resources

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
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

var (
	_ resource.Resource                   = &S3AccessKeyResource{}
	_ resource.ResourceWithImportState    = &S3AccessKeyResource{}
	_ resource.ResourceWithModifyPlan     = &S3AccessKeyResource{}
	_ resource.ResourceWithValidateConfig = &S3AccessKeyResource{}
)

// S3AccessKeyResource manages an access key of the S3 service, which TrueNAS
// added in 27.0.
type S3AccessKeyResource struct {
	client *wsclient.Client
}

// S3AccessKeyResourceModel describes the resource data model.
type S3AccessKeyResourceModel struct {
	ID            types.String   `tfsdk:"id"`
	Name          types.String   `tfsdk:"name"`
	Username      types.String   `tfsdk:"username"`
	AccessKey     types.String   `tfsdk:"access_key"`
	Secret        types.String   `tfsdk:"secret"`
	Enabled       types.Bool     `tfsdk:"enabled"`
	ExpiresAt     types.String   `tfsdk:"expires_at"`
	ManageBuckets types.Bool     `tfsdk:"manage_buckets"`
	Status        types.String   `tfsdk:"status"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

// NewS3AccessKeyResource returns a new S3AccessKeyResource factory.
func NewS3AccessKeyResource() resource.Resource {
	return &S3AccessKeyResource{}
}

func (r *S3AccessKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_access_key"
}

func (r *S3AccessKeyResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
		Description: "Manages an access key for the S3 service on TrueNAS SCALE. S3 clients sign their " +
			"requests with the key, and act as the account it belongs to. Requires TrueNAS 27.0 or newer.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The numeric ID of the access key record.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "A name for the key, unique among the S3 access keys.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 200),
				},
			},
			"username": schema.StringAttribute{
				Description: "The local or directory account the key belongs to. It cannot be root. " +
					"Changing it replaces the key.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"access_key": schema.StringAttribute{
				Description: "The access key ID, 16 to 128 uppercase letters and digits. TrueNAS generates " +
					"one when it is left out. Changing it replaces the key.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Z0-9]{16,128}$`),
						"must be 16 to 128 uppercase letters and digits"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"secret": schema.StringAttribute{
				Description: "The secret access key, 16 to 128 printable characters without spaces. TrueNAS " +
					"generates one when it is left out, and returns it only when the key is created, so " +
					"it is empty after an import. Changing it replaces the key.",
				Optional:  true,
				Computed:  true,
				Sensitive: true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^[\x21-\x7E]{16,128}$`),
						"must be 16 to 128 printable ASCII characters without spaces"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the key is accepted. Defaults to `true`.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"expires_at": schema.StringAttribute{
				Description: "When the key stops working, as an RFC 3339 time such as " +
					"`2030-01-31T00:00:00Z`. Left out, the key does not expire.",
				Optional: true,
			},
			"manage_buckets": schema.BoolAttribute{
				Description: "Whether an S3 client may create and delete buckets with this key. The account " +
					"needs the role to manage S3 shares for it. Defaults to `false`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"status": schema.StringAttribute{
				Description: "The state of the key: `ENABLED`, `DISABLED`, `EXPIRED`, `USER_MISSING` when " +
					"the account is gone, or `SECRET_LOST` when TrueNAS cannot read the stored secret.",
				Computed: true,
			},
		},
	}
}

func (r *S3AccessKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := fwresource.ConfigureClient(req, resp); ok {
		r.client = c
	}
}

// ValidateConfig refuses an expires_at that is not a time.
func (r *S3AccessKeyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var expiresAt types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("expires_at"), &expiresAt)...)
	if _, err := s3KeyExpiry(expiresAt); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "Invalid Expiry Time", err.Error())
	}
}

// ModifyPlan warns when the plan deletes the key, because clients that use it
// lose access.
func (r *S3AccessKeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planhelpers.WarnOnDestroy(ctx, req, resp, "truenas_s3_access_key")
}

// s3KeyExpiry is the request form of expires_at, nil for a key that does not
// expire.
func s3KeyExpiry(v types.String) (*truenas.Timestamp, error) {
	if v.IsNull() || v.IsUnknown() {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v.ValueString())
	if err != nil {
		return nil, fmt.Errorf("expires_at must be an RFC 3339 time such as 2030-01-31T00:00:00Z: %w", err)
	}
	return &truenas.Timestamp{Time: t}, nil
}

// keepSameTime is the state form of an expiry. The same instant can be
// written with several UTC offsets, so the text the configuration uses is
// kept while it still means what TrueNAS returned, to the second TrueNAS
// stores.
func keepSameTime(current types.String, t *truenas.Timestamp) types.String {
	if t == nil {
		return types.StringNull()
	}
	if known, err := s3KeyExpiry(current); err == nil && known != nil && known.Unix() == t.Unix() {
		return current
	}
	return types.StringValue(t.UTC().Format(time.RFC3339))
}

// keepSameName keeps the name the configuration uses when TrueNAS returns the
// same one in another case, which a directory service does.
func keepSameName(current types.String, name string) types.String {
	if strings.EqualFold(current.ValueString(), name) {
		return current
	}
	return types.StringValue(name)
}

func (r *S3AccessKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create S3AccessKey start")

	var plan S3AccessKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	expiresAt, err := s3KeyExpiry(plan.ExpiresAt)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "Invalid Expiry Time", err.Error())
		return
	}

	key, err := r.client.CreateS3AccessKey(ctx, &truenas.S3AccessKeyCreateRequest{
		Name:          plan.Name.ValueString(),
		Username:      plan.Username.ValueString(),
		AccessKey:     flex.StringFromPointer(plan.AccessKey),
		Secret:        flex.StringFromPointer(plan.Secret),
		Enabled:       plan.Enabled.ValueBool(),
		ExpiresAt:     expiresAt,
		ManageBuckets: plan.ManageBuckets.ValueBool(),
	})
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Creating S3 Access Key",
			fmt.Sprintf("Could not create S3 access key %q: %s", plan.Name.ValueString(), err),
		)
		return
	}

	r.mapResponseToModel(key, &plan)
	// The secret is in this answer and in no later one.
	plan.Secret = types.StringValue(key.Secret)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	tflog.Trace(ctx, "Create S3AccessKey success")
}

func (r *S3AccessKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read S3AccessKey start")

	var state S3AccessKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 access key ID must be numeric: %s", err))
		return
	}

	key, err := r.client.GetS3AccessKey(ctx, id)
	if err != nil {
		if wsclient.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Error Reading S3 Access Key",
			fmt.Sprintf("Could not read S3 access key %d: %s", id, err),
		)
		return
	}

	r.mapResponseToModel(key, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	tflog.Trace(ctx, "Read S3AccessKey success")
}

func (r *S3AccessKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update S3AccessKey start")

	var plan, state S3AccessKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 access key ID must be numeric: %s", err))
		return
	}

	expiresAt, err := s3KeyExpiry(plan.ExpiresAt)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "Invalid Expiry Time", err.Error())
		return
	}

	key, err := r.client.UpdateS3AccessKey(ctx, id, &truenas.S3AccessKeyUpdateRequest{
		Name:          plan.Name.ValueString(),
		Enabled:       plan.Enabled.ValueBool(),
		ExpiresAt:     expiresAt,
		ManageBuckets: plan.ManageBuckets.ValueBool(),
	})
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Updating S3 Access Key",
			fmt.Sprintf("Could not update S3 access key %d: %s", id, err),
		)
		return
	}

	r.mapResponseToModel(key, &plan)
	plan.Secret = state.Secret
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	tflog.Trace(ctx, "Update S3AccessKey success")
}

func (r *S3AccessKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete S3AccessKey start")

	var state S3AccessKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithDeleteTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 access key ID must be numeric: %s", err))
		return
	}

	if err := r.client.DeleteS3AccessKey(ctx, id); err != nil {
		// TrueNAS deletes the keys of a local user together with the user, so
		// the key is often gone already.
		if wsclient.IsNotFound(err) {
			tflog.Trace(ctx, "Delete S3AccessKey: already absent")
			return
		}
		resp.Diagnostics.AddError(
			"Error Deleting S3 Access Key",
			fmt.Sprintf("Could not delete S3 access key %d: %s", id, err),
		)
		return
	}
	tflog.Trace(ctx, "Delete S3AccessKey success")
}

func (r *S3AccessKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.Atoi(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("S3 access key ID must be numeric: %s", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// mapResponseToModel writes the server's view into the model. The secret is
// left alone: only the answer to a create has it.
func (r *S3AccessKeyResource) mapResponseToModel(key *truenas.S3AccessKey, model *S3AccessKeyResourceModel) {
	model.ID = types.StringValue(strconv.Itoa(key.ID))
	model.Name = types.StringValue(key.Name)
	// TrueNAS has no name to return once the account is gone. The status says
	// so; the state keeps the name it had.
	if key.Username != nil {
		model.Username = keepSameName(model.Username, *key.Username)
	}
	model.AccessKey = types.StringValue(key.AccessKey)
	model.Enabled = types.BoolValue(key.Enabled)
	model.ExpiresAt = keepSameTime(model.ExpiresAt, key.ExpiresAt)
	model.ManageBuckets = types.BoolValue(key.ManageBuckets)
	model.Status = types.StringValue(key.Status)
}

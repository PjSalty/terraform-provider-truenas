package resources

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/fwresource"
	"github.com/PjSalty/terraform-provider-truenas/internal/planhelpers"
	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/validators"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// dockerConfigSingletonID is the fixed identifier for truenas_docker_config.
// TrueNAS has exactly one apps service, so the ID is a constant.
const dockerConfigSingletonID = "docker_config"

var (
	_ resource.Resource                   = &DockerConfigResource{}
	_ resource.ResourceWithImportState    = &DockerConfigResource{}
	_ resource.ResourceWithModifyPlan     = &DockerConfigResource{}
	_ resource.ResourceWithValidateConfig = &DockerConfigResource{}
)

// DockerConfigResource manages the configuration of the apps service.
type DockerConfigResource struct {
	client *wsclient.Client
}

// DockerConfigResourceModel describes the resource data model.
type DockerConfigResourceModel struct {
	ID                  types.String   `tfsdk:"id"`
	Pool                types.String   `tfsdk:"pool"`
	MigrateApplications types.Bool     `tfsdk:"migrate_applications"`
	EnableImageUpdates  types.Bool     `tfsdk:"enable_image_updates"`
	AddressPools        types.List     `tfsdk:"address_pools"`
	CIDRv6              types.String   `tfsdk:"cidr_v6"`
	RegistryMirrors     types.List     `tfsdk:"registry_mirrors"`
	NVIDIA              types.Bool     `tfsdk:"nvidia"`
	Timeouts            timeouts.Value `tfsdk:"timeouts"`
}

// DockerAddressPoolModel is one entry of address_pools.
type DockerAddressPoolModel struct {
	Base types.String `tfsdk:"base"`
	Size types.Int64  `tfsdk:"size"`
}

// DockerRegistryMirrorModel is one entry of registry_mirrors.
type DockerRegistryMirrorModel struct {
	URL      types.String `tfsdk:"url"`
	Insecure types.Bool   `tfsdk:"insecure"`
}

var (
	dockerAddressPoolType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"base": types.StringType, "size": types.Int64Type,
	}}
	dockerRegistryMirrorType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"url": types.StringType, "insecure": types.BoolType,
	}}
)

// NewDockerConfigResource returns a new DockerConfigResource factory.
func NewDockerConfigResource() resource.Resource {
	return &DockerConfigResource{}
}

func (r *DockerConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_docker_config"
}

func (r *DockerConfigResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepString := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepBool := []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}
	keepList := []planmodifier.List{listplanmodifier.UseStateForUnknown()}
	// TrueNAS takes an address without a prefix length for a network of one
	// address, and refuses that.
	network := []validator.String{
		validators.IPOrCIDR(),
		stringvalidator.RegexMatches(regexp.MustCompile(`/`), "must have a prefix length, as in 172.17.0.0/12"),
	}

	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
		Description: "Manages the apps service on TrueNAS SCALE: the pool apps run on, their networks, and the " +
			"registries their images come from. Singleton resource. A setting that is not configured keeps the " +
			"value it has.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Always docker_config.",
				Computed:      true,
				PlanModifiers: keepString,
			},
			"pool": schema.StringAttribute{
				Description: "The pool that apps and their data are on. An empty string turns the apps service off. " +
					"Changing it stops every app.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keepString,
			},
			"migrate_applications": schema.BoolAttribute{
				Description: "Move the apps along when pool changes to another pool. Without it they stay on the " +
					"old pool, and the new one starts without apps.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"enable_image_updates": schema.BoolAttribute{
				Description:   "Check for newer images of the apps.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keepBool,
			},
			"address_pools": schema.ListNestedAttribute{
				Description: "The address ranges that the networks of apps are taken from. They must not overlap with " +
					"a network TrueNAS is in. A change restarts docker and redeploys every running app.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.List{listvalidator.SizeAtLeast(1)},
				PlanModifiers: keepList,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"base": schema.StringAttribute{
						Description: "The range in CIDR notation, such as 172.17.0.0/12.",
						Required:    true,
						Validators:  network,
					},
					"size": schema.Int64Attribute{
						Description: "The prefix length of each network taken from the range, such as 24.",
						Required:    true,
						Validators:  []validator.Int64{int64validator.Between(1, 128)},
					},
				}},
			},
			"cidr_v6": schema.StringAttribute{
				Description: "The IPv6 network of docker's default bridge, such as fdd0::/64. A change restarts docker " +
					"and redeploys every running app.",
				Optional:      true,
				Computed:      true,
				Validators:    network,
				PlanModifiers: keepString,
			},
			"registry_mirrors": schema.ListNestedAttribute{
				Description: "Mirrors that docker pulls images through, in the order it tries them. An empty list " +
					"removes them all. A change restarts docker.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keepList,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"url": schema.StringAttribute{
						Description: "The URL of the mirror.",
						Required:    true,
						Validators: []validator.String{
							stringvalidator.RegexMatches(regexp.MustCompile(`^https?://[^/]`), "must start with http:// or https://"),
						},
					},
					"insecure": schema.BoolAttribute{
						Description: "Accept plain HTTP, and a certificate that cannot be verified. It must be true for " +
							"an http:// URL.",
						Optional: true,
						Computed: true,
						Default:  booldefault.StaticBool(false),
					},
				}},
			},
			"nvidia": schema.BoolAttribute{
				Description: "Let apps use an NVIDIA GPU. For TrueNAS 25.10 only: 27.0 moved the setting to the nvidia " +
					"argument of truenas_system_advanced, and this one is null there.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keepBool,
			},
		},
	}
}

func (r *DockerConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := fwresource.ConfigureClient(req, resp); ok {
		r.client = c
	}
}

// ValidateConfig finds a plain HTTP mirror that is not marked as insecure,
// which TrueNAS refuses.
func (r *DockerConfigResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var mirrors types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("registry_mirrors"), &mirrors)...)
	for i, element := range mirrors.Elements() {
		// A mirror that is not known yet has no attributes, which ends here.
		mirror, _ := element.(types.Object)
		address, _ := mirror.Attributes()["url"].(types.String)
		insecure, _ := mirror.Attributes()["insecure"].(types.Bool)
		if strings.HasPrefix(address.ValueString(), "http://") && !insecure.IsUnknown() && !insecure.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root("registry_mirrors").AtListIndex(i), "Invalid Registry Mirror",
				fmt.Sprintf("%s uses plain HTTP, so it needs insecure = true.", address.ValueString()))
		}
	}
}

// ModifyPlan says what happens to the apps when they lose their pool.
func (r *DockerConfigResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state DockerConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	from, to := state.Pool.ValueString(), plan.Pool
	if from == "" || to.IsUnknown() || to.ValueString() == from {
		return
	}
	if to.ValueString() != "" && plan.MigrateApplications.ValueBool() {
		return
	}
	resp.Diagnostics.AddAttributeWarning(path.Root("pool"), "Apps stay on their old pool",
		fmt.Sprintf("TrueNAS stops every app and leaves them on pool %q. They cannot run until pool is %q again, and "+
			"then they have to be started. To move them to another pool, set migrate_applications = true.", from, from))
}

// samePrefix reports whether two networks are the same in another spelling:
// TrueNAS writes fdd0::/48 for FDD0:0::/48.
func samePrefix(a, b string) bool {
	pa, errA := netip.ParsePrefix(a)
	pb, errB := netip.ParsePrefix(b)
	return errA == nil && errB == nil && pa == pb
}

func sameAddressPools(a, b []truenas.DockerAddressPool) bool {
	return slices.EqualFunc(a, b, func(x, y truenas.DockerAddressPool) bool {
		return x.Size == y.Size && samePrefix(x.Base, y.Base)
	})
}

// canonicalURL writes a URL the way TrueNAS stores it: the host in lower case,
// without the default port, and with a path of at least "/".
func canonicalURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Host = strings.ToLower(u.Host)
	u.Host = strings.TrimSuffix(u.Host, map[string]string{"http": ":80", "https": ":443"}[u.Scheme])
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

// sameMirrors reports whether TrueNAS already has the wanted mirrors. One that
// keeps two lists has lost the order between secure and insecure mirrors.
func sameMirrors(current *truenas.DockerConfig, want []truenas.DockerRegistryMirror) bool {
	if current.SplitMirrors {
		position := func(m truenas.DockerRegistryMirror) int {
			if m.Insecure {
				return 0
			}
			return 1
		}
		want = slices.Clone(want)
		slices.SortStableFunc(want, func(x, y truenas.DockerRegistryMirror) int { return position(x) - position(y) })
	}
	return slices.EqualFunc(current.RegistryMirrors, want, func(x, y truenas.DockerRegistryMirror) bool {
		return x.Insecure == y.Insecure && canonicalURL(x.URL) == canonicalURL(y.URL)
	})
}

// addressPools is the request form of address_pools, nil when it is not known.
func (m *DockerConfigResourceModel) addressPools(ctx context.Context, diags *diag.Diagnostics) []truenas.DockerAddressPool {
	if m.AddressPools.IsNull() || m.AddressPools.IsUnknown() {
		return nil
	}
	var models []DockerAddressPoolModel
	diags.Append(m.AddressPools.ElementsAs(ctx, &models, false)...)
	pools := make([]truenas.DockerAddressPool, 0, len(models))
	for _, p := range models {
		pools = append(pools, truenas.DockerAddressPool{Base: p.Base.ValueString(), Size: int(p.Size.ValueInt64())})
	}
	return pools
}

// registryMirrors is the request form of registry_mirrors, nil when it is not
// known.
func (m *DockerConfigResourceModel) registryMirrors(ctx context.Context, diags *diag.Diagnostics) []truenas.DockerRegistryMirror {
	if m.RegistryMirrors.IsNull() || m.RegistryMirrors.IsUnknown() {
		return nil
	}
	var models []DockerRegistryMirrorModel
	diags.Append(m.RegistryMirrors.ElementsAs(ctx, &models, false)...)
	mirrors := make([]truenas.DockerRegistryMirror, 0, len(models))
	for _, r := range models {
		mirrors = append(mirrors, truenas.DockerRegistryMirror{URL: r.URL.ValueString(), Insecure: r.Insecure.ValueBool()})
	}
	return mirrors
}

// changes is the request for what the plan has different from TrueNAS. It must
// hold nothing else: TrueNAS takes any address_pools for a change, even the
// ones it has, and then restarts docker and redeploys every app.
func (m *DockerConfigResourceModel) changes(ctx context.Context, current *truenas.DockerConfig, diags *diag.Diagnostics) (req truenas.DockerConfigUpdateRequest, changed bool) {
	if from, to := valueOrZero(current.Pool), m.Pool.ValueString(); !m.Pool.IsUnknown() && to != from {
		req.Pool = nullIfEmpty(m.Pool)
		// TrueNAS refuses a migration that has nowhere to come from or to go.
		req.MigrateApplications = m.MigrateApplications.ValueBool() && from != "" && to != ""
		changed = true
	}
	if !m.EnableImageUpdates.IsUnknown() && m.EnableImageUpdates.ValueBool() != current.EnableImageUpdates {
		req.EnableImageUpdates = m.EnableImageUpdates.ValueBoolPointer()
		changed = true
	}
	if pools := m.addressPools(ctx, diags); pools != nil && !sameAddressPools(current.AddressPools, pools) {
		req.AddressPools = pools
		changed = true
	}
	if !m.CIDRv6.IsUnknown() && !samePrefix(current.CIDRv6, m.CIDRv6.ValueString()) {
		req.CIDRv6 = m.CIDRv6.ValueStringPointer()
		changed = true
	}
	if mirrors := m.registryMirrors(ctx, diags); mirrors != nil && !sameMirrors(current, mirrors) {
		req.RegistryMirrors = mirrors
		changed = true
	}
	if !m.NVIDIA.IsUnknown() && !m.NVIDIA.Equal(types.BoolPointerValue(current.NVIDIA)) {
		req.NVIDIA = m.NVIDIA.ValueBoolPointer()
		changed = true
	}
	return req, changed
}

// read takes over what TrueNAS stores. A network or URL that TrueNAS only
// spells differently keeps the spelling of the configuration.
func (m *DockerConfigResourceModel) read(ctx context.Context, cfg *truenas.DockerConfig, diags *diag.Diagnostics) {
	m.ID = types.StringValue(dockerConfigSingletonID)
	m.Pool = types.StringValue(valueOrZero(cfg.Pool))
	m.MigrateApplications = types.BoolValue(m.MigrateApplications.ValueBool())
	m.EnableImageUpdates = types.BoolValue(cfg.EnableImageUpdates)
	m.NVIDIA = types.BoolPointerValue(cfg.NVIDIA)
	if !samePrefix(m.CIDRv6.ValueString(), cfg.CIDRv6) {
		m.CIDRv6 = types.StringValue(cfg.CIDRv6)
	}
	if pools := m.addressPools(ctx, diags); pools == nil || !sameAddressPools(cfg.AddressPools, pools) {
		values := make([]attr.Value, 0, len(cfg.AddressPools))
		for _, p := range cfg.AddressPools {
			values = append(values, types.ObjectValueMust(dockerAddressPoolType.AttrTypes, map[string]attr.Value{
				"base": types.StringValue(p.Base), "size": types.Int64Value(int64(p.Size)),
			}))
		}
		m.AddressPools = types.ListValueMust(dockerAddressPoolType, values)
	}
	if mirrors := m.registryMirrors(ctx, diags); mirrors == nil || !sameMirrors(cfg, mirrors) {
		values := make([]attr.Value, 0, len(cfg.RegistryMirrors))
		for _, r := range cfg.RegistryMirrors {
			values = append(values, types.ObjectValueMust(dockerRegistryMirrorType.AttrTypes, map[string]attr.Value{
				"url": types.StringValue(r.URL), "insecure": types.BoolValue(r.Insecure),
			}))
		}
		m.RegistryMirrors = types.ListValueMust(dockerRegistryMirrorType, values)
	}
}

// apply brings TrueNAS to the plan and puts the result in the model.
func (r *DockerConfigResource) apply(ctx context.Context, plan *DockerConfigResourceModel, summary string, diags *diag.Diagnostics) {
	cfg, err := r.client.GetDockerConfig(ctx)
	if err != nil {
		diags.AddError(summary, err.Error())
		return
	}
	req, changed := plan.changes(ctx, cfg, diags)
	if diags.HasError() {
		return
	}
	if changed {
		if cfg, err = r.client.UpdateDockerConfig(ctx, &req); err != nil {
			diags.AddError(summary, err.Error())
			return
		}
	}
	plan.read(ctx, cfg, diags)
}

func (r *DockerConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create DockerConfig start")

	var plan DockerConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	r.apply(ctx, &plan, "Error Creating Docker Config", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	tflog.Trace(ctx, "Create DockerConfig success")
}

func (r *DockerConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read DockerConfig start")

	var state DockerConfigResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	cfg, err := r.client.GetDockerConfig(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Docker Config", err.Error())
		return
	}

	state.read(ctx, cfg, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	tflog.Trace(ctx, "Read DockerConfig success")
}

func (r *DockerConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update DockerConfig start")

	var plan DockerConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	r.apply(ctx, &plan, "Error Updating Docker Config", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	tflog.Trace(ctx, "Update DockerConfig success")
}

// Delete is a no-op. The configuration is a singleton that always exists, and
// putting the defaults back would stop every app.
func (r *DockerConfigResource) Delete(ctx context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete DockerConfig: no-op, singleton config is not removable")
}

func (r *DockerConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != dockerConfigSingletonID {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("truenas_docker_config is a singleton; the import ID must be %q, got %q", dockerConfigSingletonID, req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

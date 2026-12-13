package resources

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/fwresource"
	"github.com/PjSalty/terraform-provider-truenas/internal/planhelpers"
	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

var (
	_ resource.Resource                = &NTPServerResource{}
	_ resource.ResourceWithImportState = &NTPServerResource{}
	_ resource.ResourceWithModifyPlan  = &NTPServerResource{}
)

// ntsMaxPoll is the highest maxpoll TrueNAS takes with NTS, 2^21 seconds. The
// keys are renewed every four weeks, and a server polled less often than that
// would only ever renew them.
const ntsMaxPoll = 21

// NTPServerResource manages a time server.
type NTPServerResource struct {
	client *wsclient.Client
}

// NTPServerResourceModel describes the resource data model.
type NTPServerResourceModel struct {
	ID       types.String   `tfsdk:"id"`
	Address  types.String   `tfsdk:"address"`
	Burst    types.Bool     `tfsdk:"burst"`
	IBurst   types.Bool     `tfsdk:"iburst"`
	Prefer   types.Bool     `tfsdk:"prefer"`
	MinPoll  types.Int64    `tfsdk:"minpoll"`
	MaxPoll  types.Int64    `tfsdk:"maxpoll"`
	NTS      types.Bool     `tfsdk:"nts"`
	Force    types.Bool     `tfsdk:"force"`
	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

// NewNTPServerResource returns a new NTPServerResource factory.
func NewNTPServerResource() resource.Resource {
	return &NTPServerResource{}
}

func (r *NTPServerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ntp_server"
}

func (r *NTPServerResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	flag := func(description string, def bool) schema.BoolAttribute {
		return schema.BoolAttribute{
			Description: description,
			Optional:    true,
			Computed:    true,
			Default:     booldefault.StaticBool(def),
		}
	}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
		Description: "Manages a time server that TrueNAS SCALE sets its clock from.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The numeric ID of the time server.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"address": schema.StringAttribute{
				Description: "The hostname or IP address of the server.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 120),
					stringvalidator.RegexMatches(regexp.MustCompile(`^\S+$`), "must not contain spaces"),
				},
			},
			"burst":  flag("Send a burst of packets when the server is reachable.", false),
			"iburst": flag("Send a burst of packets when the server is unreachable.", true),
			"prefer": flag("Prefer this server over the others.", false),
			"minpoll": schema.Int64Attribute{
				Description: "The shortest time between two requests, as a power of two in seconds: 6 is 64 seconds.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(6),
			},
			"maxpoll": schema.Int64Attribute{
				Description: "The longest time between two requests, as a power of two in seconds: 10 is 1024 " +
					"seconds. It must be higher than minpoll, and at most 21 with nts.",
				Optional: true,
				Computed: true,
				Default:  int64default.StaticInt64(10),
			},
			"nts": flag("Authenticate the server with Network Time Security. As soon as one server uses it, "+
				"TrueNAS ignores every server without it. Requires TrueNAS 27.0 or newer.", false),
			"force": flag("Save the server without checking that it answers.", false),
		},
	}
}

func (r *NTPServerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := fwresource.ConfigureClient(req, resp); ok {
		r.client = c
	}
}

// ModifyPlan applies the two rules TrueNAS has for maxpoll. It looks at the
// plan, not the configuration, because the defaults count as well.
func (r *NTPServerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planhelpers.WarnOnDestroy(ctx, req, resp, "truenas_ntp_server")
	if req.Plan.Raw.IsNull() {
		return
	}

	var plan NTPServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if plan.MaxPoll.IsUnknown() {
		return
	}
	if !plan.MinPoll.IsUnknown() && plan.MaxPoll.ValueInt64() <= plan.MinPoll.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("maxpoll"), "Invalid Poll Interval",
			fmt.Sprintf("maxpoll (%d) must be higher than minpoll (%d).",
				plan.MaxPoll.ValueInt64(), plan.MinPoll.ValueInt64()))
	}
	if plan.NTS.ValueBool() && plan.MaxPoll.ValueInt64() > ntsMaxPoll {
		resp.Diagnostics.AddAttributeError(path.Root("maxpoll"), "Invalid Poll Interval",
			fmt.Sprintf("maxpoll can be at most %d when nts is true.", ntsMaxPoll))
	}
}

// request is the create and the update call for a plan. nts is sent only when
// it is on or was on, because a server before 27.0 refuses the key.
func (m *NTPServerResourceModel) request(hadNTS bool) *truenas.NTPServerRequest {
	req := &truenas.NTPServerRequest{
		Address: m.Address.ValueString(),
		Burst:   m.Burst.ValueBool(),
		IBurst:  m.IBurst.ValueBool(),
		Prefer:  m.Prefer.ValueBool(),
		MinPoll: m.MinPoll.ValueInt64(),
		MaxPoll: m.MaxPoll.ValueInt64(),
		Force:   m.Force.ValueBool(),
	}
	if hadNTS || m.NTS.ValueBool() {
		req.NTS = m.NTS.ValueBoolPointer()
	}
	return req
}

// read takes over what TrueNAS stores. It does not store force.
func (m *NTPServerResourceModel) read(server *truenas.NTPServer) {
	m.ID = types.StringValue(strconv.Itoa(server.ID))
	m.Address = types.StringValue(server.Address)
	m.Burst = types.BoolValue(server.Burst)
	m.IBurst = types.BoolValue(server.IBurst)
	m.Prefer = types.BoolValue(server.Prefer)
	m.MinPoll = types.Int64Value(server.MinPoll)
	m.MaxPoll = types.Int64Value(server.MaxPoll)
	m.NTS = types.BoolValue(server.NTS)
	m.Force = types.BoolValue(m.Force.ValueBool())
}

func (r *NTPServerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	tflog.Trace(ctx, "Create NTPServer start")

	var plan NTPServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	server, err := r.client.CreateNTPServer(ctx, plan.request(false))
	if err != nil {
		resp.Diagnostics.AddError("Error Creating NTP Server",
			fmt.Sprintf("Could not create NTP server %q: %s", plan.Address.ValueString(), err))
		return
	}

	plan.read(server)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	tflog.Trace(ctx, "Create NTPServer success")
}

func (r *NTPServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	tflog.Trace(ctx, "Read NTPServer start")

	var state NTPServerResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithReadTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Could not parse NTP server ID: %s", err))
		return
	}

	server, err := r.client.GetNTPServer(ctx, id)
	if err != nil {
		if wsclient.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading NTP Server",
			fmt.Sprintf("Could not read NTP server %d: %s", id, err))
		return
	}

	state.read(server)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	tflog.Trace(ctx, "Read NTPServer success")
}

func (r *NTPServerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	tflog.Trace(ctx, "Update NTPServer start")

	var plan, state NTPServerResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithUpdateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Could not parse NTP server ID: %s", err))
		return
	}

	server, err := r.client.UpdateNTPServer(ctx, id, plan.request(state.NTS.ValueBool()))
	if err != nil {
		resp.Diagnostics.AddError("Error Updating NTP Server",
			fmt.Sprintf("Could not update NTP server %d: %s", id, err))
		return
	}

	plan.read(server)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	tflog.Trace(ctx, "Update NTPServer success")
}

func (r *NTPServerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "Delete NTPServer start")

	var state NTPServerResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := planhelpers.WithDeleteTimeout(ctx, state.Timeouts, &resp.Diagnostics)
	defer cancel()

	id, err := strconv.Atoi(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("Could not parse NTP server ID: %s", err))
		return
	}

	if err := r.client.DeleteNTPServer(ctx, id); err != nil {
		if wsclient.IsNotFound(err) {
			tflog.Warn(ctx, "NTP server already deleted, removing from state", map[string]interface{}{"id": id})
			return
		}
		resp.Diagnostics.AddError("Error Deleting NTP Server",
			fmt.Sprintf("Could not delete NTP server %d: %s", id, err))
		return
	}
	tflog.Trace(ctx, "Delete NTPServer success")
}

func (r *NTPServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.Atoi(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid ID", fmt.Sprintf("NTP server ID must be numeric: %s", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

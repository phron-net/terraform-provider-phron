package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*ipv4AddressResource)(nil)
	_ resource.ResourceWithConfigure   = (*ipv4AddressResource)(nil)
	_ resource.ResourceWithImportState = (*ipv4AddressResource)(nil)
)

// NewIPv4AddressResource returns the phron_ipv4_address resource.
func NewIPv4AddressResource() resource.Resource { return &ipv4AddressResource{} }

type ipv4AddressResource struct {
	clients *Clients
}

type ipv4AddressModel struct {
	ID          types.String `tfsdk:"id"`
	Location    types.String `tfsdk:"location"`
	WorkspaceID types.String `tfsdk:"workspace_id"`
	Fresh       types.Bool   `tfsdk:"fresh"`
	ServerID    types.String `tfsdk:"server_id"`
	ReverseDNS  types.String `tfsdk:"reverse_dns"`
	Address     types.String `tfsdk:"address"`
	IsMain      types.Bool   `tfsdk:"is_main"`
	State       types.String `tfsdk:"state"`
}

func (r *ipv4AddressResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ipv4_address"
}

func (r *ipv4AddressResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A public IPv4 address that a Workspace holds in one Location, billed for every hour it is held, attached or not. " +
			"While it is attached to a Server (server_id) it is that Server's IPv4 address: the Server is reachable on it on every port its firewall allows, and it sends its IPv4 traffic from it. " +
			"Attaching, detaching and moving an address is done in place, without replacing the resource. Destroying the resource detaches the address and deletes it: a deleted address cannot be got back, and Phron may give it to another customer.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The IPv4 Address id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"location": schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				Description:   "The Location id the address is bought in, for good, for example \"fsn1\" or \"hel1\" (see the phron_locations data source). Only Servers of this Location can take the address. Changing it replaces the address.",
				PlanModifiers: replace,
			},
			"workspace_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				Description:   "The Workspace that holds the address, for good. Leave it out for the Organization's default Workspace. The address attaches only to a Server of this Workspace. Changing it replaces the address.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"fresh": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Ask for a fresh address instead of the one the Workspace's Organization would get back first (its most recently deleted address in the Location, see the Recently deleted list of the IPv4 page). " +
					"The fresh address costs the one-time switch fee, once, and the one given up leaves the Organization's pool for good. With nothing to give up the address is a plain purchase and costs nothing. Set at creation only: changing it replaces the address, which is bought again.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"server_id": schema.StringAttribute{
				Optional:   true,
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
				Description: "The Server the address is attached to: a Server of the same Workspace and Location. Leave it out, or set it to null, while the address is not attached. " +
					"Setting, changing or removing it attaches, moves or detaches the address in place; a Server that is locked or failed refuses the change. " +
					"The first address attached to a Server is its main IPv4, and when the main one is detached the next attached address becomes main. The Server takes an attached address at its next restart.",
			},
			"reverse_dns": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{reverseDNSValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description: "The reverse DNS name (PTR record) of the address, for example \"mail.example.com\": a host name of dot-separated labels of 1 to 63 ASCII letters, digits and hyphens, at most 253 characters, not an IP address; one trailing dot is allowed and ignored. " +
					"Leave it out, or set it to \"\", for no name: the provider's default name applies. " +
					"Mail servers need a name that matches their forward DNS record. A new name can take a few minutes to show everywhere, since resolvers cache answers. Your organization can change reverse DNS names five times an hour, IPv6 and IPv4 names together; a further change fails with a message that says how many minutes to wait.",
			},
			"address": schema.StringAttribute{
				Computed:      true,
				Description:   "The IPv4 address in dotted form, for example \"203.0.113.10\".",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"is_main": schema.BoolAttribute{
				Computed:    true,
				Description: "True while the address is its Server's main IPv4 (the source of the Server's IPv4 traffic). False while it is not attached.",
			},
			"state": schema.StringAttribute{
				Computed:      true,
				Description:   "\"held\" while the address can be attached, or \"retired\" while Phron keeps it back, for example because its Server was quarantined. A retired address cannot be attached until Phron returns it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *ipv4AddressResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

// applyIPv4Address copies the address the API reports into the model. The reverse DNS name keeps the configured
// spelling when the API stores the same name (see readIPv4ReverseDNS).
func applyIPv4Address(m *ipv4AddressModel, a *phronv1.Ipv4Address) {
	m.ID = types.StringValue(a.GetId())
	m.Location = types.StringValue(a.GetLocation())
	m.WorkspaceID = types.StringValue(a.GetWorkspaceId())
	m.Address = types.StringValue(a.GetAddress())
	m.IsMain = types.BoolValue(a.GetMain())
	m.State = types.StringValue(enumWord("IPV4_ADDRESS_STATE_", a.GetState().String()))
	if sid := a.GetServerId(); sid != "" {
		m.ServerID = types.StringValue(sid)
	} else {
		m.ServerID = types.StringNull()
	}
	m.ReverseDNS = readIPv4ReverseDNS(m.ReverseDNS, a.GetReverseDns())
}

// readIPv4ReverseDNS is the reverse DNS value to keep in state: the configured spelling when the API stores the same
// name (a trailing dot, surrounding spaces, "" for none), else the name the API reports. A "" that Create or Update
// saw only in an intermediate answer is replaced by the name the step then sets, so it never sticks.
func readIPv4ReverseDNS(have types.String, reported string) types.String {
	if !have.IsNull() && !have.IsUnknown() && normalizeReverseDNS(have.ValueString()) == reported {
		return have
	}
	return types.StringValue(reported)
}

// doRead reads the address; gone is true when the API no longer has it.
func (r *ipv4AddressResource) doRead(ctx context.Context, m *ipv4AddressModel) (gone bool, err error) {
	res, err := r.clients.Server.GetIpv4Address(ctx, connect.NewRequest(&phronv1.GetIpv4AddressRequest{Ipv4AddressId: m.ID.ValueString()}))
	if err != nil {
		if isNotFound(err) {
			return true, nil
		}
		return false, err
	}
	applyIPv4Address(m, res.Msg.GetIpv4Address())
	return false, nil
}

func (r *ipv4AddressResource) attach(ctx context.Context, id, serverID string) (*phronv1.Ipv4Address, error) {
	var a *phronv1.Ipv4Address
	err := retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.AttachIpv4Address(ctx, connect.NewRequest(&phronv1.AttachIpv4AddressRequest{Ipv4AddressId: id, ServerId: serverID}))
		if err != nil {
			return err
		}
		a = res.Msg.GetIpv4Address()
		return nil
	})
	return a, err
}

func (r *ipv4AddressResource) detach(ctx context.Context, id string) (*phronv1.Ipv4Address, error) {
	var a *phronv1.Ipv4Address
	err := retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.DetachIpv4Address(ctx, connect.NewRequest(&phronv1.DetachIpv4AddressRequest{Ipv4AddressId: id}))
		if err != nil {
			return err
		}
		a = res.Msg.GetIpv4Address()
		return nil
	})
	return a, err
}

func (r *ipv4AddressResource) setReverseDNS(ctx context.Context, id, name string) (*phronv1.Ipv4Address, error) {
	var a *phronv1.Ipv4Address
	err := retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.SetIpv4AddressReverseDns(ctx, connect.NewRequest(&phronv1.SetIpv4AddressReverseDnsRequest{Ipv4AddressId: id, ReverseDns: name}))
		if err != nil {
			return err
		}
		a = res.Msg.GetIpv4Address()
		return nil
	})
	return a, err
}

// hasValue reports a value the plan knows and that is set.
func hasValue(s types.String) bool { return !s.IsNull() && !s.IsUnknown() && s.ValueString() != "" }

func (r *ipv4AddressResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ipv4AddressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	requestID, err := newRequestID()
	if err != nil {
		addErr(&resp.Diagnostics, "Buying the IPv4 Address failed", err)
		return
	}
	var bought *phronv1.Ipv4Address
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.CreateIpv4Address(ctx, connect.NewRequest(&phronv1.CreateIpv4AddressRequest{
			Location:    m.Location.ValueString(),
			WorkspaceId: m.WorkspaceID.ValueString(),
			RequestId:   requestID,
			Fresh:       m.Fresh.ValueBool(),
		}))
		if err != nil {
			return err
		}
		bought = res.Msg.GetIpv4Address()
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Buying the IPv4 Address failed", err)
		return
	}
	// What the plan asks for beyond the purchase: the API's answer below overwrites the model's server and name.
	wantServer, wantName := m.ServerID, m.ReverseDNS
	applyIPv4Address(&m, bought)

	// The address is held and billed from here on: it is saved before the attach and the reverse DNS name, so a
	// failed step leaves it in state and the next apply continues with it instead of buying another.
	m.ServerID = types.StringNull()
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !wantServer.IsNull() && !wantServer.IsUnknown() {
		a, err := r.attach(ctx, m.ID.ValueString(), wantServer.ValueString())
		if err != nil {
			addErr(&resp.Diagnostics, "Attaching the IPv4 Address failed", err)
			return
		}
		applyIPv4Address(&m, a)
	}
	if hasValue(wantName) {
		a, err := r.setReverseDNS(ctx, m.ID.ValueString(), wantName.ValueString())
		if err != nil {
			addErr(&resp.Diagnostics, "Setting the reverse DNS name failed", err)
			return
		}
		applyIPv4Address(&m, a)
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

func (r *ipv4AddressResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ipv4AddressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the IPv4 Address failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update moves the address between Servers (a detach, then an attach, both in place) and sets its reverse DNS name.
// A step that fails leaves the state at what the API now reports, so the next plan shows the rest.
func (r *ipv4AddressResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior ipv4AddressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := prior.ID.ValueString()
	m := prior
	fail := func(summary string, err error) {
		addErr(&resp.Diagnostics, summary, err)
		saveAfterFailedUpdate(ctx, &resp.State, m, refreshWith(r.doRead), &resp.Diagnostics)
	}

	if !plan.ServerID.Equal(prior.ServerID) {
		if !prior.ServerID.IsNull() {
			a, err := r.detach(ctx, id)
			if err != nil {
				fail("Detaching the IPv4 Address failed", err)
				return
			}
			applyIPv4Address(&m, a)
		}
		if hasValue(plan.ServerID) {
			a, err := r.attach(ctx, id, plan.ServerID.ValueString())
			if err != nil {
				fail("Attaching the IPv4 Address failed", err)
				return
			}
			applyIPv4Address(&m, a)
		}
	}
	if !plan.ReverseDNS.IsUnknown() && !plan.ReverseDNS.IsNull() && plan.ReverseDNS.ValueString() != prior.ReverseDNS.ValueString() {
		a, err := r.setReverseDNS(ctx, id, plan.ReverseDNS.ValueString())
		if err != nil {
			fail("Setting the reverse DNS name failed", err)
			return
		}
		applyIPv4Address(&m, a)
	}
	// The plan's spelling of the name is what the configuration says; applyIPv4Address keeps it when the API agrees.
	if !plan.ReverseDNS.IsUnknown() && !plan.ReverseDNS.IsNull() {
		m.ReverseDNS = plan.ReverseDNS
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

func (r *ipv4AddressResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ipv4AddressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	// The API refuses to delete an attached address, so it is detached first.
	if !m.ServerID.IsNull() && !m.ServerID.IsUnknown() {
		if _, err := r.detach(ctx, id); err != nil && !isNotFound(err) {
			addErr(&resp.Diagnostics, "Detaching the IPv4 Address before deleting it failed", err)
			return
		}
	}
	_, err := r.clients.Server.DeleteIpv4Address(ctx, connect.NewRequest(&phronv1.DeleteIpv4AddressRequest{Ipv4AddressId: id}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Deleting the IPv4 Address failed", err)
	}
}

func (r *ipv4AddressResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ipv4AddressAddresses is a Server's attached addresses as the list attribute ipv4_addresses holds them, main first.
func ipv4AddressAddresses(as []*phronv1.Ipv4Address) types.List {
	out := make([]attr.Value, 0, len(as))
	for _, a := range as {
		out = append(out, types.StringValue(a.GetAddress()))
	}
	return types.ListValueMust(types.StringType, out)
}

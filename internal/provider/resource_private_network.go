package provider

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.Resource                = (*privateNetworkResource)(nil)
	_ resource.ResourceWithConfigure   = (*privateNetworkResource)(nil)
	_ resource.ResourceWithImportState = (*privateNetworkResource)(nil)
)

// NewPrivateNetworkResource returns the phron_private_network resource.
func NewPrivateNetworkResource() resource.Resource { return &privateNetworkResource{} }

type privateNetworkResource struct {
	clients *Clients
}

type privateNetworkModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	WorkspaceID types.String `tfsdk:"workspace_id"`
	Location    types.String `tfsdk:"location"`
	IPv4CIDR    types.String `tfsdk:"ipv4_cidr"`
	IPv6        types.Bool   `tfsdk:"ipv6"`
	IPv6CIDR    types.String `tfsdk:"ipv6_cidr"`
	State       types.String `tfsdk:"state"`
	CreatedAt   types.String `tfsdk:"created_at"`
}

// privateNetworkTimeout is how long a create or delete waits for the platform.
var privateNetworkTimeout = 10 * time.Minute

func (r *privateNetworkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_private_network"
}

func (r *privateNetworkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Private Network: a layer 2 network with its own address range between Servers of one Workspace in one Location, which Sandboxes of the same Workspace and Location can be attached to as well. " +
			"A Server attached to it (`private_network_ids` of phron_server) has a second network interface on it, reachable only from what else is attached to the network: its other Servers and Sandboxes; " +
			"the public interface stays the Server's only route out. There is no charge for a Private Network. Creating it waits until it is ready; destroying it needs every Server detached, and every Sandbox detached or deleted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Private Network id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "The name, 1 to 63 characters. Changed in place.",
			},
			"workspace_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The Workspace it belongs to for good. Leave it out for the Organization's default Workspace (an empty value is refused). Changing it replaces the resource.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"location": schema.StringAttribute{
				Required:      true,
				Description:   "The Location id it is in; only Servers of that Location attach. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"ipv4_cidr": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The IPv4 range, private (RFC 1918), from /16 to /28, such as \"10.0.0.0/24\". It must not overlap another Private Network of the Workspace. Empty: the platform picks the first free 10.N.0.0/24. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"ipv6": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Default:       booldefault.StaticBool(false),
				Description:   "Also give the network an IPv6 range: the platform draws a unique local /64 (`ipv6_cidr`). Changing it replaces the resource.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"ipv6_cidr": schema.StringAttribute{
				Computed:      true,
				Description:   "The IPv6 range the platform chose; empty when `ipv6` is false.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"creating\" or \"ready\".",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *privateNetworkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

// applyPrivateNetwork copies what the API reports into the model. With full,
// the configurable attributes are taken from the API too (Read).
func applyPrivateNetwork(m *privateNetworkModel, n *phronv1.PrivateNetwork, full bool) {
	m.ID = types.StringValue(n.GetId())
	m.WorkspaceID = types.StringValue(n.GetWorkspaceId())
	m.Location = types.StringValue(n.GetLocation())
	m.IPv4CIDR = types.StringValue(n.GetIpv4Cidr())
	m.IPv6CIDR = types.StringValue(n.GetIpv6Cidr())
	m.State = types.StringValue(enumWord("PRIVATE_NETWORK_STATE_", n.GetState().String()))
	if ts := n.GetCreatedAt(); ts != nil {
		m.CreatedAt = types.StringValue(rfc3339(ts))
	}
	if !full {
		return
	}
	m.Name = types.StringValue(n.GetName())
	m.IPv6 = types.BoolValue(n.GetIpv6Cidr() != "")
}

func (r *privateNetworkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m privateNetworkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	requestID, err := newRequestID()
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Private Network failed", err)
		return
	}
	cr := &phronv1.CreatePrivateNetworkRequest{
		RequestId:   requestID,
		Name:        m.Name.ValueString(),
		WorkspaceId: m.WorkspaceID.ValueString(),
		Location:    m.Location.ValueString(),
		Ipv4Cidr:    m.IPv4CIDR.ValueString(),
		Ipv6:        m.IPv6.ValueBool(),
	}
	var created *phronv1.PrivateNetwork
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.CreatePrivateNetwork(ctx, connect.NewRequest(cr))
		if err != nil {
			return err
		}
		created = res.Msg.GetPrivateNetwork()
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Private Network failed", err)
		return
	}
	applyPrivateNetwork(&m, created, false)
	// The id is in state from here on: a failed wait leaves it tainted.
	last, err := awaitState(ctx, "the Private Network to be ready", privateNetworkTimeout,
		func(ctx context.Context) (*phronv1.PrivateNetwork, error) {
			return getPrivateNetwork(ctx, r.clients, created.GetId())
		},
		func(n *phronv1.PrivateNetwork) (bool, error) {
			return n.GetState() == phronv1.PrivateNetworkState_PRIVATE_NETWORK_STATE_READY, nil
		})
	if last == nil {
		last = created
	}
	applyPrivateNetwork(&m, last, false)
	if err != nil {
		addErr(&resp.Diagnostics, "Waiting for the Private Network failed", err)
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

func (r *privateNetworkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m privateNetworkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := getPrivateNetwork(ctx, r.clients, m.ID.ValueString())
	if isNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Private Network failed", err)
		return
	}
	if n.GetState() == phronv1.PrivateNetworkState_PRIVATE_NETWORK_STATE_DELETING {
		resp.State.RemoveResource(ctx)
		return
	}
	applyPrivateNetwork(&m, n, true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update renames the network; everything else forces a replacement.
func (r *privateNetworkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior privateNetworkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	res, err := r.clients.Server.UpdatePrivateNetwork(ctx, connect.NewRequest(&phronv1.UpdatePrivateNetworkRequest{
		PrivateNetworkId: prior.ID.ValueString(),
		Name:             plan.Name.ValueString(),
	}))
	if err != nil {
		addErr(&resp.Diagnostics, "Renaming the Private Network failed", err)
		return
	}
	applyPrivateNetwork(&plan, res.Msg.GetPrivateNetwork(), false)
	saveState(ctx, &resp.State, &plan, &resp.Diagnostics)
}

// Delete deletes the network and waits until it is gone. A network with
// Servers attached is refused by the API (FAILED_PRECONDITION).
func (r *privateNetworkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m privateNetworkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	err := deleteUntilGone(ctx, "the Private Network to be deleted", privateNetworkTimeout,
		func(ctx context.Context) error {
			_, err := r.clients.Server.DeletePrivateNetwork(ctx, connect.NewRequest(&phronv1.DeletePrivateNetworkRequest{PrivateNetworkId: id}))
			return err
		},
		func(ctx context.Context) (*phronv1.PrivateNetwork, error) {
			return getPrivateNetwork(ctx, r.clients, id)
		},
		func(*phronv1.PrivateNetwork) (bool, error) { return false, nil })
	if err != nil {
		addErr(&resp.Diagnostics, "Deleting the Private Network failed", err)
	}
}

// getPrivateNetwork reads one Private Network.
func getPrivateNetwork(ctx context.Context, c *Clients, id string) (*phronv1.PrivateNetwork, error) {
	res, err := c.Server.GetPrivateNetwork(ctx, connect.NewRequest(&phronv1.GetPrivateNetworkRequest{PrivateNetworkId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetPrivateNetwork(), nil
}

func (r *privateNetworkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

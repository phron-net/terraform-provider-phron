package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*serverBmcResource)(nil)
	_ resource.ResourceWithConfigure   = (*serverBmcResource)(nil)
	_ resource.ResourceWithImportState = (*serverBmcResource)(nil)
)

// NewServerBmcResource returns the phron_server_bmc resource.
func NewServerBmcResource() resource.Resource { return &serverBmcResource{} }

type serverBmcResource struct {
	clients *Clients
}

type serverBmcModel struct {
	ID             types.String `tfsdk:"id"`
	ServerID       types.String `tfsdk:"server_id"`
	RotateTriggers types.Map    `tfsdk:"rotate_triggers"`
	Address        types.String `tfsdk:"address"`
	Username       types.String `tfsdk:"username"`
	Password       types.String `tfsdk:"password"`
}

func (r *serverBmcResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_bmc"
}

func (r *serverBmcResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A Server's virtual BMC: a Redfish endpoint for bare-metal provisioning tools (power, one-time boot device, virtual media). " +
			"Creating this resource turns the BMC on, destroying it turns it off. The password is returned once by the API and kept in the state " +
			"as a sensitive value; change rotate_triggers to issue a new one.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Server id (one BMC per Server).",
				PlanModifiers: keep,
			},
			"server_id": schema.StringAttribute{
				Required:      true,
				Description:   "The Server whose BMC this is. Changing it turns this BMC off and the other Server's on.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"rotate_triggers": schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "Arbitrary values; any change rotates the BMC password (the old one stops working within about a minute) without turning the BMC off.",
			},
			"address": schema.StringAttribute{
				Computed:      true,
				Description:   "The Redfish service root, for example https://<server id>.bmc.phron.net/redfish/v1/. A BareMetalHost takes redfish-virtualmedia+https://<server id>.bmc.phron.net/redfish/v1/Systems/1.",
				PlanModifiers: keep,
			},
			"username": schema.StringAttribute{
				Computed:      true,
				Description:   "The BMC login name.",
				PlanModifiers: keep,
			},
			"password": schema.StringAttribute{
				Computed:    true,
				Sensitive:   true,
				Description: "The BMC password, as the API returned it when the BMC was turned on or last rotated. Empty after an import: rotate to set it.",
				// No UseStateForUnknown: a rotation (a changed rotate_triggers) writes a new value, and a plan that kept the old one
				// makes Terraform refuse the apply as inconsistent. Update keeps the state's value when nothing rotates.
			},
		},
	}
}

func (r *serverBmcResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

// fromServer copies what Server.bmc states; gone=true when the BMC is off.
func (m *serverBmcModel) fromServer(s *phronv1.Server) (gone bool) {
	b := s.GetBmc()
	if !b.GetEnabled() {
		return true
	}
	m.ID = types.StringValue(s.GetId())
	m.ServerID = types.StringValue(s.GetId())
	m.Address = types.StringValue(b.GetAddress())
	m.Username = types.StringValue(b.GetUsername())
	if m.Password.IsNull() || m.Password.IsUnknown() {
		m.Password = types.StringValue("")
	}
	return false
}

func (r *serverBmcResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serverBmcModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := r.clients.Server.EnableServerBmc(ctx, connect.NewRequest(&phronv1.EnableServerBmcRequest{ServerId: m.ServerID.ValueString()}))
	if err != nil {
		addErr(&resp.Diagnostics, "Turning on the virtual BMC failed", err)
		return
	}
	pw := res.Msg.GetPassword()
	if pw == "" {
		// The BMC was already on (the call is idempotent and returns no password then): issue one, so the state holds a working credential.
		rot, err := r.clients.Server.RotateServerBmcCredential(ctx, connect.NewRequest(&phronv1.RotateServerBmcCredentialRequest{ServerId: m.ServerID.ValueString()}))
		if err != nil {
			addErr(&resp.Diagnostics, "The virtual BMC was already on and issuing a password failed", err)
			return
		}
		res.Msg.Server, pw = rot.Msg.GetServer(), rot.Msg.GetPassword()
	}
	m.Password = types.StringValue(pw)
	if m.fromServer(res.Msg.GetServer()) {
		resp.Diagnostics.AddError("Turning on the virtual BMC failed", "The API answered without the BMC on.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serverBmcResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serverBmcModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ServerID.ValueString()
	if id == "" {
		id = m.ID.ValueString()
	}
	res, err := r.clients.Server.GetServer(ctx, connect.NewRequest(&phronv1.GetServerRequest{ServerId: id}))
	if err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		addErr(&resp.Diagnostics, "Reading the virtual BMC failed", err)
		return
	}
	if m.fromServer(res.Msg.GetServer()) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update runs only for a change of rotate_triggers (server_id forces a replacement): it rotates the password.
func (r *serverBmcResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state serverBmcModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.Password = state.Password
	if !plan.RotateTriggers.Equal(state.RotateTriggers) {
		res, err := r.clients.Server.RotateServerBmcCredential(ctx, connect.NewRequest(&phronv1.RotateServerBmcCredentialRequest{ServerId: plan.ServerID.ValueString()}))
		if err != nil {
			addErr(&resp.Diagnostics, "Rotating the virtual BMC password failed", err)
			return
		}
		plan.Password = types.StringValue(res.Msg.GetPassword())
		if plan.fromServer(res.Msg.GetServer()) {
			resp.Diagnostics.AddError("Rotating the virtual BMC password failed", "The API answered without the BMC on.")
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverBmcResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serverBmcModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.clients.Server.DisableServerBmc(ctx, connect.NewRequest(&phronv1.DisableServerBmcRequest{ServerId: m.ServerID.ValueString()}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Turning off the virtual BMC failed", err)
	}
}

// ImportState takes the Server id; the password is unknown after an import, so the state holds an empty one until a rotation.
func (r *serverBmcResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
}

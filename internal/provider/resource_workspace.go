package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*workspaceResource)(nil)
	_ resource.ResourceWithConfigure   = (*workspaceResource)(nil)
	_ resource.ResourceWithImportState = (*workspaceResource)(nil)
)

// NewWorkspaceResource returns the phron_workspace resource.
func NewWorkspaceResource() resource.Resource { return &workspaceResource{} }

type workspaceResource struct {
	clients *Clients
}

type workspaceModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	ExternalRef types.String `tfsdk:"external_ref"`
	MaxServers  types.Int64  `tfsdk:"max_servers"`
	MaxVCPUs    types.Int64  `tfsdk:"max_vcpus"`
	Suspended   types.Bool   `tfsdk:"suspended"`
	Slug        types.String `tfsdk:"slug"`
	IsDefault   types.Bool   `tfsdk:"is_default"`
	State       types.String `tfsdk:"state"`
}

func (r *workspaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workspace"
}

func (r *workspaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Workspace of the Organization: the unit that holds billable resources (Servers, Private Networks, load balancers, Shared File Systems and Object Storage). " +
			"Each Workspace is paid by one billing account, so put each legal entity's resources in its own Workspace. " +
			"The default Workspace is created with the Organization and cannot be deleted; import it to manage its name and limits. " +
			"A resource that names a Workspace (`workspace_id`) belongs to it for good. " +
			"Destroying a Workspace needs it empty: Terraform destroys the resources that refer to it first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Workspace id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "The name, 1 to 63 characters, unique within the Organization (case-insensitive). Changed in place.",
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 63)},
			},
			"external_ref": schema.StringAttribute{
				Optional:    true,
				Description: "Your own reference for the Workspace, for example the id of your customer in your billing system: 1 to 128 characters, not necessarily unique. Changed in place; remove it from the configuration to clear it. `data.phron_workspace` finds the Workspace by it.",
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 128)},
			},
			"max_servers": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
				Description: "The most Servers the Workspace may hold, a Server counted while it is not deleted. 0, the default, is no limit. Lowering it below what the Workspace holds only refuses new Servers.",
				Validators:  []validator.Int64{int64validator.Between(0, 2147483647)},
			},
			"max_vcpus": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
				Description: "The most vCPUs the Workspace's Servers may hold together, a resize counted at its new size. 0, the default, is no limit.",
				Validators:  []validator.Int64{int64validator.Between(0, 2147483647)},
			},
			"suspended": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether the Workspace is suspended. True suspends it: its Servers answer nothing on the network (their disks and addresses are kept), and it takes no new Server, load balancer, Shared File System, Private Network or Object Storage bucket. Deleting a Server, changing its firewall, and starting, stopping or rebooting it still work. False resumes it. Changed in place.",
			},
			"slug": schema.StringAttribute{
				Computed:      true,
				Description:   "A short lowercase label made from the name, unique within the Organization. It names the Workspace where an identifier is needed.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"is_default": schema.BoolAttribute{
				Computed:      true,
				Description:   "True for the Organization's default Workspace, the one an empty `workspace_id` means.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"active\" or \"suspended\", as the API reports it. Set `suspended` to change it.",
			},
		},
	}
}

func (r *workspaceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

// applyWorkspace copies what the API reports into the model. An empty external_ref is null: it was not set.
func applyWorkspace(m *workspaceModel, w *phronv1.Workspace) {
	m.ID = types.StringValue(w.GetId())
	m.Name = types.StringValue(w.GetName())
	m.ExternalRef = types.StringNull()
	if ref := w.GetExternalRef(); ref != "" {
		m.ExternalRef = types.StringValue(ref)
	}
	m.MaxServers = types.Int64Value(int64(w.GetMaxServers()))
	m.MaxVCPUs = types.Int64Value(int64(w.GetMaxVcpus()))
	m.Suspended = types.BoolValue(w.GetState() == phronv1.WorkspaceState_WORKSPACE_STATE_SUSPENDED)
	m.Slug = types.StringValue(w.GetSlug())
	m.IsDefault = types.BoolValue(w.GetIsDefault())
	m.State = types.StringValue(enumWord("WORKSPACE_STATE_", w.GetState().String()))
}

// findWorkspace returns the Workspace with the id from the Organization's list (there is no get call), or nil when
// there is none.
func findWorkspace(ctx context.Context, c *Clients, id string) (*phronv1.Workspace, error) {
	res, err := c.Workspace.ListWorkspaces(ctx, connect.NewRequest(&phronv1.ListWorkspacesRequest{}))
	if err != nil {
		return nil, err
	}
	for _, w := range res.Msg.GetWorkspaces() {
		if w.GetId() == id {
			return w, nil
		}
	}
	return nil, nil
}

// setLimits sends the Workspace's limits when either is set; 0 for both needs no call, a new Workspace has none.
func (r *workspaceResource) setLimits(ctx context.Context, id string, maxServers, maxVCPUs int64) (*phronv1.Workspace, error) {
	res, err := r.clients.Workspace.SetWorkspaceLimits(ctx, connect.NewRequest(&phronv1.SetWorkspaceLimitsRequest{
		WorkspaceId: id,
		MaxServers:  uint32(maxServers),
		MaxVcpus:    uint32(maxVCPUs),
	}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetWorkspace(), nil
}

// setSuspended suspends or resumes the Workspace and returns the Workspace the call answers with. Both calls are
// idempotent, so an Unavailable answer is retried.
func (r *workspaceResource) setSuspended(ctx context.Context, id string, suspended bool) (*phronv1.Workspace, error) {
	var w *phronv1.Workspace
	err := retryUnavailable(ctx, func() error {
		if suspended {
			res, err := r.clients.Workspace.SuspendWorkspace(ctx, connect.NewRequest(&phronv1.SuspendWorkspaceRequest{WorkspaceId: id}))
			if err != nil {
				return err
			}
			w = res.Msg.GetWorkspace()
			return nil
		}
		res, err := r.clients.Workspace.ResumeWorkspace(ctx, connect.NewRequest(&phronv1.ResumeWorkspaceRequest{WorkspaceId: id}))
		if err != nil {
			return err
		}
		w = res.Msg.GetWorkspace()
		return nil
	})
	return w, err
}

func (r *workspaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m workspaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	requestID, err := newRequestID()
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Workspace failed", err)
		return
	}
	var created *phronv1.Workspace
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Workspace.CreateWorkspace(ctx, connect.NewRequest(&phronv1.CreateWorkspaceRequest{
			Name:        m.Name.ValueString(),
			RequestId:   requestID,
			ExternalRef: m.ExternalRef.ValueString(),
		}))
		if err != nil {
			return err
		}
		created = res.Msg.GetWorkspace()
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Workspace failed", err)
		return
	}
	// The id is in state from here on: a failed limit or suspension leaves the Workspace tainted, not orphaned.
	maxServers, maxVCPUs, wantSuspended := m.MaxServers.ValueInt64(), m.MaxVCPUs.ValueInt64(), m.Suspended.ValueBool()
	applyWorkspace(&m, created)
	if maxServers != 0 || maxVCPUs != 0 {
		withLimits, err := r.setLimits(ctx, created.GetId(), maxServers, maxVCPUs)
		if err != nil {
			addErr(&resp.Diagnostics, "Setting the Workspace's limits failed", err)
		} else if withLimits != nil {
			applyWorkspace(&m, withLimits)
		}
	}
	if wantSuspended {
		suspended, err := r.setSuspended(ctx, created.GetId(), true)
		if err != nil {
			addErr(&resp.Diagnostics, "Suspending the Workspace failed", err)
		} else if suspended != nil {
			applyWorkspace(&m, suspended)
		}
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

// doRead refreshes the model from the API; gone is true when the Workspace is not in the Organization's list.
func (r *workspaceResource) doRead(ctx context.Context, m *workspaceModel) (gone bool, err error) {
	w, err := findWorkspace(ctx, r.clients, m.ID.ValueString())
	if err != nil {
		return false, err
	}
	if w == nil {
		return true, nil
	}
	applyWorkspace(m, w)
	return false, nil
}

func (r *workspaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m workspaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Workspace failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update renames the Workspace when its name or external_ref changes, sets its limits and suspension when they change, and reads
// the result back. A failed step leaves the steps that went through in the state (saveAfterFailedUpdate).
func (r *workspaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior workspaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	if err := r.apply(ctx, &plan, prior); err != nil {
		addErr(&resp.Diagnostics, "Updating the Workspace failed", err)
		saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
		return
	}
	// The update went through: a failed read-back is reported, and the plan is saved with the values it did not
	// report as null (the next refresh reads them).
	gone, err := r.doRead(ctx, &plan)
	if err == nil && gone {
		err = errNotFound("the Workspace")
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Workspace after the update failed", err)
	}
	saveState(ctx, &resp.State, &plan, &resp.Diagnostics)
}

// apply sends the changes between prior and plan.
func (r *workspaceResource) apply(ctx context.Context, plan *workspaceModel, prior workspaceModel) error {
	id := prior.ID.ValueString()
	if !plan.Name.Equal(prior.Name) || !plan.ExternalRef.Equal(prior.ExternalRef) {
		// An unset external_ref is sent as "" (RenameWorkspace clears it on an empty value).
		ref := plan.ExternalRef.ValueString()
		if _, err := r.clients.Workspace.RenameWorkspace(ctx, connect.NewRequest(&phronv1.RenameWorkspaceRequest{
			WorkspaceId: id,
			Name:        plan.Name.ValueString(),
			ExternalRef: &ref,
		})); err != nil {
			return err
		}
	}
	if !plan.MaxServers.Equal(prior.MaxServers) || !plan.MaxVCPUs.Equal(prior.MaxVCPUs) {
		if _, err := r.setLimits(ctx, id, plan.MaxServers.ValueInt64(), plan.MaxVCPUs.ValueInt64()); err != nil {
			return err
		}
	}
	if !plan.Suspended.Equal(prior.Suspended) {
		if _, err := r.setSuspended(ctx, id, plan.Suspended.ValueBool()); err != nil {
			return err
		}
	}
	return nil
}

func (r *workspaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m workspaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.clients.Workspace.DeleteWorkspace(ctx, connect.NewRequest(&phronv1.DeleteWorkspaceRequest{WorkspaceId: m.ID.ValueString()}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Deleting the Workspace failed", err)
	}
}

func (r *workspaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

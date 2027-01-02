package provider

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                     = (*sandboxResource)(nil)
	_ resource.ResourceWithConfigure        = (*sandboxResource)(nil)
	_ resource.ResourceWithImportState      = (*sandboxResource)(nil)
	_ resource.ResourceWithConfigValidators = (*sandboxResource)(nil)
)

// sandboxTimeout bounds the wait for a Sandbox to be running or paused.
var sandboxTimeout = 10 * time.Minute

// sandboxDeleteTimeout bounds the wait for a deleted Sandbox to be gone. A Sandbox whose disk is being saved as a template is gone
// only after that save, which takes longer the larger the disk is; an ordinary delete ends within a minute or two. A state of
// deleting is not taken as gone, because the Sandbox still uses its File Systems until then.
var sandboxDeleteTimeout = 4 * time.Hour

// NewSandboxResource returns the phron_sandbox resource.
func NewSandboxResource() resource.Resource { return &sandboxResource{} }

type sandboxResource struct {
	clients *Clients
}

type sandboxModel struct {
	ID                     types.String `tfsdk:"id"`
	Name                   types.String `tfsdk:"name"`
	TemplateID             types.String `tfsdk:"template_id"`
	TemplateVersion        types.Int64  `tfsdk:"template_version"`
	Location               types.String `tfsdk:"location"`
	WorkspaceID            types.String `tfsdk:"workspace_id"`
	VCPUs                  types.Int64  `tfsdk:"vcpus"`
	MemoryGiB              types.Int64  `tfsdk:"memory_gib"`
	DiskGiB                types.Int64  `tfsdk:"disk_gib"`
	CPU                    types.String `tfsdk:"cpu"`
	IdleTimeoutSeconds     types.Int64  `tfsdk:"idle_timeout_seconds"`
	MaxLifetimeSeconds     types.Int64  `tfsdk:"max_lifetime_seconds"`
	PausedRetentionSeconds types.Int64  `tfsdk:"paused_retention_seconds"`
	State                  types.String `tfsdk:"state"`
	StateReason            types.String `tfsdk:"state_reason"`
	CreatedAt              types.String `tfsdk:"created_at"`
	StoppedUnexpectedlyAt  types.String `tfsdk:"stopped_unexpectedly_at"`
	FilesAsOf              types.String `tfsdk:"files_as_of"`
	FilesMayBeMissing      types.Bool   `tfsdk:"files_may_be_missing"`
	EgressDefault          types.String `tfsdk:"egress_default"`
	EgressRules            types.List   `tfsdk:"egress_rules"`
	StableName             types.String `tfsdk:"stable_name"`
	StableNameAuth         types.String `tfsdk:"stable_name_auth"`
	StableNameURL          types.String `tfsdk:"stable_name_url"`
	StableNameToken        types.String `tfsdk:"stable_name_token"`
	FileSystems            types.Set    `tfsdk:"file_systems"`
	ResumeRefusedBy        types.String `tfsdk:"resume_refused_by_file_system_id"`
	PrivateNetworkIDs      types.Set    `tfsdk:"private_network_ids"`
	GatewayAddresses       types.Map    `tfsdk:"private_network_gateway_addresses"`
	NetworkPorts           types.Map    `tfsdk:"private_network_ports"`
	NetworkAddresses       types.Map    `tfsdk:"private_network_addresses"`
	Wake                   types.Bool   `tfsdk:"wake_on_private_network_connection"`
	WakeOnRequest          types.Bool   `tfsdk:"wake_on_request"`
}

func (r *sandboxResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox"
}

func (r *sandboxResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaceString := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keepString := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replaceKeepInt := []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplace()}
	keepInt := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A Phron Sandbox: an isolated Linux environment that starts from a Sandbox Template, serves its ports at preview URLs, " +
			"pauses with its memory and processes kept, and is billed by the second while it runs. " +
			"Creating it waits until it is running; destroying it deletes it and its state for good and waits until it is gone. " +
			"A Sandbox can use your Shared File Systems (`file_systems`) and reach the Servers on your Private Networks (`private_network_ids`), which can also connect into it (`private_network_ports`). " +
			"A Sandbox is fixed at creation in its template, template version, Location, Workspace, size (vCPUs, memory and disk) and tier (`cpu`): changing any of them replaces the Sandbox with a new one. " +
			"A new `code` Sandbox has 1, 2, 4, 8, 16 or 24 vCPUs with 2, 3 or 4 GiB of memory for each, and a disk of 2 to 40 GiB for each vCPU, at most 640 GiB; the whole disk is billed while it runs. " +
			"Its timeouts, egress policy, stable name auth, Private Networks and accepted ports change in place. The `state` attribute follows the Sandbox as it pauses and resumes by itself; a paused Sandbox is not a difference to apply.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Sandbox id.",
				PlanModifiers: keepString,
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name, 1 to 63 characters. Changing it replaces the Sandbox.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 63)},
				PlanModifiers: replaceString,
			},
			"template_id": schema.StringAttribute{
				Required:      true,
				Description:   "The id of the Sandbox Template to start from: a ready template of Phron, or one of the Workspace's own. Changing it replaces the Sandbox.",
				PlanModifiers: replaceString,
			},
			"template_version": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "The number of the template version to start from, 1 for the first. Left out, the newest published version is used, and this attribute reports the number it used. Changing it replaces the Sandbox; a newer version of the template does not, until you set this to its number.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: replaceKeepInt,
			},
			"location": schema.StringAttribute{
				Required:      true,
				Description:   "The Location the Sandbox runs in, by its id as the API's `ListServerLocations` returns it. Changing it replaces the Sandbox.",
				PlanModifiers: replaceString,
			},
			"workspace_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The Workspace the Sandbox belongs to. Left out, it is the Organization's default Workspace. Changing it replaces the Sandbox.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"vcpus": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "Virtual CPUs, whole cores. Set together with `memory_gib`, or both left out for the template's size. A Sandbox from the `computer` template comes in fixed sizes, each with a disk included in its price. Changing it replaces the Sandbox.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: replaceKeepInt,
			},
			"memory_gib": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "Memory in GiB. Set together with `vcpus`, or both left out for the template's size. Changing it replaces the Sandbox.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: replaceKeepInt,
			},
			"disk_gib": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "Disk in GiB: what the Sandbox may write. Set it only together with `vcpus` and `memory_gib`; left out, it is the template's disk, or the most the vCPUs allow when that is less. A `computer` Sandbox has the disk its size includes, or a larger one set here (up to 33 GiB for each vCPU, at most 240 GiB); only the GiB above the included disk are billed. Changing it replaces the Sandbox.",
				Validators:    []validator.Int64{int64validator.AtLeast(2), int64validator.AlsoRequires(path.MatchRoot("vcpus"), path.MatchRoot("memory_gib"))},
				PlanModifiers: replaceKeepInt,
			},
			"cpu": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The tier of the processor the Sandbox runs on: `standard`, or `performance` for faster processors at their own price. `performance` is offered for a Sandbox from a `computer` template, in Germany; the API refuses it elsewhere. Left out, it is `standard`. Changing it replaces the Sandbox.",
				Validators:    []validator.String{stringvalidator.OneOf("standard", "performance")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"idle_timeout_seconds": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "Seconds without activity after which the Sandbox is paused. Left out, it is the template's default. Changed in place.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: keepInt,
			},
			"max_lifetime_seconds": schema.Int64Attribute{
				Optional:    true,
				Description: "The longest lifetime in seconds, 60 to 31536000, counted from creation; the Sandbox is deleted when it ends. Left out, there is none. Changed in place; removing it from the configuration removes the lifetime.",
				Validators:  []validator.Int64{int64validator.Between(60, 31536000)},
			},
			"paused_retention_seconds": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Description: "Seconds a paused Sandbox is kept, counted from the pause, 3600 to 31536000, or 0 to keep it until it is deleted. Left out, it is 2592000 (30 days). Changed in place.",
				Validators: []validator.Int64{int64validator.Any(
					int64validator.Between(0, 0),
					int64validator.Between(3600, 31536000),
				)},
				PlanModifiers: keepInt,
			},
			"file_systems": schema.SetNestedAttribute{
				Optional: true,
				Description: "Shared File Systems the Sandbox sees as folders, at most 4; every Sandbox and Server that uses one sees the same files. " +
					"Left out, the Sandbox has its template's, and what another client changes is not a difference to apply; `[]` is none. " +
					"Changed in place: a running Sandbox is paused, changed and resumed, which keeps its own files and starts its programs again. " +
					"Removing the argument leaves what is attached.",
				Validators:   []validator.Set{setvalidator.SizeAtMost(maxFileSystems)},
				NestedObject: schema.NestedAttributeObject{Attributes: fileSystemAttributes()},
			},
			"private_network_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Description: "Ids of the Private Networks (`phron_private_network`) whose Servers the Sandbox reaches by their private addresses, over TCP and UDP, at most 4, " +
					"each of the Sandbox's Workspace and Location. Left out, the Sandbox has its template's, and reports them; `[]` is none. " +
					"Changed in place, on a running and on a paused Sandbox, which keeps its memory. Removing the argument leaves what is attached: set `[]` to detach. " +
					"To delete a `phron_private_network` the Sandbox is on, apply the detach first and the removal after it, or give the network `lifecycle { create_before_destroy = true }` beforehand: " +
					"without it Terraform deletes the network before it updates the Sandbox, and the API refuses. " +
					"Up to 250 Mbit/s each way for one Sandbox, and up to 500 Mbit/s for all the Sandboxes on a network together. Several Sandboxes may have to share 250 Mbit/s. After a detach, new connections are refused and open ones are closed within about 10 seconds; if Phron cannot check an open connection, it can take up to 10 minutes. Ports 25 and 465 are closed towards a Private Network too, for TCP and UDP, whatever the policy; port 587 follows the policy. Connections into the Sandbox are refused until it accepts a port (`private_network_ports`). The Sandbox's egress policy applies: with `egress_default = \"deny\"`, allow the network's range with a `cidr` rule.",
				Validators:    privateNetworkIDValidators(),
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"private_network_gateway_addresses": schema.MapAttribute{
				ElementType: gatewayAddressesType,
				Computed:    true,
				Description: "For each attached Private Network, by its id, the addresses the Sandbox's connections reach a Server from: two IPv4 addresses, and two IPv6 ones too " +
					"when the network has an IPv6 range. A firewall inside a Server must allow all of them. They are the same for every Sandbox on the network and stay for as long as the network exists.",
				PlanModifiers: []planmodifier.Map{keepWhileSameNetworks()},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "`creating`, `running`, `paused`, `quarantined`, `deleting` or `deleted`, as the API reports it when the Sandbox is read. A Sandbox pauses when it is idle, so this changes outside Terraform.",
			},
			"state_reason": schema.StringAttribute{
				Computed:    true,
				Description: "Why the Sandbox is in its state, in a word the API gives: `none` (creating or running, or paused while a resume is under way), `requested` (you paused or deleted it), `idle_timeout`, `balance_used_up`, `location_full`, `phron` (Phron paused it), `lifetime_ended`, `retention_ended`, `start_failed`, `account_closed`, `under_review`, `interrupted` (a failure on Phron's side stopped it), `stopped` (it stopped unexpectedly: files saved to disk are kept, unsaved changes and what ran in memory are gone; resume it to continue), `balance_stopped`, `suspended` (the Organization is suspended), `unavailable` (Sandboxes are not available for your account at present), `resume_failed` (a resume could not run: it stays paused and keeps its files), `files_lost` (Phron could not bring back its files: it does not start until you start it afresh or delete it), `saved_state_too_old` (its saved state is from before a time Phron no longer restores from: delete it and create a new one) or `saved_state_unchecked` (it cannot be resumed or forked at the moment: contact support). A reason this version of the provider does not know reads as `unspecified`.",
			},
			"resume_refused_by_file_system_id": schema.StringAttribute{
				Computed:    true,
				Description: "The attached Shared File System that kept the last resume from running, while `state_reason` is `resume_failed` for that cause.",
			},
			"stopped_unexpectedly_at": schema.StringAttribute{
				Computed:    true,
				Description: "When the Sandbox last stopped unexpectedly, RFC 3339, for 7 days after the stop, also once it runs again. What ran in its memory since its last saved state is gone.",
			},
			"files_as_of": schema.StringAttribute{
				Computed:    true,
				Description: "Set with `stopped_unexpectedly_at` when the Sandbox's files are older than that stop, RFC 3339: its files are as they were at this time, and later changes to them are lost. Null when the files were kept, and when `files_may_be_missing` is true.",
			},
			"files_may_be_missing": schema.BoolAttribute{
				Computed:    true,
				Description: "True when some of the latest changes to the files may be missing after that stop, and from which time is not known: check the files.",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When the Sandbox was created, RFC 3339.",
				PlanModifiers: keepString,
			},
		},
	}
	addNetworkAttributes(resp.Schema.Attributes)
	addInboundAttributes(resp.Schema.Attributes)
}

func (r *sandboxResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.RequiredTogether(path.MatchRoot("vcpus"), path.MatchRoot("memory_gib")),
		resourcevalidator.RequiredTogether(path.MatchRoot("stable_name"), path.MatchRoot("stable_name_auth")),
	}
}

func (r *sandboxResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

// applySandbox copies what the API reports into the model. An absent lifetime is null.
func applySandbox(m *sandboxModel, sb *phronv1.Sandbox) {
	m.ID = types.StringValue(sb.GetId())
	m.Name = types.StringValue(sb.GetName())
	m.TemplateID = types.StringValue(sb.GetTemplateId())
	m.TemplateVersion = types.Int64Value(int64(sb.GetTemplateVersion()))
	m.Location = types.StringValue(sb.GetLocation())
	m.WorkspaceID = types.StringValue(sb.GetWorkspaceId())
	m.VCPUs = types.Int64Value(int64(sb.GetSize().GetVcpus()))
	m.MemoryGiB = types.Int64Value(int64(sb.GetSize().GetMemoryGib()))
	m.DiskGiB = types.Int64Value(int64(sb.GetSize().GetDiskGib()))
	m.CPU = types.StringValue(sandboxTier(sb.GetCpu()))
	m.IdleTimeoutSeconds = types.Int64Value(int64(sb.GetIdleTimeoutSeconds()))
	m.MaxLifetimeSeconds = types.Int64Null()
	if sb.MaxLifetimeSeconds != nil {
		m.MaxLifetimeSeconds = types.Int64Value(int64(sb.GetMaxLifetimeSeconds()))
	}
	m.PausedRetentionSeconds = types.Int64Value(int64(sb.GetPausedRetentionSeconds()))
	m.State = types.StringValue(enumWord("SANDBOX_STATE_", sb.GetState().String()))
	m.StateReason = types.StringValue(enumWord("SANDBOX_STATE_REASON_", sb.GetStateReason().String()))
	m.CreatedAt = types.StringValue(rfc3339(sb.GetCreatedAt()))
	m.StoppedUnexpectedlyAt, m.FilesAsOf = types.StringNull(), types.StringNull()
	m.FilesMayBeMissing = types.BoolValue(sb.GetFilesMayBeMissing())
	if at := sb.GetStoppedUnexpectedlyAt(); at != nil {
		m.StoppedUnexpectedlyAt = types.StringValue(rfc3339(at))
	}
	if at := sb.GetFilesAsOf(); at != nil {
		m.FilesAsOf = types.StringValue(rfc3339(at))
	}
	applyNetwork(m, sb)
	m.PrivateNetworkIDs = attachedNetworks(sb)
	m.GatewayAddresses = gatewayAddresses(sb)
	m.NetworkAddresses = networkAddresses(sb)
	m.Wake = types.BoolValue(sb.GetWakeOnPrivateNetworkConnection())
	m.WakeOnRequest = types.BoolValue(sb.GetWakeOnRequest())
	// Managed only when the configuration names them.
	if !m.NetworkPorts.IsNull() {
		m.NetworkPorts = acceptedPorts(m.NetworkPorts, sb)
	}
	m.ResumeRefusedBy = types.StringNull()
	if sb.ResumeRefusedByFileSystemId != nil {
		m.ResumeRefusedBy = types.StringValue(sb.GetResumeRefusedByFileSystemId())
	}
	// Managed only when the configuration names them.
	if !m.FileSystems.IsNull() {
		var diags diag.Diagnostics
		if set := fileSystemsValue(context.Background(), m.FileSystems, sb.GetFileSystems(), &diags); !diags.HasError() {
			m.FileSystems = set
		}
	}
}

// sandboxTier is the word of a tier; an answer that names none is standard.
func sandboxTier(cpu phronv1.SandboxCpu) string {
	if cpu == phronv1.SandboxCpu_SANDBOX_CPU_PERFORMANCE {
		return "performance"
	}
	return "standard"
}

func getSandbox(ctx context.Context, c *Clients, id string) (*phronv1.Sandbox, error) {
	res, err := c.Sandbox.GetSandbox(ctx, connect.NewRequest(&phronv1.GetSandboxRequest{SandboxId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetSandbox(), nil
}

// waitSandboxRunning polls the Sandbox until it is running. A Sandbox that ends up quarantined or deleted instead is
// an error: it will not become running by itself. It returns the last answer, which the caller records even when
// the wait fails.
func (r *sandboxResource) waitSandboxRunning(ctx context.Context, id string) (*phronv1.Sandbox, error) {
	return awaitState(ctx, "the Sandbox to be running", sandboxTimeout,
		func(ctx context.Context) (*phronv1.Sandbox, error) { return getSandbox(ctx, r.clients, id) },
		func(sb *phronv1.Sandbox) (bool, error) {
			switch sb.GetState() {
			case phronv1.SandboxState_SANDBOX_STATE_RUNNING:
				return true, nil
			case phronv1.SandboxState_SANDBOX_STATE_CREATING:
				return false, nil
			}
			return false, fmt.Errorf("the Sandbox is %s, not running (state reason: %s)",
				enumWord("SANDBOX_STATE_", sb.GetState().String()), enumWord("SANDBOX_STATE_REASON_", sb.GetStateReason().String()))
		})
}

func (r *sandboxResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m sandboxModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	requestID, err := newRequestID()
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Sandbox failed", err)
		return
	}
	body := &phronv1.CreateSandboxRequest{
		Name:        m.Name.ValueString(),
		TemplateId:  m.TemplateID.ValueString(),
		Location:    m.Location.ValueString(),
		WorkspaceId: m.WorkspaceID.ValueString(),
		RequestId:   requestID,
	}
	if !m.VCPUs.IsNull() && !m.VCPUs.IsUnknown() {
		body.Size = &phronv1.SandboxSize{Vcpus: int32(m.VCPUs.ValueInt64()), MemoryGib: int32(m.MemoryGiB.ValueInt64())}
		if !m.DiskGiB.IsNull() && !m.DiskGiB.IsUnknown() {
			v := int32(m.DiskGiB.ValueInt64())
			body.Size.DiskGib = &v
		}
	}
	if m.CPU.ValueString() == "performance" {
		body.Cpu = phronv1.SandboxCpu_SANDBOX_CPU_PERFORMANCE
	}
	if !m.IdleTimeoutSeconds.IsNull() && !m.IdleTimeoutSeconds.IsUnknown() {
		v := int32(m.IdleTimeoutSeconds.ValueInt64())
		body.IdleTimeoutSeconds = &v
	}
	if !m.WakeOnRequest.IsNull() && !m.WakeOnRequest.IsUnknown() {
		body.WakeOnRequest = m.WakeOnRequest.ValueBoolPointer()
	}
	if !m.MaxLifetimeSeconds.IsNull() {
		v := int32(m.MaxLifetimeSeconds.ValueInt64())
		body.MaxLifetimeSeconds = &v
	}
	if !m.PausedRetentionSeconds.IsNull() && !m.PausedRetentionSeconds.IsUnknown() {
		v := int32(m.PausedRetentionSeconds.ValueInt64())
		body.PausedRetentionSeconds = &v
	}
	if !m.TemplateVersion.IsNull() && !m.TemplateVersion.IsUnknown() {
		v := int32(m.TemplateVersion.ValueInt64())
		body.TemplateVersion = &v
	}
	body.EgressPolicy = egressPolicy(ctx, &m, &resp.Diagnostics)
	body.FileSystems = fileSystemsProto(ctx, m.FileSystems, &resp.Diagnostics)
	body.WithoutFileSystems = !m.FileSystems.IsNull() && len(m.FileSystems.Elements()) == 0
	body.PrivateNetworkIds = privateNetworkIDs(ctx, m.PrivateNetworkIDs, &resp.Diagnostics)
	body.WithoutPrivateNetworks = !m.PrivateNetworkIDs.IsNull() && !m.PrivateNetworkIDs.IsUnknown() && len(m.PrivateNetworkIDs.Elements()) == 0
	if resp.Diagnostics.HasError() {
		return
	}
	// The name is set once the Sandbox runs; applyNetwork must not read it as absent before that.
	name, auth := m.StableName, m.StableNameAuth
	m.StableName, m.StableNameAuth = types.StringNull(), types.StringNull()
	// The ports and the wake switch are set once the Sandbox runs too.
	ports, wake := m.NetworkPorts, m.Wake
	m.NetworkPorts = types.MapNull(portSetType)
	var created *phronv1.Sandbox
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Sandbox.CreateSandbox(ctx, connect.NewRequest(body))
		if err != nil {
			return err
		}
		created = res.Msg.GetSandbox()
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Sandbox failed", err)
		return
	}
	// The id is in state from here on: a failed wait leaves the Sandbox tainted, not orphaned.
	applySandbox(&m, created)
	if last, err := r.waitSandboxRunning(ctx, created.GetId()); err != nil {
		addErr(&resp.Diagnostics, "Waiting for the Sandbox to be running failed", err)
		if last != nil {
			applySandbox(&m, last)
		}
	} else {
		if !wake.IsNull() && !wake.IsUnknown() && wake.ValueBool() != last.GetWakeOnPrivateNetworkConnection() {
			if err := r.setWake(ctx, created.GetId(), wake.ValueBool()); err != nil {
				addErr(&resp.Diagnostics, "Setting whether a connection wakes the Sandbox failed", err)
			}
		}
		if !ports.IsNull() && !ports.IsUnknown() {
			if err := r.setPorts(ctx, created.GetId(), ports, &resp.Diagnostics); err != nil {
				addErr(&resp.Diagnostics, "Setting the Sandbox's accepted ports failed", err)
			}
			m.NetworkPorts = ports
		}
		if sb, err := getSandbox(ctx, r.clients, created.GetId()); err != nil {
			addErr(&resp.Diagnostics, "Reading the Sandbox after setting it up failed", err)
			applySandbox(&m, last)
		} else {
			last = sb
			applySandbox(&m, last)
		}
		if !name.IsNull() {
			m.StableName, m.StableNameAuth = name, auth
			if err := r.setStableName(ctx, created.GetId(), &m); err != nil {
				addErr(&resp.Diagnostics, "Setting the Sandbox's stable name failed", err)
				m.StableName, m.StableNameAuth = types.StringNull(), types.StringNull()
			}
			if sb, err := getSandbox(ctx, r.clients, created.GetId()); err != nil {
				addErr(&resp.Diagnostics, "Reading the Sandbox after naming it failed", err)
			} else {
				applySandbox(&m, sb)
			}
		}
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

// doRead refreshes the model from the API; gone is true when the Sandbox does not exist or is deleted.
func (r *sandboxResource) doRead(ctx context.Context, m *sandboxModel) (gone bool, err error) {
	sb, err := getSandbox(ctx, r.clients, m.ID.ValueString())
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_DELETED {
		return true, nil
	}
	applySandbox(m, sb)
	return false, nil
}

func (r *sandboxResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m sandboxModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Sandbox failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update changes what changes in place (the timeouts, the egress policy, the File Systems, the Private Networks and the
// stable name) and reads the result back.
func (r *sandboxResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior sandboxModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	body := &phronv1.SetSandboxTimeoutsRequest{SandboxId: prior.ID.ValueString()}
	changed := false
	if !plan.IdleTimeoutSeconds.Equal(prior.IdleTimeoutSeconds) {
		v := int32(plan.IdleTimeoutSeconds.ValueInt64())
		body.IdleTimeoutSeconds = &v
		changed = true
	}
	if !plan.MaxLifetimeSeconds.Equal(prior.MaxLifetimeSeconds) {
		// 0 removes the lifetime: a value taken out of the configuration is sent as 0.
		v := int32(plan.MaxLifetimeSeconds.ValueInt64())
		body.MaxLifetimeSeconds = &v
		changed = true
	}
	if !plan.PausedRetentionSeconds.Equal(prior.PausedRetentionSeconds) {
		v := int32(plan.PausedRetentionSeconds.ValueInt64())
		body.PausedRetentionSeconds = &v
		changed = true
	}
	if !plan.Wake.IsUnknown() && !plan.Wake.Equal(prior.Wake) {
		body.WakeOnPrivateNetworkConnection = plan.Wake.ValueBoolPointer()
		changed = true
	}
	if !plan.WakeOnRequest.IsUnknown() && !plan.WakeOnRequest.Equal(prior.WakeOnRequest) {
		body.WakeOnRequest = plan.WakeOnRequest.ValueBoolPointer()
		changed = true
	}
	if changed {
		if _, err := r.clients.Sandbox.SetSandboxTimeouts(ctx, connect.NewRequest(body)); err != nil {
			addErr(&resp.Diagnostics, "Updating the Sandbox failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	if !plan.EgressDefault.IsNull() && (!plan.EgressDefault.Equal(prior.EgressDefault) || !plan.EgressRules.Equal(prior.EgressRules)) {
		policy := egressPolicy(ctx, &plan, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		body := &phronv1.SetSandboxEgressPolicyRequest{SandboxId: prior.ID.ValueString(), Policy: policy}
		if _, err := r.clients.Sandbox.SetSandboxEgressPolicy(ctx, connect.NewRequest(body)); err != nil {
			addErr(&resp.Diagnostics, "Setting the Sandbox's egress policy failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	if !plan.FileSystems.IsNull() && !plan.FileSystems.Equal(prior.FileSystems) {
		wanted := fileSystemsProto(ctx, plan.FileSystems, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := r.setFileSystems(ctx, prior.ID.ValueString(), wanted); err != nil {
			addErr(&resp.Diagnostics, "Changing the Sandbox's Shared File Systems failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	if !plan.PrivateNetworkIDs.IsUnknown() && !plan.PrivateNetworkIDs.Equal(prior.PrivateNetworkIDs) {
		wanted := privateNetworkIDs(ctx, plan.PrivateNetworkIDs, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := r.setPrivateNetworks(ctx, prior.ID.ValueString(), wanted); err != nil {
			addErr(&resp.Diagnostics, "Changing the Sandbox's Private Networks failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	// After the networks: a port can be accepted only from an attached one. A detach closes its ports by itself.
	if !plan.NetworkPorts.IsNull() && !plan.NetworkPorts.IsUnknown() &&
		(!plan.NetworkPorts.Equal(prior.NetworkPorts) || !plan.PrivateNetworkIDs.Equal(prior.PrivateNetworkIDs)) {
		err := r.setPorts(ctx, prior.ID.ValueString(), plan.NetworkPorts, &resp.Diagnostics)
		if err != nil {
			addErr(&resp.Diagnostics, "Changing the Sandbox's accepted ports failed", err)
		}
		if resp.Diagnostics.HasError() {
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	plan.StableNameToken = prior.StableNameToken
	if !plan.StableName.IsNull() && (!plan.StableName.Equal(prior.StableName) || !plan.StableNameAuth.Equal(prior.StableNameAuth)) {
		if err := r.setStableName(ctx, prior.ID.ValueString(), &plan); err != nil {
			addErr(&resp.Diagnostics, "Setting the Sandbox's stable name failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	gone, err := r.doRead(ctx, &plan)
	if err == nil && gone {
		err = errNotFound("the Sandbox")
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Sandbox after the update failed", err)
	}
	saveState(ctx, &resp.State, &plan, &resp.Diagnostics)
}

// Delete deletes the Sandbox and waits until it is gone. A Sandbox that is already deleting is waited for the same way.
func (r *sandboxResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m sandboxModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	err := deleteUntilGone(ctx, "the Sandbox to be deleted", sandboxDeleteTimeout,
		func(ctx context.Context) error {
			return retryUnavailable(ctx, func() error {
				_, err := r.clients.Sandbox.DeleteSandbox(ctx, connect.NewRequest(&phronv1.DeleteSandboxRequest{SandboxId: id}))
				return err
			})
		},
		func(ctx context.Context) (*phronv1.Sandbox, error) { return getSandbox(ctx, r.clients, id) },
		func(sb *phronv1.Sandbox) (bool, error) {
			return sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_DELETED, nil
		})
	if err != nil {
		addErr(&resp.Diagnostics, "Deleting the Sandbox failed", err)
	}
}

func (r *sandboxResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

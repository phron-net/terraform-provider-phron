package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                   = (*serverResource)(nil)
	_ resource.ResourceWithConfigure      = (*serverResource)(nil)
	_ resource.ResourceWithImportState    = (*serverResource)(nil)
	_ resource.ResourceWithValidateConfig = (*serverResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*serverResource)(nil)
)

// NewServerResource returns the phron_server resource.
func NewServerResource() resource.Resource { return &serverResource{} }

type serverResource struct {
	clients *Clients
}

type serverModel struct {
	ID                      types.String `tfsdk:"id"`
	Name                    types.String `tfsdk:"name"`
	OperatingSystemID       types.String `tfsdk:"operating_system_id"`
	CustomOSID              types.String `tfsdk:"custom_operating_system_id"`
	InstallMediaIDs         types.List   `tfsdk:"install_media_ids"`
	Firmware                types.String `tfsdk:"firmware"`
	TPM                     types.Bool   `tfsdk:"tpm"`
	InstallMedia            types.List   `tfsdk:"install_media"`
	SSHKeyIDs               types.Set    `tfsdk:"ssh_key_ids"`
	PrivateNetworkIDs       types.Set    `tfsdk:"private_network_ids"`
	PrivateNetworkAllowed   types.Map    `tfsdk:"private_network_allowed_addresses"`
	PrivateNetworkBootURLs  types.Map    `tfsdk:"private_network_boot_urls"`
	Location                types.String `tfsdk:"location"`
	WorkspaceID             types.String `tfsdk:"workspace_id"`
	Tier                    types.String `tfsdk:"tier"`
	VCPUs                   types.Int64  `tfsdk:"vcpus"`
	MemoryGiB               types.Int64  `tfsdk:"memory_gib"`
	DiskGiB                 types.Int64  `tfsdk:"disk_gib"`
	UserData                types.String `tfsdk:"user_data"`
	RestoreFromDiskBackupID types.String `tfsdk:"restore_from_disk_backup_id"`
	State                   types.String `tfsdk:"state"`
	Power                   types.String `tfsdk:"power"`
	IPv6Prefix              types.String `tfsdk:"ipv6_prefix"`
	SSHAddress              types.String `tfsdk:"ssh_address"`
	SeriesCode              types.String `tfsdk:"series_code"`
	OwnPrefix               types.Bool   `tfsdk:"own_prefix"`
	Uplink                  types.String `tfsdk:"uplink"`
	ScheduledDiskBackups    types.Bool   `tfsdk:"scheduled_disk_backups"`
}

func (r *serverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (r *serverResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Phron Server: a virtual server with a public IPv6 address block of its own (a /120 block, free, or an own /64 that is bought with own_prefix), billed hourly. Creating it waits until the Server is running; destroying it deletes the Server, its disk and its disk backups for good.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Server id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The Server's name, 1 to 63 characters. Changing it replaces the Server (the API has no rename).",
				PlanModifiers: replace,
			},
			"operating_system_id": schema.StringAttribute{
				Optional:      true,
				Description:   "The Operating System id; see the phron_operating_systems data source. Exactly one of operating_system_id, custom_operating_system_id and install_media_ids is required.",
				PlanModifiers: replace,
			},
			"custom_operating_system_id": schema.StringAttribute{
				Optional:      true,
				Description:   "Start the Server from a READY Custom Operating System (phron_custom_operating_system) of the Server's Workspace and Location instead of a platform Operating System; the size's disk must be at least its min_disk_gib. The Server's login user is the Custom Operating System's. Exactly one of operating_system_id and custom_operating_system_id is required, and it excludes restore_from_disk_backup_id. Changing it replaces the Server (and importing a Server created from one leaves this unset, so the next plan replaces it).",
				PlanModifiers: replace,
			},
			"install_media_ids": schema.ListAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Create the Server to install a system of your own: its disk is empty (of the size's disk) and these installer images (phron_custom_operating_system with kind \"install_media\", at most 2, in the order given) are attached as CD-ROMs, so it boots the first one when the disk has nothing to boot. Each must be READY and in the Server's Workspace and Location. The Server has no cloud-init: no SSH key is installed (ssh_key_ids may be empty), user_data is refused, and the installer configures its network itself (DHCPv6 and router advertisements; the Debian netinst installer needs its address typed in). Exactly one of operating_system_id, custom_operating_system_id and install_media_ids is required. " +
					"Changing it attaches and detaches installer images in place, in any power state: a stopped Server boots with the change at its next start, and a running one keeps the images it started with until its next restart (Phron applies the change then). Images in both lists stay as they are; detaching goes first, so a swap of the two slots works. The attribute is not read back: install_media shows what is attached now.",
			},
			"firmware": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{stringvalidator.OneOf("bios", "uefi", "uefi_secure")},
				Description:   "The firmware the Server boots with, fixed at creation: \"bios\", \"uefi\" (Secure Boot off) or \"uefi_secure\" (Secure Boot on). Left out, it is the Custom Operating System's (or the first installer image's) firmware. Only with custom_operating_system_id or install_media_ids: the API refuses it with a platform Operating System, which boots as its image does (firmware then reads empty), and with restore_from_disk_backup_id. Changing it replaces the Server.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"tpm": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Give the Server a virtual TPM 2.0, whose state is kept across stops, starts and moves (Windows 11 needs one). Left out, it is the Custom Operating System's (or the first installer image's) setting. The same rules as firmware. Changing it replaces the Server.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown(), boolplanmodifier.RequiresReplace()},
			},
			"install_media": schema.ListAttribute{
				Computed:      true,
				ElementType:   types.StringType,
				Description:   "The ids of the installer images attached to the Server now, in the order they were attached. Read only: an image is attached and detached outside this provider.",
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"ssh_key_ids": schema.SetAttribute{
				Required:      true,
				ElementType:   types.StringType,
				Description:   "Ids of saved SSH keys (phron_ssh_key), installed at first boot. At least one is required, except with install_media_ids (no cloud-init: the set may be empty).",
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"private_network_ids": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Ids of Private Networks (phron_private_network) to attach the Server to at creation, at most 4, each READY and in the Server's Workspace and Location. The Server gets a second network interface on each; the platform configures it at first boot. " +
					"The API attaches and detaches only a stopped Server, which this provider does not do for you, so changing the set replaces the Server. Importing a Server leaves this unset, so the next plan replaces it if it is configured.",
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"private_network_allowed_addresses": schema.MapAttribute{
				Optional:    true,
				ElementType: types.SetType{ElemType: types.StringType},
				Description: "Allowed addresses of the Server's Private Network interfaces, keyed by the id of a network in private_network_ids: for each, up to 16 extra single addresses (IPv4 of the network's range, or IPv6 of its ULA range, without a prefix length) that the interface may send from and receive at, besides its own address. " +
					"Use it for an address that moves between Servers (keepalived, kube-vip, MetalLB in layer 2 mode): list the same address on every Server that may hold it. " +
					"The platform refuses, naming the address, one that is the network's address, broadcast address or gateway (.1), an address a Server of the network has, or one outside the ranges. " +
					"It is set after the Server runs and changed in place, on a running Server too, without a restart; it does not set the address up in the guest. A network left out of the map keeps no allowed addresses.",
			},
			"private_network_boot_urls": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Boot URLs of the Server's Private Network interfaces, keyed by the id of a network in private_network_ids: the file the Server's firmware downloads when it boots from the network on that interface, for a boot server of yours on the network. " +
					"An http://, https:// or tftp:// URL that names a host, at most 255 bytes, with no user name or password, for example http://10.0.0.2/boot.ipxe. The network's own DHCP answer carries it, so the boot server needs no DHCP of its own. " +
					"It is set after the Server runs and offered from the Server's next start (a network boot through the Server's virtual BMC starts it). The Server's firmware tries its public interface first, which can add a minute or two. An empty string, or a network left out of the map, keeps no boot URL.",
			},
			"location": schema.StringAttribute{
				Required:      true,
				Description:   "The Location id the Server lives in for good; see the phron_locations data source.",
				PlanModifiers: replace,
			},
			"workspace_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The Workspace the Server belongs to for good. Leave it out for the Organization's default Workspace (an empty value is refused).",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"series_code": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The Server series (its code, for example \"I-SPR\") the Server runs in. Empty at creation: the standard series, \"I-SPR\". Set at creation, the platform places the Server in that series only and never substitutes another; a series with no room for the size fails the create. vCPU prices differ between series, and a series other than the standard one may have limited availability. Changing it later moves the Server to a host of the other series in place, with a restart (the Server then sees the new series' processor); a series with no room fails the apply. Each series sells its own memory figures and disk sizes, so the configured vcpus, memory_gib and disk_gib are sent with the move and must be what the new series sells for those vCPUs: when they are not, the apply fails before anything changes and names the memory and the least disk the series sells (set memory_gib and disk_gib to them; a disk never shrinks), and a series that cannot sell the Server at all (for example more vCPUs than it sells) fails with its reason. The size is applied in the same restart. Left out of the configuration, it is only read back.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"own_prefix": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Buy the Server its own IPv6 /64, billed hourly on top of the Server's size (see own_prefix_hourly_price of the phron_server_quote data source), instead of the free /120 block of addresses every Server has otherwise. Only sizes from the Server series' threshold on may buy one (phron_server_quote answers own_prefix_eligible); the API refuses the create or resize otherwise. " +
					"Changing it later is an in-place update through ResizeServer, and it changes the Server's IPv6 address (ipv6_prefix and ssh_address) and restarts a running Server: the address you had stops working, so update DNS records and firewall rules that name it. " +
					"A size below the series' threshold has no own /64: with own_prefix false or left out, a resize or series change to such a size removes a bought /64 (the Server then gets a /120 block, again with a new address). With own_prefix = true such a size is refused: the apply fails before anything changes with invalid_argument and the API's sentence (\"An own IPv6 /64 needs at least N Shared vCPUs in the I-SPR series.\"), and the Server keeps its /64 and its size. Set this to false to give the /64 up deliberately.",
			},
			"uplink": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString("1gbps"),
				Validators: []validator.String{
					stringvalidator.OneOf("1gbps", "10gbps"),
				},
				Description: "The network uplink: \"1gbps\" (default), shared with other Servers and without a fee, or \"10gbps\", shared with other Servers and charged a fee on top of the price. The 10gbps fee comes from the price list (see uplink_hourly_price of the phron_server_quote data source). 1gbps includes 1 TB of outbound traffic a month, 10gbps 4 TB. Changing it later is an in-place update through ResizeServer: \"10gbps\" moves the Server to a host with a 10 Gbit link in its series and Location, or leaves it where it is when its host has one, and \"1gbps\" leaves it where it is. When no 10 Gbit host in the Server's series and Location has room, the Server is created or resized on 1gbps and the apply warns: setting up 10gbps usually takes 1-2 business days, and the Server runs on 1gbps until then. The state keeps \"10gbps\" meanwhile; a refresh reads the tier the Server holds, so the next plan shows the change again and the next apply retries it.",
			},
			"scheduled_disk_backups": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Take a scheduled disk backup of the Server each day, billed hourly per GiB of its disk while enrolled (see scheduled_disk_backup_hourly_price of the phron_server_quote data source). " +
					"A new Server is not enrolled: true turns the backups on after the create, false turns them off, both in place. Copies already taken stay restorable until they expire, seven days after they were taken.",
			},
			"tier": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("shared"),
				Description:   "\"shared\" (default), \"dedicated\" or \"lite\" vCPUs. \"lite\" vCPUs share processor time like \"shared\" ones at a lower price, and a Lite Server's memory may be slower under pressure on its host. A Server keeps its tier: changing it replaces the Server.",
				PlanModifiers: replace,
			},
			"vcpus": schema.Int64Attribute{
				Required:    true,
				Description: "Number of vCPUs. Changing the size resizes the Server in place (the disk can grow, never shrink).",
			},
			"memory_gib": schema.Int64Attribute{
				Required:    true,
				Description: "Memory in GiB. It must be one of the figures the series sells for the vCPUs (the console's create page and the pricing listing show them).",
			},
			"disk_gib": schema.Int64Attribute{
				Required:    true,
				Description: "Disk in GiB.",
			},
			"user_data": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "User data: plain text of at most 65536 bytes. On a system that runs cloud-init (a platform Operating System, or a Custom Operating System with cloud_init) it runs once at first boot after the platform's own part, and its first line must be `#cloud-config`, `#!`, `#cloud-boothook` or `#include`; on a Custom Operating System without cloud_init it is handed to the system exactly as given (a Talos machine configuration, for one). " +
					"Never returned by the API, so it is kept from your configuration. Not a place for secrets: anyone who can read the guest's disk can read it. Changing it replaces the Server (cloud-init runs once per instance); setting it on an imported Server does not.",
				PlanModifiers: []planmodifier.String{replaceUnlessImported()},
			},
			"restore_from_disk_backup_id": schema.StringAttribute{
				Optional:      true,
				Description:   "Start the Server from a disk backup of a deleted Server of the same Organization. The Operating System of that Server is used and operating_system_id is ignored by the API.",
				PlanModifiers: []planmodifier.String{replaceUnlessImported()},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "The lifecycle state, for example \"running\" or \"stopped\".",
			},
			"power": schema.StringAttribute{
				Computed:    true,
				Description: "The observed power state, for example \"running\".",
			},
			"ipv6_prefix": schema.StringAttribute{
				Computed:      true,
				Description:   "The Server's public IPv6 prefix.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ssh_address": schema.StringAttribute{
				Computed:      true,
				Description:   "The address to ssh to.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *serverResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m serverModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.OperatingSystemID.IsUnknown() || m.CustomOSID.IsUnknown() || m.InstallMediaIDs.IsUnknown() {
		return
	}
	hasOS, hasCustom, hasMedia := !m.OperatingSystemID.IsNull(), !m.CustomOSID.IsNull(), !m.InstallMediaIDs.IsNull()
	if n := b2i(hasOS) + b2i(hasCustom) + b2i(hasMedia); n != 1 {
		resp.Diagnostics.AddError("Exactly one Operating System is required",
			"Set exactly one of operating_system_id, custom_operating_system_id and install_media_ids.")
	}
	if hasMedia {
		if n := len(m.InstallMediaIDs.Elements()); n < 1 || n > 2 {
			resp.Diagnostics.AddAttributeError(path.Root("install_media_ids"), "One or two installer images", "install_media_ids takes one or two installer image ids.")
		}
		if !m.RestoreFromDiskBackupID.IsNull() && !m.RestoreFromDiskBackupID.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("install_media_ids"), "Conflicting arguments", "install_media_ids cannot be combined with restore_from_disk_backup_id.")
		}
		if !m.UserData.IsNull() && !m.UserData.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("user_data"), "Conflicting arguments", "user_data is refused with install_media_ids: a Server booted from an installer image has no cloud-init.")
		}
	}
	if !m.PrivateNetworkAllowed.IsNull() && !m.PrivateNetworkAllowed.IsUnknown() && !m.PrivateNetworkIDs.IsUnknown() {
		ids, err := setToStrings(ctx, m.PrivateNetworkIDs)
		if err == nil {
			for network := range m.PrivateNetworkAllowed.Elements() {
				if !slices.Contains(ids, network) {
					resp.Diagnostics.AddAttributeError(path.Root("private_network_allowed_addresses"), "Not a network of this Server",
						fmt.Sprintf("private_network_allowed_addresses names %q, which is not in private_network_ids.", network))
				}
			}
		}
	}
	if !m.PrivateNetworkBootURLs.IsNull() && !m.PrivateNetworkBootURLs.IsUnknown() && !m.PrivateNetworkIDs.IsUnknown() {
		ids, err := setToStrings(ctx, m.PrivateNetworkIDs)
		if err == nil {
			for network := range m.PrivateNetworkBootURLs.Elements() {
				if !slices.Contains(ids, network) {
					resp.Diagnostics.AddAttributeError(path.Root("private_network_boot_urls"), "Not a network of this Server",
						fmt.Sprintf("private_network_boot_urls names %q, which is not in private_network_ids.", network))
				}
			}
		}
	}
	if hasOS && (!m.Firmware.IsNull() || !m.TPM.IsNull()) {
		resp.Diagnostics.AddAttributeError(path.Root("firmware"), "Not with a platform Operating System", "firmware and tpm are only for custom_operating_system_id or install_media_ids: a platform Operating System boots as its image does.")
	}
	if !m.RestoreFromDiskBackupID.IsNull() && (!m.Firmware.IsNull() || !m.TPM.IsNull()) {
		resp.Diagnostics.AddAttributeError(path.Root("firmware"), "Not with a restore", "restore_from_disk_backup_id keeps the firmware and tpm of the Server the backup came from.")
	}
	if hasCustom && !m.RestoreFromDiskBackupID.IsNull() && !m.RestoreFromDiskBackupID.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("custom_operating_system_id"), "Conflicting arguments",
			"custom_operating_system_id cannot be combined with restore_from_disk_backup_id.")
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ModifyPlan marks the address attributes unknown when own_prefix changes: the
// resize that buys or gives up the /64 gives the Server a new address, so the
// state's values must not be carried over by UseStateForUnknown.
func (r *serverResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, prior serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() || plan.OwnPrefix.IsUnknown() || plan.OwnPrefix.Equal(prior.OwnPrefix) {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("ipv6_prefix"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("ssh_address"), types.StringUnknown())...)
}

func (r *serverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

func tierToProto(s string) (phronv1.ServerTier, error) {
	switch strings.ToLower(s) {
	case "", "shared":
		return phronv1.ServerTier_SERVER_TIER_SHARED, nil
	case "dedicated":
		return phronv1.ServerTier_SERVER_TIER_DEDICATED, nil
	case "lite":
		return phronv1.ServerTier_SERVER_TIER_LITE, nil
	}
	return phronv1.ServerTier_SERVER_TIER_UNSPECIFIED, fmt.Errorf("tier must be \"shared\", \"dedicated\" or \"lite\", got %q", s)
}

func tierFromProto(t phronv1.ServerTier) string {
	switch t {
	case phronv1.ServerTier_SERVER_TIER_DEDICATED:
		return "dedicated"
	case phronv1.ServerTier_SERVER_TIER_LITE:
		return "lite"
	}
	return "shared"
}

func uplinkToProto(s string) (phronv1.ServerUplink, error) {
	switch strings.ToLower(s) {
	case "", "1gbps":
		return phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED, nil
	case "10gbps":
		return phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED, nil
	}
	return phronv1.ServerUplink_SERVER_UPLINK_UNSPECIFIED, fmt.Errorf("uplink must be \"1gbps\" or \"10gbps\", got %q", s)
}

// uplinkFromProto never answers UNSPECIFIED: the API's default is the 1 Gbps uplink.
func uplinkFromProto(u phronv1.ServerUplink) string {
	if u == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		return "10gbps"
	}
	return "1gbps"
}

func (m *serverModel) size() (*phronv1.ServerSize, error) {
	tier, err := tierToProto(m.Tier.ValueString())
	if err != nil {
		return nil, err
	}
	return &phronv1.ServerSize{
		Tier:      tier,
		Vcpus:     int32(m.VCPUs.ValueInt64()),
		MemoryGib: int32(m.MemoryGiB.ValueInt64()),
		DiskGib:   int32(m.DiskGiB.ValueInt64()),
	}, nil
}

func (m *serverModel) sizeChangedFrom(prior *serverModel) bool {
	return m.Tier.ValueString() != prior.Tier.ValueString() ||
		m.VCPUs.ValueInt64() != prior.VCPUs.ValueInt64() ||
		m.MemoryGiB.ValueInt64() != prior.MemoryGiB.ValueInt64() ||
		m.DiskGiB.ValueInt64() != prior.DiskGiB.ValueInt64()
}

// applyServer copies what the API reports into the model. The computed
// attributes are always set; with full, the configurable ones are taken from
// the API too (Read), otherwise the plan's values stay (Create and Update).
func applyServer(ctx context.Context, m *serverModel, s *phronv1.Server, full bool) {
	m.ID = types.StringValue(s.GetId())
	m.State = types.StringValue(enumWord("SERVER_STATE_", s.GetState().String()))
	m.Power = types.StringValue(enumWord("SERVER_POWER_", s.GetPower().String()))
	m.IPv6Prefix = types.StringValue(s.GetIpv6Prefix())
	m.SSHAddress = types.StringValue(s.GetSshAddress())
	m.WorkspaceID = types.StringValue(s.GetWorkspaceId())
	m.OwnPrefix = types.BoolValue(s.GetOwnPrefix())
	m.ScheduledDiskBackups = types.BoolValue(s.GetScheduledDiskBackupsEnrolled())
	m.Firmware = types.StringValue(firmwareWord(s.GetFirmware()))
	m.TPM = types.BoolValue(s.GetTpm())
	media := make([]attr.Value, 0, len(s.GetInstallMedia()))
	for _, im := range s.GetInstallMedia() {
		media = append(media, types.StringValue(im.GetInstallMediaId()))
	}
	m.InstallMedia = types.ListValueMust(types.StringType, media)
	// The series is empty exactly when the processor is not known yet; then
	// the configured or previous value stays.
	if sc := s.GetSeriesCode(); sc != "" {
		m.SeriesCode = types.StringValue(sc)
	} else if m.SeriesCode.IsUnknown() || m.SeriesCode.IsNull() {
		m.SeriesCode = types.StringValue("")
	}
	if !full {
		return
	}
	m.Name = types.StringValue(s.GetName())
	m.Location = types.StringValue(s.GetLocation())
	if os := s.GetOperatingSystem(); os != nil && os.GetId() != "" && m.CustomOSID.IsNull() {
		m.OperatingSystemID = types.StringValue(os.GetId())
	}
	if sz := s.GetSize(); sz != nil {
		m.Tier = types.StringValue(tierFromProto(sz.GetTier()))
		m.VCPUs = types.Int64Value(int64(sz.GetVcpus()))
		m.MemoryGiB = types.Int64Value(int64(sz.GetMemoryGib()))
		m.DiskGiB = types.Int64Value(int64(sz.GetDiskGib()))
	}
	m.Uplink = types.StringValue(uplinkFromProto(s.GetUplink()))
	if keys := s.GetSshKeyIds(); len(keys) > 0 {
		m.SSHKeyIDs = stringsToSet(keys)
	}
	m.PrivateNetworkAllowed = readAllowedAddresses(ctx, m.PrivateNetworkAllowed, s)
	m.PrivateNetworkBootURLs = readBootURLs(ctx, m.PrivateNetworkBootURLs, s)
}

// waitServer polls GetServer until done reports true. A DELETED or FAILED
// Server ends the wait with an error unless done accepts it first.
func (r *serverResource) waitServer(ctx context.Context, id, what string, done func(*phronv1.Server) bool) (*phronv1.Server, error) {
	var last *phronv1.Server
	err := pollUntil(ctx, what, serverTimeout, func(ctx context.Context) (bool, error) {
		res, err := r.clients.Server.GetServer(ctx, connect.NewRequest(&phronv1.GetServerRequest{ServerId: id}))
		if err != nil {
			return false, err
		}
		last = res.Msg.GetServer()
		if done(last) {
			return true, nil
		}
		switch last.GetState() {
		case phronv1.ServerState_SERVER_STATE_FAILED:
			return false, fmt.Errorf("server %s failed", id)
		case phronv1.ServerState_SERVER_STATE_DELETING, phronv1.ServerState_SERVER_STATE_DELETED:
			return false, fmt.Errorf("server %s is being deleted", id)
		}
		return false, nil
	})
	return last, err
}

func serverReady(s *phronv1.Server) bool {
	return s.GetState() == phronv1.ServerState_SERVER_STATE_RUNNING && !s.GetResizing() && !s.GetRestoring()
}

// doCreate creates the Server and waits until it runs. The model gets its id
// as soon as the API accepted the request, so a failed wait still leaves the
// Server in state (tainted) and the next apply replaces it.
func (r *serverResource) doCreate(ctx context.Context, m *serverModel, diags *diag.Diagnostics) error {
	size, err := m.size()
	if err != nil {
		return err
	}
	uplink, err := uplinkToProto(m.Uplink.ValueString())
	if err != nil {
		return err
	}
	// Taken before applyServer copies the API's answers into the model: a new Server is not enrolled.
	enrol := m.ScheduledDiskBackups.ValueBool()
	keys, err := setToStrings(ctx, m.SSHKeyIDs)
	if err != nil {
		return err
	}
	networks, err := setToStrings(ctx, m.PrivateNetworkIDs)
	if err != nil {
		return err
	}
	var media []string
	if !m.InstallMediaIDs.IsNull() && !m.InstallMediaIDs.IsUnknown() {
		if d := m.InstallMediaIDs.ElementsAs(ctx, &media, false); d.HasError() {
			return fmt.Errorf("reading install_media_ids: %s", d.Errors()[0].Detail())
		}
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	req := &phronv1.CreateServerRequest{
		Name:                    m.Name.ValueString(),
		OperatingSystemId:       m.OperatingSystemID.ValueString(),
		CustomOperatingSystemId: m.CustomOSID.ValueString(),
		SshKeyIds:               keys,
		RequestId:               requestID,
		Size:                    size,
		RestoreFromDiskBackupId: m.RestoreFromDiskBackupID.ValueString(),
		Location:                m.Location.ValueString(),
		WorkspaceId:             m.WorkspaceID.ValueString(),
		UserData:                m.UserData.ValueString(),
		PrivateNetworkIds:       networks,
		SeriesCode:              m.SeriesCode.ValueString(),
		OwnPrefix:               m.OwnPrefix.ValueBool(),
		Uplink:                  uplink,
		InstallMediaIds:         media,
		Firmware:                firmwareToProto(m.Firmware.ValueString()),
	}
	if !m.TPM.IsNull() && !m.TPM.IsUnknown() {
		tpm := m.TPM.ValueBool()
		req.Tpm = &tpm
	}
	var created *phronv1.Server
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.CreateServer(ctx, connect.NewRequest(req))
		if err != nil {
			return err
		}
		created = res.Msg.GetServer()
		return nil
	})
	if err != nil {
		return err
	}
	applyServer(ctx, m, created, false)

	final, err := r.waitServer(ctx, created.GetId(), "the server to be running", serverReady)
	if final != nil {
		applyServer(ctx, m, final, false)
	}
	if err != nil {
		return err
	}
	warnUplinkNotSetUp(diags, m.Uplink.ValueString(), final)
	if err := r.doAllowedAddresses(ctx, m, &serverModel{}); err != nil {
		return err
	}
	if err := r.doBootURLs(ctx, m, &serverModel{}); err != nil {
		return err
	}
	if !enrol {
		return nil
	}
	return r.setScheduledDiskBackups(ctx, m, true)
}

func (r *serverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Unknown computed values must not reach state if the create fails early.
	m.ID, m.State, m.Power = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
	err := r.doCreate(ctx, &m, &resp.Diagnostics)
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Server failed", err)
	}
	if !m.ID.IsUnknown() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

// doRead refreshes the model; it reports gone=true when the Server no longer
// exists (NotFound, or state DELETED).
func (r *serverResource) doRead(ctx context.Context, m *serverModel) (gone bool, err error) {
	res, err := r.clients.Server.GetServer(ctx, connect.NewRequest(&phronv1.GetServerRequest{ServerId: m.ID.ValueString()}))
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	s := res.Msg.GetServer()
	if s.GetState() == phronv1.ServerState_SERVER_STATE_DELETED {
		return true, nil
	}
	applyServer(ctx, m, s, true)
	return false, nil
}

func (r *serverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Server failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// doUpdate applies the changes that do not replace the Server: the size, the
// series, own_prefix and the uplink tier (doResize), then the scheduled disk
// backups. Everything else forces a replacement, so these are the only things
// that can differ between state and plan.
func (r *serverResource) doUpdate(ctx context.Context, plan *serverModel, prior *serverModel, diags *diag.Diagnostics) error {
	// Taken before a step copies what the API reports into the plan.
	wantUplink := plan.Uplink.ValueString()
	wantBackups := plan.ScheduledDiskBackups.ValueBool()
	if err := r.doAllowedAddresses(ctx, plan, prior); err != nil {
		return err
	}
	if err := r.doBootURLs(ctx, plan, prior); err != nil {
		return err
	}
	if err := r.doInstallMedia(ctx, plan, prior); err != nil {
		return err
	}
	if err := r.doResize(ctx, plan, prior, wantUplink, diags); err != nil {
		return err
	}
	if wantBackups != prior.ScheduledDiskBackups.ValueBool() {
		if err := r.setScheduledDiskBackups(ctx, plan, wantBackups); err != nil {
			return err
		}
	}
	// A change no step above reads the Server back for (only the allowed addresses, whose call answers the
	// attachment, not the Server) leaves state and power unknown, which Terraform refuses after an apply.
	if plan.State.IsUnknown() || plan.Power.IsUnknown() {
		res, err := r.clients.Server.GetServer(ctx, connect.NewRequest(&phronv1.GetServerRequest{ServerId: plan.ID.ValueString()}))
		if err != nil {
			return err
		}
		applyServer(ctx, plan, res.Msg.GetServer(), false)
	}
	return nil
}

// doResize resizes the Server, moves it to another series, or buys or gives up
// its own /64. A series change carries the configured size in the same restart,
// after a quote has checked the series sells it. A changed own_prefix or uplink
// tier (wantUplink) is sent in a ResizeServer after it, because ChangeServerSeries
// takes neither; a resize that only changes the uplink keeps the Server's size.
func (r *serverResource) doResize(ctx context.Context, plan *serverModel, prior *serverModel, wantUplink string, diags *diag.Diagnostics) error {
	size, err := plan.size()
	if err != nil {
		return err
	}
	uplink, err := uplinkToProto(wantUplink)
	if err != nil {
		return err
	}
	id := prior.ID.ValueString()
	// Taken before applyServer overwrites the plan's own_prefix with what the API reports.
	wantPrefix := plan.OwnPrefix.ValueBool()
	prefixChanged := !plan.OwnPrefix.IsUnknown() && !plan.OwnPrefix.IsNull() && wantPrefix != prior.OwnPrefix.ValueBool()
	uplinkChanged := wantUplink != prior.Uplink.ValueString()
	if target := plan.SeriesCode.ValueString(); target != "" && target != prior.SeriesCode.ValueString() {
		requestID, err := newRequestID()
		if err != nil {
			return err
		}
		// The configuration's size is always sent, so the request equals what was quoted and checked below; the
		// API's own default (the size the series sells nearest the Server's) would silently differ from it.
		change := &phronv1.ChangeServerSeriesRequest{ServerId: id, SeriesCode: target, RequestId: requestID, Size: size}
		if err := r.checkSeriesChange(ctx, id, target, size, wantPrefix); err != nil {
			return err
		}
		res, err := r.clients.Server.ChangeServerSeries(ctx, connect.NewRequest(change))
		if err != nil {
			return err
		}
		applyServer(ctx, plan, res.Msg.GetServer(), false)
		final, err := r.waitServer(ctx, id, "the series change to finish", func(s *phronv1.Server) bool {
			return s.GetSeriesCode() == target && !s.GetResizing() && (s.GetState() == phronv1.ServerState_SERVER_STATE_RUNNING || s.GetState() == phronv1.ServerState_SERVER_STATE_STOPPED)
		})
		if final != nil {
			applyServer(ctx, plan, final, false)
		}
		if err != nil || (!prefixChanged && !uplinkChanged) {
			return err
		}
	}
	// Neither the size, the /64 nor the uplink changed: a scheduled disk backups update has nothing to resize.
	if !prefixChanged && !uplinkChanged && !plan.sizeChangedFrom(prior) {
		return nil
	}
	resize := &phronv1.ResizeServerRequest{ServerId: id, Size: size}
	// Sent only when it changes: unset, the API keeps the Server's tier.
	if uplinkChanged {
		resize.Uplink = uplink
	}
	// own_prefix = true is always sent explicitly. Absent, the API keeps the
	// Server's /64 only at a size from the series' threshold on and removes it
	// below, which would leave the Server without the /64 the configuration
	// asks for. Sent, a size below the threshold is refused (INVALID_ARGUMENT,
	// sentence about the own IPv6 /64) before anything changes. false is sent only when the
	// Server has a /64 to give up.
	if prefixChanged || wantPrefix {
		resize.OwnPrefix = &wantPrefix
	}
	res, err := r.clients.Server.ResizeServer(ctx, connect.NewRequest(resize))
	if err != nil {
		return err
	}
	applyServer(ctx, plan, res.Msg.GetServer(), false)
	final, err := r.waitServer(ctx, id, "the resize to finish", func(s *phronv1.Server) bool {
		if prefixChanged && (s.GetOwnPrefix() != wantPrefix || s.GetIpv6Prefix() == "") {
			return false
		}
		return !s.GetResizing() && (s.GetState() == phronv1.ServerState_SERVER_STATE_RUNNING || s.GetState() == phronv1.ServerState_SERVER_STATE_STOPPED)
	})
	if final != nil {
		applyServer(ctx, plan, final, false)
	}
	if err == nil && uplinkChanged {
		warnUplinkNotSetUp(diags, wantUplink, final)
	}
	return err
}

// warnUplinkNotSetUp warns when the Server does not hold the 10gbps uplink the configuration asked for. With no
// 10 Gbit room in its series and Location the API creates or resizes the Server on 1gbps and sets the link up
// later. The state keeps the configured value, so the plan stays stable; a refresh reads the tier the Server
// holds, so the next plan shows the change again and the next apply retries it.
func warnUplinkNotSetUp(diags *diag.Diagnostics, want string, s *phronv1.Server) {
	if want != "10gbps" || s == nil || s.GetUplink() == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		return
	}
	diags.AddWarning("10 Gbps not set up yet",
		"No host with a 10 Gbit link in the Server's series and Location has room, so the Server runs on 1gbps. "+
			"Setting up 10 Gbps for this Server usually takes 1-2 business days; it runs on 1gbps until then. "+
			"Run terraform apply again after that.")
}

// checkSeriesChange quotes the series change to target at the configured size and fails, before anything
// changes, when the API's answer is not what the configuration asks for: the series cannot sell the Server, it
// sells the vCPUs with other memory or disk than the configured (another series sells other figures; the error
// names them so the configuration can be set to them), or the change would remove the /64 the configuration
// asks for.
func (r *serverResource) checkSeriesChange(ctx context.Context, id, target string, size *phronv1.ServerSize, wantPrefix bool) error {
	res, err := r.clients.Server.QuoteServerSeriesChange(ctx, connect.NewRequest(&phronv1.QuoteServerSeriesChangeRequest{ServerId: id, Size: size}))
	if err != nil {
		return err
	}
	for _, o := range res.Msg.GetOptions() {
		if o.GetSeries().GetCode() != target {
			continue
		}
		t := o.GetTargetSize()
		if t == nil {
			return fmt.Errorf("%s: series: series %s cannot take this Server: %s The Server keeps its series and nothing was changed",
				connect.CodeInvalidArgument, target, o.GetNoRoomReason())
		}
		if t.GetTier() != size.GetTier() || t.GetVcpus() != size.GetVcpus() || t.GetMemoryGib() != size.GetMemoryGib() || t.GetDiskGib() != size.GetDiskGib() {
			return fmt.Errorf("%s: memory_gib, disk_gib: series %s does not sell this size; the nearest it sells for %d vCPUs is %d GiB memory with at least %d GiB disk. Set memory_gib = %d and disk_gib = %d (a disk never shrinks) to move the Server there; the Server keeps its series and nothing was changed",
				connect.CodeInvalidArgument, target, size.GetVcpus(), t.GetMemoryGib(), t.GetDiskGib(), t.GetMemoryGib(), t.GetDiskGib())
		}
		if wantPrefix && o.GetOwnPrefixRemoved() {
			return fmt.Errorf("%s: own_prefix: this size is below the threshold of series %s for an own /64, so the series change would remove it; the Server keeps its series and nothing was changed. Set own_prefix = false to give the /64 up, or choose a size from the threshold on",
				connect.CodeInvalidArgument, target)
		}
	}
	return nil
}

func (r *serverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	if err := r.doUpdate(ctx, &plan, &prior, &resp.Diagnostics); err != nil {
		addErr(&resp.Diagnostics, "Updating the Server failed", err)
		// The plan holds what the API reports for the steps that went through, so the state keeps those and not
		// the configuration.
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// allowedAddressesOf reads private_network_allowed_addresses: network id to its addresses, sorted.
func allowedAddressesOf(ctx context.Context, m types.Map) (map[string][]string, error) {
	out := map[string][]string{}
	if m.IsNull() || m.IsUnknown() {
		return out, nil
	}
	var raw map[string]types.Set
	if d := m.ElementsAs(ctx, &raw, false); d.HasError() {
		return nil, fmt.Errorf("reading private_network_allowed_addresses: %s", d.Errors()[0].Detail())
	}
	for network, set := range raw {
		list, err := setToStrings(ctx, set)
		if err != nil {
			return nil, err
		}
		slices.Sort(list)
		out[network] = list
	}
	return out, nil
}

// allowedAddressesValue is the attribute's value for a map from network id to addresses.
func allowedAddressesValue(in map[string][]string) types.Map {
	elems := make(map[string]attr.Value, len(in))
	for network, list := range in {
		elems[network] = stringsToSet(list)
	}
	return types.MapValueMust(types.SetType{ElemType: types.StringType}, elems)
}

// readAllowedAddresses is what a refresh sets: a network the configuration or the state names, with what the platform
// has for it (an empty set when none), and any other network that has allowed addresses, so a change made outside
// Terraform shows as a difference. Null stays null while no network has any and none is named.
func readAllowedAddresses(ctx context.Context, prior types.Map, s *phronv1.Server) types.Map {
	known, err := allowedAddressesOf(ctx, prior)
	if err != nil {
		return prior
	}
	out := map[string][]string{}
	for network := range known {
		out[network] = nil
	}
	for _, n := range s.GetPrivateNetworks() {
		list := slices.Clone(n.GetAllowedAddresses())
		slices.Sort(list)
		if _, named := known[n.GetPrivateNetworkId()]; named || len(list) > 0 {
			out[n.GetPrivateNetworkId()] = list
		}
	}
	if len(out) == 0 && prior.IsNull() {
		return prior
	}
	return allowedAddressesValue(out)
}

// doAllowedAddresses sets the allowed addresses the plan has and the prior state lacks or differs in, and clears those a
// network no longer names. The API takes them in any power state of a built Server.
func (r *serverResource) doAllowedAddresses(ctx context.Context, plan *serverModel, prior *serverModel) error {
	want, err := allowedAddressesOf(ctx, plan.PrivateNetworkAllowed)
	if err != nil {
		return err
	}
	had, err := allowedAddressesOf(ctx, prior.PrivateNetworkAllowed)
	if err != nil {
		return err
	}
	for network, list := range want {
		if slices.Equal(list, had[network]) {
			continue
		}
		if err := r.setAllowedAddresses(ctx, plan.ID.ValueString(), network, list); err != nil {
			return err
		}
	}
	for network, list := range had {
		if _, kept := want[network]; !kept && len(list) > 0 {
			if err := r.setAllowedAddresses(ctx, plan.ID.ValueString(), network, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *serverResource) setAllowedAddresses(ctx context.Context, serverID, networkID string, list []string) error {
	return retryUnavailable(ctx, func() error {
		_, err := r.clients.Server.UpdatePrivateNetworkAttachment(ctx, connect.NewRequest(&phronv1.UpdatePrivateNetworkAttachmentRequest{
			ServerId:         serverID,
			PrivateNetworkId: networkID,
			AllowedAddresses: list,
		}))
		return err
	})
}

// bootURLsOf reads private_network_boot_urls: network id to its boot URL ("" for none).
func bootURLsOf(ctx context.Context, m types.Map) (map[string]string, error) {
	out := map[string]string{}
	if m.IsNull() || m.IsUnknown() {
		return out, nil
	}
	var raw map[string]types.String
	if d := m.ElementsAs(ctx, &raw, false); d.HasError() {
		return nil, fmt.Errorf("reading private_network_boot_urls: %s", d.Errors()[0].Detail())
	}
	for network, url := range raw {
		out[network] = strings.TrimSpace(url.ValueString())
	}
	return out, nil
}

// bootURLsValue is the attribute's value for a map from network id to boot URL.
func bootURLsValue(in map[string]string) types.Map {
	elems := make(map[string]attr.Value, len(in))
	for network, url := range in {
		elems[network] = types.StringValue(url)
	}
	return types.MapValueMust(types.StringType, elems)
}

// readBootURLs is what a refresh sets: a network the configuration or the state names, with what the platform has for it
// (an empty string when none), and any other network that has a boot URL, so a change made outside Terraform shows as a
// difference. Null stays null while no network has one and none is named.
func readBootURLs(ctx context.Context, prior types.Map, s *phronv1.Server) types.Map {
	known, err := bootURLsOf(ctx, prior)
	if err != nil {
		return prior
	}
	out := map[string]string{}
	for network := range known {
		out[network] = ""
	}
	for _, n := range s.GetPrivateNetworks() {
		url := n.GetBootUrl()
		if _, named := known[n.GetPrivateNetworkId()]; named || url != "" {
			out[n.GetPrivateNetworkId()] = url
		}
	}
	if len(out) == 0 && prior.IsNull() {
		return prior
	}
	return bootURLsValue(out)
}

// doBootURLs sets the boot URLs the plan has and the prior state lacks or differs in, and removes those a network no longer
// names. UpdatePrivateNetworkAttachment replaces the allowed addresses whole, so each call carries the plan's list for that
// network. The API takes a boot URL in any power state of a built Server and offers it from the Server's next start.
func (r *serverResource) doBootURLs(ctx context.Context, plan *serverModel, prior *serverModel) error {
	want, err := bootURLsOf(ctx, plan.PrivateNetworkBootURLs)
	if err != nil {
		return err
	}
	had, err := bootURLsOf(ctx, prior.PrivateNetworkBootURLs)
	if err != nil {
		return err
	}
	allowed, err := allowedAddressesOf(ctx, plan.PrivateNetworkAllowed)
	if err != nil {
		return err
	}
	for network, url := range want {
		if url == had[network] {
			continue
		}
		if err := r.setBootURL(ctx, plan.ID.ValueString(), network, allowed[network], url); err != nil {
			return err
		}
	}
	for network, url := range had {
		if _, kept := want[network]; !kept && url != "" {
			if err := r.setBootURL(ctx, plan.ID.ValueString(), network, allowed[network], ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *serverResource) setBootURL(ctx context.Context, serverID, networkID string, allowed []string, url string) error {
	return retryUnavailable(ctx, func() error {
		_, err := r.clients.Server.UpdatePrivateNetworkAttachment(ctx, connect.NewRequest(&phronv1.UpdatePrivateNetworkAttachmentRequest{
			ServerId:         serverID,
			PrivateNetworkId: networkID,
			AllowedAddresses: allowed,
			BootUrl:          &url,
		}))
		return err
	})
}

// doInstallMedia attaches the installer images the configuration adds and detaches the ones it drops, in place: the
// API takes both in any power state. It detaches first, so that a swap of the two slots fits.
func (r *serverResource) doInstallMedia(ctx context.Context, plan *serverModel, prior *serverModel) error {
	want, err := installMediaIDsOf(ctx, plan.InstallMediaIDs)
	if err != nil {
		return err
	}
	have, err := installMediaIDsOf(ctx, prior.InstallMediaIDs)
	if err != nil {
		return err
	}
	detach, attach := installMediaChanges(want, have)
	id := prior.ID.ValueString()
	for _, mediaID := range detach {
		res, err := r.clients.Server.DetachInstallMedia(ctx, connect.NewRequest(&phronv1.DetachInstallMediaRequest{ServerId: id, InstallMediaId: mediaID}))
		if err != nil {
			return err
		}
		applyServer(ctx, plan, res.Msg.GetServer(), false)
	}
	for _, mediaID := range attach {
		res, err := r.clients.Server.AttachInstallMedia(ctx, connect.NewRequest(&phronv1.AttachInstallMediaRequest{ServerId: id, InstallMediaId: mediaID}))
		if err != nil {
			return err
		}
		applyServer(ctx, plan, res.Msg.GetServer(), false)
	}
	return nil
}

// installMediaChanges names the installer images to detach and to attach to turn have into want.
func installMediaChanges(want, have []string) (detach, attach []string) {
	for _, mediaID := range have {
		if !slices.Contains(want, mediaID) {
			detach = append(detach, mediaID)
		}
	}
	for _, mediaID := range want {
		if !slices.Contains(have, mediaID) {
			attach = append(attach, mediaID)
		}
	}
	return detach, attach
}

// installMediaIDsOf reads an install_media_ids list; null or unknown is no images.
func installMediaIDsOf(ctx context.Context, list types.List) ([]string, error) {
	if list.IsNull() || list.IsUnknown() {
		return nil, nil
	}
	var ids []string
	if d := list.ElementsAs(ctx, &ids, false); d.HasError() {
		return nil, fmt.Errorf("reading install_media_ids: %s", d.Errors()[0].Detail())
	}
	return ids, nil
}

// setScheduledDiskBackups enrols the Server in scheduled disk backups, or
// unenrols it, and takes the Server the API answers with.
func (r *serverResource) setScheduledDiskBackups(ctx context.Context, m *serverModel, enrol bool) error {
	id := m.ID.ValueString()
	if enrol {
		res, err := r.clients.Server.EnrollServerDiskBackups(ctx, connect.NewRequest(&phronv1.EnrollServerDiskBackupsRequest{ServerId: id}))
		if err != nil {
			return err
		}
		applyServer(ctx, m, res.Msg.GetServer(), false)
		return nil
	}
	res, err := r.clients.Server.UnenrollServerDiskBackups(ctx, connect.NewRequest(&phronv1.UnenrollServerDiskBackupsRequest{ServerId: id}))
	if err != nil {
		return err
	}
	applyServer(ctx, m, res.Msg.GetServer(), false)
	return nil
}

// doDelete deletes the Server and waits until it is gone.
func (r *serverResource) doDelete(ctx context.Context, id string) error {
	_, err := r.clients.Server.DeleteServer(ctx, connect.NewRequest(&phronv1.DeleteServerRequest{ServerId: id}))
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return pollUntil(ctx, "the server to be deleted", serverTimeout, func(ctx context.Context) (bool, error) {
		res, err := r.clients.Server.GetServer(ctx, connect.NewRequest(&phronv1.GetServerRequest{ServerId: id}))
		if isNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return res.Msg.GetServer().GetState() == phronv1.ServerState_SERVER_STATE_DELETED, nil
	})
}

func (r *serverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doDelete(ctx, m.ID.ValueString()); err != nil {
		addErr(&resp.Diagnostics, "Deleting the Server failed", err)
	}
}

func (r *serverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

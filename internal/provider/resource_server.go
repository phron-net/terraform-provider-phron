package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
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
	Commitment              types.Int64  `tfsdk:"commitment"`
	UserData                types.String `tfsdk:"user_data"`
	RestoreFromDiskBackupID types.String `tfsdk:"restore_from_disk_backup_id"`
	State                   types.String `tfsdk:"state"`
	Power                   types.String `tfsdk:"power"`
	IPv6Prefix              types.String `tfsdk:"ipv6_prefix"`
	SSHAddress              types.String `tfsdk:"ssh_address"`
	DiskMissing             types.Bool   `tfsdk:"disk_missing"`
	FailedRestoreReason     types.String `tfsdk:"failed_restore_reason"`
	FailedRestoreEndedAt    types.String `tfsdk:"failed_restore_ended_at"`
	FailedRestoreBackupID   types.String `tfsdk:"failed_restore_disk_backup_id"`
	ResizeGivenUpAt         types.String `tfsdk:"resize_given_up_at"`
	SeriesCode              types.String `tfsdk:"series_code"`
	OwnPrefix               types.Bool   `tfsdk:"own_prefix"`
	FreshOwnPrefix          types.Bool   `tfsdk:"fresh_own_prefix"`
	Uplink                  types.String `tfsdk:"uplink"`
	ScheduledDiskBackups    types.Bool   `tfsdk:"scheduled_disk_backups"`
	IPv6ReverseDNS          types.String `tfsdk:"ipv6_reverse_dns"`
	NewIPv4Addresses        types.Int64  `tfsdk:"new_ipv4_addresses"`
	IPv4AddressIDs          types.List   `tfsdk:"ipv4_address_ids"`
	DeleteIPv4Addresses     types.Bool   `tfsdk:"delete_ipv4_addresses"`
	IPv4Addresses           types.List   `tfsdk:"ipv4_addresses"`
	ExtraDiskGiB            types.List   `tfsdk:"extra_disk_gib"`
	ExtraDisks              types.List   `tfsdk:"extra_disks"`
}

func (r *serverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (r *serverResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Phron Server: a virtual server with a public IPv6 address block of its own (a /120 block, free, or an own /64 that is bought with own_prefix), billed hourly. Creating it waits until the Server is running; destroying it deletes the Server and its disk for good. Its disk backups can still be restored for a while, into a new Server (restore_from_disk_backup_id starts from one): an on-demand one for seven days after the destroy, a scheduled one until seven days after it was taken, a \"Before restore\" copy until it expires. A Server deleted because the balance ran out loses its disk backups at once, except one that is the only copy of its disk.",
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
				Description: "Buy the Server its own IPv6 /64, billed hourly on top of the Server's size (see own_prefix_hourly_price of the phron_server_quote data source), instead of the free /120 block of addresses every Server has otherwise. Every size may buy one where the currency has a rate for it (phron_server_quote answers own_prefix_eligible); the API refuses the create or resize otherwise. " +
					"Changing it later is an in-place update through ResizeServer, and it changes the Server's IPv6 address (ipv6_prefix and ssh_address) and restarts a running Server: the address you had stops working, so update DNS records and firewall rules that name it. " +
					"Left out or false, the attribute gives a bought /64 up at the next apply (the default is false): the Server then gets a /120 block, again with a new address. A resize or series change never removes a bought /64 by itself.",
			},
			"fresh_own_prefix": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Buy the own /64 (own_prefix) fresh instead of taking one back. A /64 that one of the Organization's Servers lets go comes back to the Organization for ten days: a plain purchase in the same Location takes the most recently released one back, free. " +
					"A fresh purchase gives that /64 up for good and costs the one-time switch fee, once, billed to the Workspace. With no /64 to take back, the purchase is a plain one and costs nothing. " +
					"It applies only to the purchase of an own /64: when the Server is created with own_prefix = true, or in the update that sets own_prefix from false to true. With own_prefix false, or on a Server that already has its own /64, it has no effect. The API does not report it, so the state keeps the configured value, and changing it alone changes nothing in Phron.",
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
			"ipv6_reverse_dns": schema.StringAttribute{
				Optional:   true,
				Validators: []validator.String{reverseDNSValidator{}},
				Description: "The reverse DNS name (PTR record) of the Server's IPv6 address, for example \"mail.example.com\": a host name of dot-separated labels of 1 to 63 ASCII letters, digits and hyphens, at most 253 characters, not an IP address; one trailing dot is allowed and ignored. Leave it out, or set it to \"\", for no name: an IPv6 address with no name has no PTR record at all. " +
					"Set after the Server runs and changed in place, without a restart. It names the IPv6 address the Server's system is given by cloud-init (the address ssh_address shows); a system that builds its own address from its MAC (an installer, or a Custom Operating System without cloud-init, on an own /64) does not use it. " +
					"A new name can take a few minutes to show everywhere, since resolvers cache answers. Forward DNS (the AAAA record) is yours to set; many mail servers want it to match. A Server that is locked or failed refuses the change. Your organization can change reverse DNS names five times an hour, IPv6 and IPv4 names together; a further change fails with a message that says how many minutes to wait.",
			},
			"new_ipv4_addresses": schema.Int64Attribute{
				Optional:   true,
				Computed:   true,
				Default:    int64default.StaticInt64(0),
				Validators: []validator.Int64{int64validator.Between(0, 8)},
				Description: "How many new IPv4 Addresses to buy in the Server's location and attach to it at creation, from 0 to 8 (default 0). The first one becomes the Server's main IPv4. The Server is created with all of them or none: when one cannot be bought, the apply fails with the reason and nothing is created or billed. " +
					"It is set at creation only: a change of it on an existing Server is refused when the plan is made, and never replaces the Server. The addresses are not managed by this resource after the create: destroying the Server detaches them and keeps them, billed as before. To manage an address's lifecycle, use phron_ipv4_address (import it by its id; the Server's ipv4_addresses lists the addresses).",
			},
			"ipv4_address_ids": schema.ListAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.List{listvalidator.SizeAtMost(8)},
				Description: "The ids of IPv4 Addresses the Workspace already holds (phron_ipv4_address.id), in the Server's location and attached to no Server, to attach to the Server at creation, before the new_ipv4_addresses ones: the first is the Server's main IPv4, and at most eight in all with new_ipv4_addresses. The Server is created with all of them or none; a held address that another Server has, or that is retired or not the Workspace's, fails the apply. " +
					"Set at creation only: a change of it on an existing Server is refused when the plan is made, and never replaces the Server. An address that its own phron_ipv4_address resource manages is attached by that resource's server_id instead, so do not name it here.",
			},
			"delete_ipv4_addresses": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Whether destroying the Server also deletes the IPv4 Addresses attached to it, those bought with new_ipv4_addresses included. " +
					"The default, false, keeps them: they are detached and stay held and billed until deleted (an address bought with new_ipv4_addresses has no resource of its own, so nothing in the configuration deletes it later). " +
					"A deleted address comes back to your organization on its next IPv4 purchase in the same location for ten days. " +
					"The destroy reads this value from the state, so set it and apply first (that apply changes nothing in Phron), then destroy. " +
					"An address that its own phron_ipv4_address resource manages should be destroyed by that resource instead.",
			},
			"ipv4_addresses": schema.ListAttribute{
				Computed:      true,
				ElementType:   types.StringType,
				Description:   "The IPv4 addresses attached to the Server, its main one first. Empty for a Server with none, which is reachable over IPv6 only. Read from the API on each refresh, so an address attached or detached with phron_ipv4_address shows here after the next refresh.",
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"tier": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("shared"),
				Description:   "The Server tier: \"shared\" (Standard, the default), \"dedicated\" (Dedicated) or \"lite\" (Lite). Lite vCPUs share processor time like Standard ones at a lower price, and a Lite Server's memory may be slower under pressure on its host. A Lite Server is sold only with a commitment: set commitment. Changing the Server tier replaces the Server.",
				PlanModifiers: replace,
			},
			"vcpus": schema.Int64Attribute{
				Required:    true,
				Description: "Number of vCPUs. The largest number depends on the Location and the disk kind; a size not offered there is refused with what would work. Changing the size resizes the Server in place (the disk can grow, never shrink). On a Lite Server, a resize that adds vCPUs, memory or disk that the Organization's commitments do not cover buys them with the Server's commitment (see commitment); the plan shows the amount.",
			},
			"memory_gib": schema.Int64Attribute{
				Required:    true,
				Description: "Memory in GiB. It must be an amount the series sells for the vCPUs, a range or fixed figures (the console's create page and the pricing listing show them).",
			},
			"disk_gib": schema.Int64Attribute{
				Required:    true,
				Description: "Disk in GiB.",
			},
			"extra_disk_gib": schema.ListAttribute{
				Optional:    true,
				ElementType: types.Int64Type,
				Validators: []validator.List{
					listvalidator.SizeAtMost(maxExtraDisks),
					listvalidator.ValueInt64sAre(int64validator.Between(minExtraDiskGiB, maxExtraDiskGiB)),
				},
				Description: "Extra hard disks to create the Server with, one per entry, of this size in GiB: 10 to 10240 each, at most 8. Offered for A-MTS Servers only (series_code = \"A-MTS\"); I-SPR and A-RPH Servers refuse them. They are blank disks, billed per GiB per hour, and no backup covers them; see the phron_server_disk resource. " +
					"Set at creation only: a change that would add or resize a disk on an existing Server is refused when the plan is made, and never replaces the Server. To add a disk to an existing Server, use phron_server_disk. Removing the argument deletes no disk: destroying the Server deletes them.",
			},
			"extra_disks": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The disks of the Server beside its first one, oldest first, those of phron_server_disk resources included.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":     schema.StringAttribute{Computed: true, Description: "The disk's id."},
					"gib":    schema.Int64Attribute{Computed: true, Description: "Its size in GiB."},
					"serial": schema.StringAttribute{Computed: true, Description: "Its serial: in Linux the disk is /dev/disk/by-id/virtio-<serial>."},
				}},
			},
			"commitment": schema.Int64Attribute{
				Optional:   true,
				Validators: []validator.Int64{int64validator.OneOf(18, 24)},
				Description: "Buy a commitment with the Server: its term in months, 18 or 24 for a Standard or Dedicated Server, and 18 only for a Lite Server. A commitment is paid up front for the whole term, and what it covers of the Server's vCPUs, memory and disk is not billed by the hour in that term (the Dedicated Server fee is not covered and stays billed by the hour); nothing renews, and at the term's end the Server keeps running and is billed by the hour. " +
					"A Lite Server (tier = \"lite\") is sold only with one, at no discount, so it needs this attribute; the other tiers' offers carry the discount they state. " +
					"It is set when the Server is created and not afterwards: the apply quotes the commitment, creates the Server and buys the commitment as one operation, and waits until both are done (or neither happens: when the purchase is refused, nothing is created and nothing is charged, and the apply fails with the reason). " +
					"If the price or the terms changed after they were quoted, the apply fails and nothing is bought: run it again so the new terms are quoted. If the Organization's commitments already cover the Server, none is bought and the apply warns. " +
					"Buying a commitment needs an API client whose Role allows buying one (otherwise the apply fails and says to ask an Admin of your Organization) and an Organization with a billing account (otherwise the create of a Server fails and says the Organization has none yet); in both cases nothing is created, resized or charged. " +
					"A change of it on an existing Server (adding, changing or removing it) is refused when the plan is made, and never replaces the Server, because a commitment keeps running when its Server is deleted; a Server created without one cannot be given one later. The API reports the term back once the commitment is held, so an imported Server shows it; a Server created before the API reported it has no term to show. " +
					"Resizing a Lite Server to a size that adds vCPUs, memory or disk the Organization's commitments do not cover buys the added units with a commitment of this term, paid up front when the resize is applied. The plan shows the units and the amount, tax included; the apply asks for the price again and buys at the price quoted then, so the amount can differ when the price changed after the plan. The resize and the purchase are one operation: when the purchase is refused (the price or the terms changed again while it was ordered, or the payment failed) the Server keeps its size, nothing is charged, and the apply fails with the reason. A resize that adds nothing uncovered, a shrink and a resize of a Standard or Dedicated Server buy nothing. A resize that needs a commitment and has none in the configuration is refused when the plan is made.",
			},
			"user_data": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "User data: plain text of at most 65536 bytes. On a system that runs cloud-init (a platform Operating System, or a Custom Operating System with cloud_init) it runs once at first boot after the platform's own part, and its first line must be `#cloud-config`, `#!`, `#cloud-boothook` or `#include`; on a Custom Operating System without cloud_init it is handed to the system exactly as given (a configuration document in the system's own format, for one). " +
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
			"disk_missing": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the Server's disk is missing: a restore did not finish, or the disk is gone for another reason. A Server without its disk cannot be started, resized or backed up until one of its disk backups is restored. Null when this was not checked, which is not the same as false. Read on each refresh.",
			},
			"failed_restore_reason": schema.StringAttribute{
				Computed:    true,
				Description: "Why the last restore of the Server's disk did not succeed: \"not_started\", \"damaged_copy\" or \"not_finished\". Empty when the last restore succeeded, one is under way, or there was none. Read on each refresh.",
			},
			"failed_restore_ended_at": schema.StringAttribute{
				Computed:    true,
				Description: "When that restore ended, RFC 3339 in UTC; empty when failed_restore_reason is.",
			},
			"failed_restore_disk_backup_id": schema.StringAttribute{
				Computed:    true,
				Description: "The disk backup that is the only copy of the disk as it was before the first restore that did not succeed (restore it to get that disk back). Empty when the Server kept its disk, when that copy is gone, or when it could not be looked up.",
			},
			"resize_given_up_at": schema.StringAttribute{
				Computed:    true,
				Description: "When the last resize of the Server was given up, RFC 3339 in UTC: it did not complete and the Server runs on with the size it had before. Empty otherwise, after another resize is accepted, and after 7 days. Read on each refresh.",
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
	if strings.EqualFold(m.Tier.ValueString(), "lite") {
		switch {
		case m.Commitment.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root("commitment"), "A Lite Server needs a commitment",
				"A Lite Server is sold only with a commitment. Set commitment = 18 (months, paid up front); it is bought with the Server when the Server is created.")
		case !m.Commitment.IsUnknown() && m.Commitment.ValueInt64() != 18:
			resp.Diagnostics.AddAttributeError(path.Root("commitment"), "A Lite Server is sold on 18 months only",
				"A Lite Server is sold on an 18-month commitment only: set commitment to 18.")
		}
	}
	if strings.EqualFold(m.Tier.ValueString(), "lite") && len(m.ExtraDiskGiB.Elements()) > 0 {
		resp.Diagnostics.AddAttributeError(path.Root("extra_disk_gib"), "No extra disks on a Lite Server", "A Lite Server takes no extra disks: remove extra_disk_gib or set another tier.")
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

// ModifyPlan refuses a change of the commitment of an existing Server, shows what a resize of a Lite Server buys (and
// refuses one that needs a commitment the configuration does not name), and marks the address attributes unknown when
// own_prefix changes: the resize that buys or gives up the /64 gives the Server a new address, so the state's values
// must not be carried over by UseStateForUnknown.
func (r *serverResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, prior serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	planCommitmentChange(&resp.Diagnostics, &plan, &prior)
	planIPv4Count(&resp.Diagnostics, &plan, &prior)
	planIPv4AddressIDs(&resp.Diagnostics, &plan, &prior)
	planExtraDisks(ctx, &resp.Diagnostics, &plan, &prior)
	if !resp.Diagnostics.HasError() {
		r.planLiteResize(ctx, &resp.Diagnostics, &plan, &prior)
	}
	if resp.Diagnostics.HasError() || plan.OwnPrefix.IsUnknown() || plan.OwnPrefix.Equal(prior.OwnPrefix) {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("ipv6_prefix"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("ssh_address"), types.StringUnknown())...)
}

func (r *serverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

func (m *serverModel) size() (*phronv1.ServerSize, error) {
	return serverSize(m.Tier, m.VCPUs, m.MemoryGiB, m.DiskGiB)
}

// serverSize is the API's size for a tier word and the vCPUs, memory and disk; the resource and the quote data source
// both send it.
func serverSize(tier types.String, vcpus, memoryGiB, diskGiB types.Int64) (*phronv1.ServerSize, error) {
	t, err := tierToProto(tier.ValueString())
	if err != nil {
		return nil, err
	}
	return &phronv1.ServerSize{
		Tier:      t,
		Vcpus:     int32(vcpus.ValueInt64()),
		MemoryGib: int32(memoryGiB.ValueInt64()),
		DiskGib:   int32(diskGiB.ValueInt64()),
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
// applyServerDisk takes what only a read of the one Server says of its disk; any other answer leaves it unknown, which
// is null and "" here.
func applyServerDisk(m *serverModel, s *phronv1.Server) {
	m.DiskMissing = types.BoolPointerValue(s.DiskMissing)
	failed := s.GetFailedRestore()
	reason := ""
	if failed != nil {
		reason = enumWord("SERVER_FAILED_RESTORE_REASON_", failed.GetReason().String())
	}
	m.FailedRestoreReason = types.StringValue(reason)
	m.FailedRestoreEndedAt = types.StringValue(rfc3339(failed.GetEndedAt()))
	m.FailedRestoreBackupID = types.StringValue(failed.GetDiskBackupId())
	m.ResizeGivenUpAt = types.StringValue(rfc3339(s.GetResizeGivenUpAt()))
}

func applyServer(ctx context.Context, m *serverModel, s *phronv1.Server, full bool) {
	m.ID = types.StringValue(s.GetId())
	m.State = types.StringValue(enumWord("SERVER_STATE_", s.GetState().String()))
	m.Power = types.StringValue(enumWord("SERVER_POWER_", s.GetPower().String()))
	m.IPv6Prefix = types.StringValue(s.GetIpv6Prefix())
	m.SSHAddress = types.StringValue(s.GetSshAddress())
	applyServerDisk(m, s)
	m.WorkspaceID = types.StringValue(s.GetWorkspaceId())
	m.OwnPrefix = types.BoolValue(s.GetOwnPrefix())
	m.ScheduledDiskBackups = types.BoolValue(s.GetScheduledDiskBackupsEnrolled())
	m.Firmware = types.StringValue(firmwareWord(s.GetFirmware()))
	m.TPM = types.BoolValue(s.GetTpm())
	// The term the Server was created with, once its create order is COMPLETED. Unreported (no term yet, or no commitment
	// at create) the model keeps what it has, so an apply that reads no term shows no change.
	if s.CommitmentTermMonths != nil {
		m.Commitment = types.Int64Value(int64(s.GetCommitmentTermMonths()))
	}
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
	m.IPv4Addresses = ipv4AddressAddresses(s.GetIpv4Addresses())
	m.ExtraDisks = extraDisksValue(s.GetExtraDisks())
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
	m.IPv6ReverseDNS = readReverseDNS(m.IPv6ReverseDNS, s.GetIpv6ReverseDns())
	m.PrivateNetworkAllowed = readAllowedAddresses(ctx, m.PrivateNetworkAllowed, s)
	m.PrivateNetworkBootURLs = readBootURLs(ctx, m.PrivateNetworkBootURLs, s)
}

// planIPv4Count refuses a change of new_ipv4_addresses on an existing Server: the addresses are bought with the
// Server when it is created. A state without the count (an imported Server) takes the configured value silently.
func planIPv4Count(diags *diag.Diagnostics, plan, prior *serverModel) {
	if plan.NewIPv4Addresses.IsUnknown() || prior.NewIPv4Addresses.IsNull() || plan.NewIPv4Addresses.Equal(prior.NewIPv4Addresses) {
		return
	}
	diags.AddAttributeError(path.Root("new_ipv4_addresses"), "New IPv4 Addresses are set at creation only",
		fmt.Sprintf("The Server was created with new_ipv4_addresses = %d and the configuration says %d. New addresses are bought with the Server when it is created; changing the count on an existing Server is refused and does not replace the Server. To add an address to this Server, use a phron_ipv4_address resource with its server_id. Set new_ipv4_addresses back to %d.",
			prior.NewIPv4Addresses.ValueInt64(), plan.NewIPv4Addresses.ValueInt64(), prior.NewIPv4Addresses.ValueInt64()))
}

// planIPv4AddressIDs refuses a change of ipv4_address_ids on an existing Server, as planIPv4Count does: the held addresses are attached
// by the create. A Server made without them (or imported) has none, so naming none is no change.
func planIPv4AddressIDs(diags *diag.Diagnostics, plan, prior *serverModel) {
	if plan.IPv4AddressIDs.IsUnknown() || prior.IPv4AddressIDs.IsUnknown() {
		return
	}
	if len(plan.IPv4AddressIDs.Elements()) == 0 && len(prior.IPv4AddressIDs.Elements()) == 0 {
		return
	}
	if plan.IPv4AddressIDs.Equal(prior.IPv4AddressIDs) {
		return
	}
	diags.AddAttributeError(path.Root("ipv4_address_ids"), "IPv4 Address ids are set at creation only",
		"The held IPv4 Addresses of a Server are attached when it is created. Changing ipv4_address_ids on an existing Server is refused and does not replace the Server. To attach an address to this Server, set its phron_ipv4_address resource's server_id instead.")
}

// getServer reads one Server.
func getServer(ctx context.Context, c *Clients, id string) (*phronv1.Server, error) {
	res, err := c.Server.GetServer(ctx, connect.NewRequest(&phronv1.GetServerRequest{ServerId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetServer(), nil
}

// waitServer reads the Server until done reports true. A FAILED or deleting Server ends the wait with an error unless
// done accepts it first. The last answer is returned also when the wait fails.
func (r *serverResource) waitServer(ctx context.Context, id, what string, done func(*phronv1.Server) bool) (*phronv1.Server, error) {
	return awaitState(ctx, what, serverTimeout,
		func(ctx context.Context) (*phronv1.Server, error) { return getServer(ctx, r.clients, id) },
		func(s *phronv1.Server) (bool, error) {
			if done(s) {
				return true, nil
			}
			switch s.GetState() {
			case phronv1.ServerState_SERVER_STATE_FAILED:
				return false, fmt.Errorf("server %s failed", id)
			case phronv1.ServerState_SERVER_STATE_DELETING, phronv1.ServerState_SERVER_STATE_DELETED:
				return false, fmt.Errorf("server %s is being deleted", id)
			}
			return false, nil
		})
}

func serverReady(s *phronv1.Server) bool {
	return s.GetState() == phronv1.ServerState_SERVER_STATE_RUNNING && !s.GetResizing() && !s.GetRestoring()
}

// doCreate creates the Server and waits until it runs. The model gets its id
// as soon as the API accepted the request, so a failed wait still leaves the
// Server in state (tainted) and the next apply replaces it. With a commitment the
// create is one operation with its purchase: a refused one leaves no Server in the
// model, and an order that is not final after commitmentTimeout leaves the Server
// recorded like any Server that does not finish building.
func (r *serverResource) doCreate(ctx context.Context, m *serverModel, diags *diag.Diagnostics) error {
	size, err := m.size()
	if err != nil {
		return err
	}
	uplink, err := uplinkToProto(m.Uplink.ValueString())
	if err != nil {
		return err
	}
	// Planned before applyServer copies the API's answers into the model: a new Server is not enrolled, and its
	// attachments are set once it runs.
	after, err := planServerChange(ctx, m, &serverModel{})
	if err != nil {
		return err
	}
	keys, err := setToStrings(ctx, m.SSHKeyIDs)
	if err != nil {
		return err
	}
	networks, err := setToStrings(ctx, m.PrivateNetworkIDs)
	if err != nil {
		return err
	}
	var held []string
	if !m.IPv4AddressIDs.IsNull() && !m.IPv4AddressIDs.IsUnknown() {
		if d := m.IPv4AddressIDs.ElementsAs(ctx, &held, false); d.HasError() {
			return fmt.Errorf("reading ipv4_address_ids: %s", d.Errors()[0].Detail())
		}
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
	var extraDisks []int32
	if !m.ExtraDiskGiB.IsNull() && !m.ExtraDiskGiB.IsUnknown() {
		if extraDisks, err = gibsOf(ctx, m.ExtraDiskGiB); err != nil {
			return err
		}
	}
	var choice *phronv1.ServerCommitmentChoice
	boughtWithCommitment := !m.Commitment.IsNull() && !m.Commitment.IsUnknown()
	if boughtWithCommitment {
		if choice, err = r.quoteCommitment(ctx, m, size); err != nil {
			return err
		}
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
		FreshOwnPrefix:          m.OwnPrefix.ValueBool() && m.FreshOwnPrefix.ValueBool(),
		Uplink:                  uplink,
		InstallMediaIds:         media,
		Firmware:                firmwareToProto(m.Firmware.ValueString()),
		Commitment:              choice,
		NewIpv4Addresses:        int32(m.NewIPv4Addresses.ValueInt64()),
		Ipv4AddressIds:          held,
		ExtraDiskGib:            extraDisks,
	}
	if !m.TPM.IsNull() && !m.TPM.IsUnknown() {
		tpm := m.TPM.ValueBool()
		req.Tpm = &tpm
	}
	var created *phronv1.Server
	var order *phronv1.CommitmentOrder
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.CreateServer(ctx, connect.NewRequest(req))
		if err != nil {
			return err
		}
		created, order = res.Msg.GetServer(), res.Msg.GetCommitmentOrder()
		return nil
	})
	if err != nil {
		return err
	}
	if created != nil {
		applyServer(ctx, m, created, false)
	}
	if order != nil {
		if created, err = r.settleCommitmentOrder(ctx, m, created, order); err != nil {
			return err
		}
	} else if created == nil {
		return errors.New("the API answered the create with no Server")
	}
	if boughtWithCommitment && choice == nil {
		diags.AddWarning("No new commitment was bought", fmt.Sprintf("The commitments the Organization holds already cover this Server, so the commitment of %d months was not bought.", m.Commitment.ValueInt64()))
	}

	final, err := r.waitServer(ctx, created.GetId(), "the server to be running", serverReady)
	if final != nil {
		applyServer(ctx, m, final, false)
	}
	if err != nil {
		return err
	}
	warnUplinkNotSetUp(diags, m.Uplink.ValueString(), final)
	return r.runServerChange(ctx, m, after, diags)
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
		saveState(ctx, &resp.State, &m, &resp.Diagnostics)
	}
}

// doRead refreshes the model; it reports gone=true when the Server no longer
// exists (NotFound, or state DELETED).
func (r *serverResource) doRead(ctx context.Context, m *serverModel) (gone bool, err error) {
	s, err := getServer(ctx, r.clients, m.ID.ValueString())
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if s.GetState() == phronv1.ServerState_SERVER_STATE_DELETED {
		return true, nil
	}
	applyServer(ctx, m, s, true)
	// An imported Server has no delete_ipv4_addresses in the state: its destroy keeps the default, which keeps the addresses.
	if m.DeleteIPv4Addresses.IsNull() {
		m.DeleteIPv4Addresses = types.BoolValue(false)
	}
	// The API never reports fresh_own_prefix: an imported Server has none in the state, and the default applies.
	if m.FreshOwnPrefix.IsNull() {
		m.FreshOwnPrefix = types.BoolValue(false)
	}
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

// doUpdate plans the in-place change from the plan and the prior state, then runs it.
func (r *serverResource) doUpdate(ctx context.Context, plan *serverModel, prior *serverModel, diags *diag.Diagnostics) error {
	c, err := planServerChange(ctx, plan, prior)
	if err != nil {
		return err
	}
	return r.runServerChange(ctx, plan, c, diags)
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
		saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
		return
	}
	saveState(ctx, &resp.State, &plan, &resp.Diagnostics)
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

// doDelete deletes the Server and waits until it is gone.
func (r *serverResource) doDelete(ctx context.Context, id string, deleteIPv4 bool) error {
	return deleteUntilGone(ctx, "the server to be deleted", serverTimeout,
		func(ctx context.Context) error {
			_, err := r.clients.Server.DeleteServer(ctx, connect.NewRequest(&phronv1.DeleteServerRequest{ServerId: id, DeleteIpv4Addresses: deleteIPv4}))
			return err
		},
		func(ctx context.Context) (*phronv1.Server, error) { return getServer(ctx, r.clients, id) },
		func(s *phronv1.Server) (bool, error) {
			return s.GetState() == phronv1.ServerState_SERVER_STATE_DELETED, nil
		})
}

func (r *serverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doDelete(ctx, m.ID.ValueString(), m.DeleteIPv4Addresses.ValueBool()); err != nil {
		addErr(&resp.Diagnostics, "Deleting the Server failed", err)
	}
}

func (r *serverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

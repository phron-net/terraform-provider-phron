package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// The sizes an extra disk may have, in GiB, and how many a Server may hold; the API refuses the rest.
const (
	minExtraDiskGiB = 10
	maxExtraDiskGiB = 10240
	maxExtraDisks   = 8
)

var (
	_ resource.ResourceWithConfigure   = (*serverDiskResource)(nil)
	_ resource.ResourceWithImportState = (*serverDiskResource)(nil)
)

// NewServerDiskResource returns the phron_server_disk resource.
func NewServerDiskResource() resource.Resource { return &serverDiskResource{} }

type serverDiskResource struct {
	clients *Clients
}

type serverDiskModel struct {
	ID       types.String `tfsdk:"id"`
	ServerID types.String `tfsdk:"server_id"`
	GiB      types.Int64  `tfsdk:"gib"`
	Serial   types.String `tfsdk:"serial"`
}

// serverDiskLocks holds one mutex per Server id. The API takes one disk change of a Server at a time, and an add is
// identified by the disk that appears, so the disks of one Server are added and deleted one after another.
var serverDiskLocks sync.Map

func lockServerDisks(serverID string) (unlock func()) {
	l, _ := serverDiskLocks.LoadOrStore(serverID, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (r *serverDiskResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_disk"
}

func (r *serverDiskResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "An extra hard disk of an A-MTS Server: a blank disk, which you partition and format in the guest. Extra disks are offered for A-MTS Servers only; I-SPR and A-RPH Servers refuse them. " +
			"It is billed per GiB per hour at the Server's disk price until it is deleted, whether the Server runs or not. " +
			"No backup covers it: the Server's disk backups and restores never include it. A Server with extra disks is not moved to another host: a resize or series change that would need it is refused, and if the host is lost the disks are lost. " +
			"The Server must be stopped to add or delete a disk, and this provider does not stop it: stop it first, or the apply fails and says so. The Server sees a new disk at its next start. " +
			"A Server holds at most 8. Deleting the Server deletes its disks. " +
			"To destroy a Server together with its phron_server_disk resources, stop the Server first. Destroying a resource deletes the disk and everything on it, for good.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The disk's id.", PlanModifiers: keep},
			"server_id": schema.StringAttribute{
				Required:      true,
				Description:   "The Server the disk belongs to. A disk never moves: changing this deletes the disk and its data and adds a new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"gib": schema.Int64Attribute{
				Required:      true,
				Validators:    []validator.Int64{int64validator.Between(minExtraDiskGiB, maxExtraDiskGiB)},
				Description:   "Size in GiB, 10 to 10240. A disk's size cannot change: changing this deletes the disk and its data and adds a new one.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"serial": schema.StringAttribute{Computed: true, Description: "In Linux the disk is /dev/disk/by-id/virtio-<serial>.", PlanModifiers: keep},
		},
	}
}

func (r *serverDiskResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

func (m *serverDiskModel) fromDisk(d *phronv1.ServerExtraDisk) {
	m.ID = types.StringValue(d.GetId())
	m.GiB = types.Int64Value(int64(d.GetGib()))
	m.Serial = types.StringValue(d.GetSerial())
}

// add adds the disk and takes into m the one that appeared on the Server.
func (r *serverDiskResource) add(ctx context.Context, m *serverDiskModel) error {
	serverID := m.ServerID.ValueString()
	defer lockServerDisks(serverID)()
	before, err := getServer(ctx, r.clients, serverID)
	if err != nil {
		return err
	}
	had := map[string]bool{}
	for _, d := range before.GetExtraDisks() {
		had[d.GetId()] = true
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	var after *phronv1.Server
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.AddServerDisk(ctx, connect.NewRequest(&phronv1.AddServerDiskRequest{
			ServerId: serverID, Gib: int32(m.GiB.ValueInt64()), RequestId: requestID,
		}))
		if err != nil {
			return err
		}
		after = res.Msg.GetServer()
		return nil
	})
	if err != nil {
		return err
	}
	// Oldest first: the last new disk of this size is the one just added.
	for _, d := range slices.Backward(after.GetExtraDisks()) {
		if !had[d.GetId()] && int64(d.GetGib()) == m.GiB.ValueInt64() {
			m.fromDisk(d)
			return nil
		}
	}
	return fmt.Errorf("the API answered with no new disk on Server %s: check the Server's disks before applying again", serverID)
}

func (r *serverDiskResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serverDiskModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.add(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Adding the disk failed", err)
		return
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

// read refreshes m; gone=true when the disk or its Server no longer exists.
func (r *serverDiskResource) read(ctx context.Context, m *serverDiskModel) (gone bool, err error) {
	s, err := getServer(ctx, r.clients, m.ServerID.ValueString())
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if s.GetState() == phronv1.ServerState_SERVER_STATE_DELETED {
		return true, nil
	}
	for _, d := range s.GetExtraDisks() {
		if d.GetId() == m.ID.ValueString() {
			m.fromDisk(d)
			return false, nil
		}
	}
	return true, nil
}

func (r *serverDiskResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serverDiskModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.read(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the disk failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update never runs: every argument forces a replacement.
func (r *serverDiskResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
}

func (r *serverDiskResource) delete(ctx context.Context, m *serverDiskModel) error {
	serverID := m.ServerID.ValueString()
	defer lockServerDisks(serverID)()
	err := retryUnavailable(ctx, func() error {
		_, err := r.clients.Server.DeleteServerDisk(ctx, connect.NewRequest(&phronv1.DeleteServerDiskRequest{ServerId: serverID, DiskId: m.ID.ValueString()}))
		return err
	})
	if isNotFound(err) {
		return nil
	}
	return err
}

func (r *serverDiskResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serverDiskModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.delete(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Deleting the disk failed", err)
	}
}

// ImportState takes "<server id>/<disk id>".
func (r *serverDiskResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	serverID, diskID, ok := strings.Cut(req.ID, "/")
	if !ok || serverID == "" || diskID == "" {
		resp.Diagnostics.AddError("Invalid import id", "Import a disk as <server id>/<disk id>; the Server's extra_disks lists the disk ids.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), serverID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), diskID)...)
}

var extraDiskAttrTypes = map[string]attr.Type{"id": types.StringType, "gib": types.Int64Type, "serial": types.StringType}

func extraDisksValue(disks []*phronv1.ServerExtraDisk) types.List {
	out := make([]attr.Value, 0, len(disks))
	for _, d := range disks {
		out = append(out, types.ObjectValueMust(extraDiskAttrTypes, map[string]attr.Value{
			"id": types.StringValue(d.GetId()), "gib": types.Int64Value(int64(d.GetGib())), "serial": types.StringValue(d.GetSerial()),
		}))
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: extraDiskAttrTypes}, out)
}

// gibsOf reads a list of disk sizes.
func gibsOf(ctx context.Context, list types.List) ([]int32, error) {
	var sizes []int64
	if d := list.ElementsAs(ctx, &sizes, false); d.HasError() {
		return nil, fmt.Errorf("reading extra_disk_gib: %s", d.Errors()[0].Detail())
	}
	out := make([]int32, len(sizes))
	for i, gib := range sizes {
		out[i] = int32(gib)
	}
	return out, nil
}

// planExtraDisks refuses a change of extra_disk_gib on an existing Server that asks for a disk the Server does not have:
// the argument makes disks only when the Server is created. A state without it (an imported Server) takes a configured
// list whose sizes the Server's disks hold.
func planExtraDisks(ctx context.Context, diags *diag.Diagnostics, plan, prior *serverModel) {
	if plan.ExtraDiskGiB.IsNull() || plan.ExtraDiskGiB.IsUnknown() || plan.ExtraDiskGiB.Equal(prior.ExtraDiskGiB) {
		return
	}
	for _, v := range plan.ExtraDiskGiB.Elements() {
		if v.IsUnknown() {
			return
		}
	}
	want, err := gibsOf(ctx, plan.ExtraDiskGiB)
	if err != nil {
		diags.AddAttributeError(path.Root("extra_disk_gib"), "Extra disks could not be read", err.Error())
		return
	}
	var have []int64
	for _, v := range prior.ExtraDisks.Elements() {
		if o, ok := v.(types.Object); ok {
			if gib, ok := o.Attributes()["gib"].(types.Int64); ok {
				have = append(have, gib.ValueInt64())
			}
		}
	}
	for _, gib := range want {
		i := slices.Index(have, int64(gib))
		if i < 0 {
			diags.AddAttributeError(path.Root("extra_disk_gib"), "Extra disks are set at creation only",
				fmt.Sprintf("The Server has no disk of %d GiB to match this entry. extra_disk_gib makes disks only when the Server is created; a change on an existing Server is refused and does not replace the Server. To add a disk to this Server, use a phron_server_disk resource.", gib))
			return
		}
		have = slices.Delete(have, i, i+1)
	}
}

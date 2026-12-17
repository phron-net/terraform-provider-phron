package provider

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

type fakeServerService struct {
	phronv1connect.UnimplementedServerServiceHandler

	mu           sync.Mutex
	servers      map[string]*phronv1.Server
	byRequest    map[string]string
	gets         map[string]int
	creates      int
	failCreates  int   // answer this many CreateServer calls with Unavailable first
	refuseCreate error // answer every CreateServer call with this error, as a Workspace's refusal does
	failBuild    bool
	lastCreate   *phronv1.CreateServerRequest

	resizes       []*phronv1.ResizeServerRequest
	seriesChanges int
	uplinkNoRoom  bool // no 10 Gbit host has room: a 10 Gbps uplink is set to 1 Gbps, and the rest of the request is applied, as the API does
	// resizeExhausted answers a resize to 10 Gbps with RESOURCE_EXHAUSTED: the room went between the check and the resize.
	resizeExhausted bool
	enrols          int
	unenrols        int
	// reverseDNSCalls are the names SetServerIpv6ReverseDns was called with, in order.
	reverseDNSCalls []string
	// seriesSells, when set, is the size the fake series sells for any quote; seriesCannotSell makes it sell nothing.
	seriesSells      *phronv1.ServerSize
	seriesCannotSell string
	lastSeriesSize   *phronv1.ServerSize
	// allowedCalls are the UpdatePrivateNetworkAttachment requests, in order.
	allowedCalls []*phronv1.UpdatePrivateNetworkAttachmentRequest
	bmcPasswords int
	// ipv4 is the IPv4 Address stock (fakes_ipv4_test.go).
	ipv4 fakeIPv4s
	// commit is what the fake answers about commitments (fakes_commitment_test.go).
	commit fakeCommitments
}

// createdUplink is the tier a fake create answers: with no 10 Gbit room the Server is created on 1 Gbps.
func createdUplink(asked phronv1.ServerUplink, noRoom bool) phronv1.ServerUplink {
	if asked == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED && noRoom {
		return phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED
	}
	return asked
}

func newFakeServerService() *fakeServerService {
	return &fakeServerService{servers: map[string]*phronv1.Server{}, byRequest: map[string]string{}, gets: map[string]int{}}
}

func (f *fakeServerService) CreateServer(_ context.Context, req *connect.Request[phronv1.CreateServerRequest]) (*connect.Response[phronv1.CreateServerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCreates > 0 {
		f.failCreates--
		return nil, connect.NewError(connect.CodeUnavailable, errFake)
	}
	if f.refuseCreate != nil {
		return nil, f.refuseCreate
	}
	m := req.Msg
	f.lastCreate = m
	if id, ok := f.byRequest[m.GetRequestId()]; ok {
		return connect.NewResponse(&phronv1.CreateServerResponse{Server: f.servers[id], CommitmentOrder: f.commit.byKey[m.GetRequestId()]}), nil
	}
	if res, err := f.commit.beforeCreate(m); res != nil || err != nil {
		return res, err
	}
	f.creates++
	s := &phronv1.Server{
		Id:              "srv-1",
		Name:            m.GetName(),
		State:           phronv1.ServerState_SERVER_STATE_REQUESTED,
		OperatingSystem: &phronv1.OperatingSystem{Id: m.GetOperatingSystemId()},
		SshKeyIds:       m.GetSshKeyIds(),
		Size:            m.GetSize(),
		Location:        m.GetLocation(),
		Uplink:          createdUplink(m.GetUplink(), f.uplinkNoRoom),
		WorkspaceId:     "ws-default",
		Ipv6Prefix:      "2001:db8:1::/64",
		SshAddress:      "2001:db8:1::1",
		Firmware:        m.GetFirmware(),
		Tpm:             m.GetTpm(),
	}
	for _, id := range m.GetInstallMediaIds() {
		s.InstallMedia = append(s.InstallMedia, &phronv1.ServerInstallMedia{InstallMediaId: id})
	}
	for _, id := range m.GetPrivateNetworkIds() {
		s.PrivateNetworks = append(s.PrivateNetworks, &phronv1.ServerPrivateNetwork{PrivateNetworkId: id})
	}
	f.servers[s.Id] = s
	f.byRequest[m.GetRequestId()] = s.Id
	f.buyAddresses(s, int(m.GetNewIpv4Addresses()))
	return connect.NewResponse(&phronv1.CreateServerResponse{Server: s, CommitmentOrder: f.commit.orderFor(m, s)}), nil
}

func (f *fakeServerService) GetServer(_ context.Context, req *connect.Request[phronv1.GetServerRequest]) (*connect.Response[phronv1.GetServerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.Msg.GetServerId()
	s, ok := f.servers[id]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.gets[id]++
	switch s.State {
	case phronv1.ServerState_SERVER_STATE_REQUESTED:
		if f.failBuild {
			s.State = phronv1.ServerState_SERVER_STATE_FAILED
		} else if f.gets[id] >= 2 {
			s.State = phronv1.ServerState_SERVER_STATE_RUNNING
			s.Power = phronv1.ServerPower_SERVER_POWER_RUNNING
		}
	case phronv1.ServerState_SERVER_STATE_DELETING:
		if f.gets[id] >= 2 {
			f.detachAllOf(id)
			delete(f.servers, id)
			return nil, connect.NewError(connect.CodeNotFound, errFake)
		}
	}
	return connect.NewResponse(&phronv1.GetServerResponse{Server: s}), nil
}

func (f *fakeServerService) UpdatePrivateNetworkAttachment(_ context.Context, req *connect.Request[phronv1.UpdatePrivateNetworkAttachmentRequest]) (*connect.Response[phronv1.UpdatePrivateNetworkAttachmentResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.allowedCalls = append(f.allowedCalls, req.Msg)
	for _, n := range s.PrivateNetworks {
		if n.GetPrivateNetworkId() == req.Msg.GetPrivateNetworkId() {
			n.AllowedAddresses = req.Msg.GetAllowedAddresses()
			if req.Msg.BootUrl != nil {
				n.BootUrl = req.Msg.GetBootUrl()
			}
			return connect.NewResponse(&phronv1.UpdatePrivateNetworkAttachmentResponse{}), nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, errFake)
}

func (f *fakeServerService) ResizeServer(_ context.Context, req *connect.Request[phronv1.ResizeServerRequest]) (*connect.Response[phronv1.ResizeServerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	below := req.Msg.GetSize().GetVcpus() < fakeOwnPrefixMinVCPUs
	if req.Msg.GetOwnPrefix() && below {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("own_prefix: the series offers an own /64 from 4 vCPUs on"))
	}
	wants10G := req.Msg.GetUplink() == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED
	if wants10G && f.resizeExhausted {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("no 10 Gbps room in this Location"))
	}
	order, err := f.commit.onResize(req.Msg, s)
	if err != nil {
		return nil, err
	}
	if order.GetState() == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED {
		// Refused at once: nothing is resized.
		return connect.NewResponse(&phronv1.ResizeServerResponse{Server: s, CommitmentOrder: order}), nil
	}
	if order == nil {
		// With a commitment the Server takes the size when the order is COMPLETED.
		s.Size = req.Msg.GetSize()
	}
	f.resizes = append(f.resizes, req.Msg)
	if u := req.Msg.GetUplink(); u != phronv1.ServerUplink_SERVER_UPLINK_UNSPECIFIED && !(wants10G && f.uplinkNoRoom) {
		s.Uplink = u
	}
	if req.Msg.OwnPrefix == nil && s.OwnPrefix && below {
		// Absent own_prefix below the threshold removes a bought /64.
		s.OwnPrefix = false
		s.Ipv6Prefix, s.SshAddress = "2001:db8:3::100/120", "2001:db8:3::102"
	}
	if req.Msg.OwnPrefix != nil {
		s.OwnPrefix = req.Msg.GetOwnPrefix()
		if s.OwnPrefix {
			s.Ipv6Prefix, s.SshAddress = "2001:db8:2::/64", "2001:db8:2::10"
		} else {
			s.Ipv6Prefix, s.SshAddress = "2001:db8:3::100/120", "2001:db8:3::102"
		}
	}
	return connect.NewResponse(&phronv1.ResizeServerResponse{Server: s, CommitmentOrder: order}), nil
}

// fakeOwnPrefixMinVCPUs is the series threshold of the fake API: ResizeServer
// answers like the real one, so a size below it removes a bought /64 when
// own_prefix is absent and is refused when it is true.
const fakeOwnPrefixMinVCPUs = 4

func (f *fakeServerService) QuoteServerSeriesChange(_ context.Context, req *connect.Request[phronv1.QuoteServerSeriesChangeRequest]) (*connect.Response[phronv1.QuoteServerSeriesChangeResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	vcpus := s.GetSize().GetVcpus()
	if req.Msg.Size != nil {
		vcpus = req.Msg.GetSize().GetVcpus()
	}
	// The target series sells what was asked, unless the test sets what it sells.
	target := s.GetSize()
	if req.Msg.Size != nil {
		target = req.Msg.GetSize()
	}
	if f.seriesSells != nil {
		target = f.seriesSells
	}
	opt := &phronv1.ServerSeriesChangeOption{Series: &phronv1.ServerSeries{Code: "A-RPH"}, AllowsTier: true, HasRoom: true, OwnPrefixRemoved: s.GetOwnPrefix() && vcpus < fakeOwnPrefixMinVCPUs, TargetSize: target}
	if f.seriesCannotSell != "" {
		opt.TargetSize, opt.HasRoom, opt.NoRoomReason = nil, false, f.seriesCannotSell
	}
	return connect.NewResponse(&phronv1.QuoteServerSeriesChangeResponse{Options: []*phronv1.ServerSeriesChangeOption{opt}}), nil
}

func (f *fakeServerService) ChangeServerSeries(_ context.Context, req *connect.Request[phronv1.ChangeServerSeriesRequest]) (*connect.Response[phronv1.ChangeServerSeriesResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seriesChanges++
	f.lastSeriesSize = req.Msg.GetSize()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	s.SeriesCode = req.Msg.GetSeriesCode()
	return connect.NewResponse(&phronv1.ChangeServerSeriesResponse{Server: s}), nil
}

func (f *fakeServerService) SetServerIpv6ReverseDns(_ context.Context, req *connect.Request[phronv1.SetServerIpv6ReverseDnsRequest]) (*connect.Response[phronv1.SetServerIpv6ReverseDnsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reverseDNSCalls = append(f.reverseDNSCalls, req.Msg.GetReverseDns())
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	// As the API stores it: spaces and one trailing dot removed, the case kept.
	s.Ipv6ReverseDns = normalizeReverseDNS(req.Msg.GetReverseDns())
	return connect.NewResponse(&phronv1.SetServerIpv6ReverseDnsResponse{Server: s}), nil
}

func (f *fakeServerService) EnrollServerDiskBackups(_ context.Context, req *connect.Request[phronv1.EnrollServerDiskBackupsRequest]) (*connect.Response[phronv1.EnrollServerDiskBackupsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enrols++
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	s.ScheduledDiskBackupsEnrolled = true
	return connect.NewResponse(&phronv1.EnrollServerDiskBackupsResponse{Server: s}), nil
}

func (f *fakeServerService) UnenrollServerDiskBackups(_ context.Context, req *connect.Request[phronv1.UnenrollServerDiskBackupsRequest]) (*connect.Response[phronv1.UnenrollServerDiskBackupsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unenrols++
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	s.ScheduledDiskBackupsEnrolled = false
	return connect.NewResponse(&phronv1.UnenrollServerDiskBackupsResponse{Server: s}), nil
}

func (f *fakeServerService) DeleteServer(_ context.Context, req *connect.Request[phronv1.DeleteServerRequest]) (*connect.Response[phronv1.DeleteServerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	s.State = phronv1.ServerState_SERVER_STATE_DELETING
	f.gets[s.Id] = 0
	return connect.NewResponse(&phronv1.DeleteServerResponse{Server: s}), nil
}

func testServerModel() *serverModel {
	return &serverModel{
		ID:                      types.StringUnknown(),
		Name:                    types.StringValue("web"),
		OperatingSystemID:       types.StringValue("debian-13"),
		SSHKeyIDs:               stringsToSet([]string{"key-1"}),
		Location:                types.StringValue("fsn"),
		WorkspaceID:             types.StringUnknown(),
		Tier:                    types.StringValue("shared"),
		VCPUs:                   types.Int64Value(2),
		MemoryGiB:               types.Int64Value(4),
		DiskGiB:                 types.Int64Value(40),
		UserData:                types.StringValue("#cloud-config\npackages: [htop]\n"),
		RestoreFromDiskBackupID: types.StringNull(),
		State:                   types.StringUnknown(),
		Power:                   types.StringUnknown(),
		IPv6Prefix:              types.StringUnknown(),
		SSHAddress:              types.StringUnknown(),
		OwnPrefix:               types.BoolValue(false),
		Uplink:                  types.StringValue("1gbps"),
		ScheduledDiskBackups:    types.BoolValue(false),
		IPv6ReverseDNS:          types.StringNull(),
	}
}

// A Server created from installer images sends them, the firmware and the TPM, and reads the attached images back.
func TestServerCreateFromInstallMedia(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.OperatingSystemID = types.StringNull()
	m.UserData = types.StringNull()
	m.SSHKeyIDs = stringsToSet(nil)
	m.InstallMediaIDs = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("iso-1"), types.StringValue("iso-2")})
	m.Firmware = types.StringValue("uefi_secure")
	m.TPM = types.BoolValue(true)
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := fake.lastCreate
	if ids := got.GetInstallMediaIds(); len(ids) != 2 || ids[0] != "iso-1" || ids[1] != "iso-2" {
		t.Fatalf("install_media_ids sent as %v", ids)
	}
	if got.GetFirmware() != phronv1.ServerFirmware_SERVER_FIRMWARE_UEFI_SECURE || got.Tpm == nil || !got.GetTpm() {
		t.Fatalf("firmware %v, tpm %v", got.GetFirmware(), got.Tpm)
	}
	if m.Firmware.ValueString() != "uefi_secure" || !m.TPM.ValueBool() || len(m.InstallMedia.Elements()) != 2 {
		t.Fatalf("model after create: %+v", m)
	}
}

// A 10 Gbps Server created with scheduled disk backups is sent on that uplink, and enrolled once it runs.
// An update of install_media_ids detaches what the configuration drops before it attaches what it adds, so a swap of
// the two slots fits; images in both lists are neither detached nor attached again.
func TestInstallMediaChanges(t *testing.T) {
	detach, attach := installMediaChanges([]string{"b", "c"}, []string{"a", "b"})
	if strings.Join(detach, ",") != "a" || strings.Join(attach, ",") != "c" {
		t.Fatalf("swap a for c, keep b: detach %v, attach %v", detach, attach)
	}
	detach, attach = installMediaChanges(nil, []string{"a", "b"})
	if strings.Join(detach, ",") != "a,b" || len(attach) != 0 {
		t.Fatalf("drop both: detach %v, attach %v", detach, attach)
	}
	detach, attach = installMediaChanges([]string{"a"}, []string{"a"})
	if len(detach) != 0 || len(attach) != 0 {
		t.Fatalf("no change: detach %v, attach %v", detach, attach)
	}
}

func TestServerCreateWithTenGbpsUplinkAndScheduledDiskBackups(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.Uplink = types.StringValue("10gbps")
	m.ScheduledDiskBackups = types.BoolValue(true)
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := fake.lastCreate.GetUplink(); got != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		t.Fatalf("create sent uplink %v, want 10 Gbps", got)
	}
	if fake.enrols != 1 || !fake.servers["srv-1"].GetScheduledDiskBackupsEnrolled() {
		t.Fatalf("the new Server was not enrolled in scheduled disk backups (enrols %d)", fake.enrols)
	}
	if m.Uplink.ValueString() != "10gbps" || !m.ScheduledDiskBackups.ValueBool() {
		t.Fatalf("model after create: uplink=%q backups=%v", m.Uplink.ValueString(), m.ScheduledDiskBackups.ValueBool())
	}
	// Read maps the API's uplink and enrolment back.
	read := *m
	gone, err := r.doRead(ctx, &read)
	if err != nil || gone {
		t.Fatalf("read: gone=%v err=%v", gone, err)
	}
	if read.Uplink.ValueString() != "10gbps" || !read.ScheduledDiskBackups.ValueBool() {
		t.Fatalf("read mapped uplink=%q backups=%v", read.Uplink.ValueString(), read.ScheduledDiskBackups.ValueBool())
	}
}

func TestServerLifecycle(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}

	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if m.ID.ValueString() != "srv-1" || m.State.ValueString() != "running" {
		t.Fatalf("after create: id=%q state=%q", m.ID.ValueString(), m.State.ValueString())
	}
	if m.WorkspaceID.ValueString() != "ws-default" || m.SSHAddress.ValueString() != "2001:db8:1::1" {
		t.Fatalf("computed attributes not filled: %+v", m)
	}
	if fake.lastCreate.GetRequestId() == "" || fake.lastCreate.GetUserData() == "" || fake.lastCreate.GetLocation() != "fsn" {
		t.Fatalf("create request lost fields: %+v", fake.lastCreate)
	}
	if got := fake.lastCreate.GetSize(); got.GetTier() != phronv1.ServerTier_SERVER_TIER_SHARED || got.GetVcpus() != 2 || got.GetDiskGib() != 40 {
		t.Fatalf("size not mapped: %+v", got)
	}

	// Read maps the API state back and keeps the configured user data.
	read := *m
	gone, err := r.doRead(ctx, &read)
	if err != nil || gone {
		t.Fatalf("read: gone=%v err=%v", gone, err)
	}
	if read.Name.ValueString() != "web" || read.VCPUs.ValueInt64() != 2 || read.Tier.ValueString() != "shared" || read.UserData.IsNull() {
		t.Fatalf("read mapped wrongly: %+v", read)
	}

	// Resize in place.
	plan := *m
	plan.VCPUs, plan.DiskGiB = types.Int64Value(4), types.Int64Value(80)
	if err := r.doUpdate(ctx, &plan, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := fake.servers["srv-1"].GetSize(); got.GetVcpus() != 4 || got.GetDiskGib() != 80 {
		t.Fatalf("resize not sent: %+v", got)
	}

	// Buying the own /64 is a ResizeServer with own_prefix set; the new address
	// comes back from the API.
	buy := plan
	buy.OwnPrefix = types.BoolValue(true)
	if err := r.doUpdate(ctx, &buy, &plan, &diag.Diagnostics{}); err != nil {
		t.Fatalf("buy own /64: %v", err)
	}
	if !buy.OwnPrefix.ValueBool() || buy.IPv6Prefix.ValueString() != "2001:db8:2::/64" || buy.SSHAddress.ValueString() != "2001:db8:2::10" {
		t.Fatalf("own /64 not bought or address not read back: %+v", buy)
	}
	if !fake.servers["srv-1"].GetOwnPrefix() {
		t.Fatal("server has no own /64 after the update")
	}

	// Delete waits until the Server is gone; a second delete is not an error,
	// and a read then reports it gone (NotFound removes it from state).
	if err := r.doDelete(ctx, "srv-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := r.doDelete(ctx, "srv-1"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	gone, err = r.doRead(ctx, &read)
	if err != nil || !gone {
		t.Fatalf("read after delete: gone=%v err=%v", gone, err)
	}
}

func TestServerCreateRetryIsIdempotent(t *testing.T) {
	fake := newFakeServerService()
	fake.failCreates = 2
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.creates != 1 {
		t.Fatalf("created %d servers, want 1", fake.creates)
	}
}

func TestServerCreateFailedBuild(t *testing.T) {
	fake := newFakeServerService()
	fake.failBuild = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil {
		t.Fatal("want an error for a FAILED server")
	}
	// The id is kept so the tainted Server is destroyed by the next apply.
	if m.ID.ValueString() != "srv-1" {
		t.Fatalf("id lost: %+v", m.ID)
	}
}

func TestServerReadDeletedStateIsGone(t *testing.T) {
	fake := newFakeServerService()
	fake.servers["srv-9"] = &phronv1.Server{Id: "srv-9", State: phronv1.ServerState_SERVER_STATE_DELETED}
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := &serverModel{ID: types.StringValue("srv-9")}
	gone, err := r.doRead(context.Background(), m)
	if err != nil || !gone {
		t.Fatalf("gone=%v err=%v", gone, err)
	}
}

func TestTierMapping(t *testing.T) {
	if _, err := tierToProto("gold"); err == nil {
		t.Fatal("want error for unknown tier")
	}
	if got, _ := tierToProto("dedicated"); got != phronv1.ServerTier_SERVER_TIER_DEDICATED {
		t.Fatalf("got %v", got)
	}
	if got, _ := tierToProto("lite"); got != phronv1.ServerTier_SERVER_TIER_LITE {
		t.Fatalf("got %v", got)
	}
	if got := tierFromProto(phronv1.ServerTier_SERVER_TIER_LITE); got != "lite" {
		t.Fatalf("got %q", got)
	}
}

// A configuration that keeps own_prefix = true while the size shrinks below the
// series' threshold must fail with the API's problem, never end with a Server
// that silently lost its /64 (a perpetual diff) or with a quiet flip to false.
func TestServerShrinkBelowThresholdWithOwnPrefixIsRefused(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.VCPUs = types.Int64Value(8)
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	owned := *m
	owned.OwnPrefix = types.BoolValue(true)
	if err := r.doUpdate(ctx, &owned, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("buy own /64: %v", err)
	}

	shrink := owned
	shrink.VCPUs = types.Int64Value(2)
	err := r.doUpdate(ctx, &shrink, &owned, &diag.Diagnostics{})
	if err == nil {
		t.Fatal("shrinking below the threshold with own_prefix = true must fail")
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(describe(err), "own_prefix") {
		t.Fatalf("want the API's own_prefix problem, got %q", describe(err))
	}
	if got := fake.servers["srv-1"]; !got.GetOwnPrefix() || got.GetSize().GetVcpus() != 8 {
		t.Fatalf("a refused shrink changed the Server: %+v", got)
	}
	last := fake.resizes[len(fake.resizes)-1]
	if last.OwnPrefix == nil {
		t.Fatal("own_prefix = true was not sent on the shrink")
	}

	// own_prefix = false is the deliberate give-up: the resize is accepted and the /64 goes.
	giveUp := shrink
	giveUp.OwnPrefix = types.BoolValue(false)
	if err := r.doUpdate(ctx, &giveUp, &owned, &diag.Diagnostics{}); err != nil {
		t.Fatalf("give up: %v", err)
	}
	if fake.servers["srv-1"].GetOwnPrefix() {
		t.Fatal("own /64 still held after own_prefix = false")
	}
}

func TestServerSeriesChangeBelowThresholdWithOwnPrefixIsRefused(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.VCPUs = types.Int64Value(8)
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	fake.servers["srv-1"].OwnPrefix = true
	m.OwnPrefix = types.BoolValue(true)

	plan := *m
	plan.SeriesCode = types.StringValue("A-RPH")
	plan.VCPUs = types.Int64Value(2)
	err := r.doUpdate(ctx, &plan, m, &diag.Diagnostics{})
	if err == nil || !strings.Contains(describe(err), "own_prefix") {
		t.Fatalf("want the own_prefix refusal, got %v", err)
	}
	if fake.seriesChanges != 0 || !fake.servers["srv-1"].GetOwnPrefix() {
		t.Fatalf("the Server was moved or lost its /64 (series changes: %d)", fake.seriesChanges)
	}
}

func TestServerSeriesChangeSendsTheConfiguredSizeAndRefusesAnotherSellingSize(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	// The series sells the vCPUs with more memory and disk than configured: refused with the figures, nothing moved.
	fake.seriesSells = &phronv1.ServerSize{Tier: fake.servers["srv-1"].GetSize().GetTier(), Vcpus: int32(m.VCPUs.ValueInt64()), MemoryGib: 44, DiskGib: 163}
	plan := *m
	plan.SeriesCode = types.StringValue("A-RPH")
	err := r.doUpdate(ctx, &plan, m, &diag.Diagnostics{})
	if err == nil || !strings.Contains(describe(err), "memory_gib = 44 and disk_gib = 163") {
		t.Fatalf("want the figures the series sells, got %v", err)
	}
	if fake.seriesChanges != 0 {
		t.Fatalf("the Server was moved (series changes: %d)", fake.seriesChanges)
	}
	// A series that cannot sell the Server says why.
	fake.seriesSells = nil
	fake.seriesCannotSell = "This series sells at most 30 Shared vCPUs, and this Server has more."
	err = r.doUpdate(ctx, &plan, m, &diag.Diagnostics{})
	if err == nil || !strings.Contains(describe(err), "sells at most 30 Shared vCPUs") || fake.seriesChanges != 0 {
		t.Fatalf("want the series' own reason, got %v (changes %d)", err, fake.seriesChanges)
	}
	// A configuration set to what the series sells goes ahead, and the request carries that size.
	fake.seriesCannotSell = ""
	if err := r.doUpdate(ctx, &plan, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("series change: %v", err)
	}
	if fake.seriesChanges != 1 || fake.lastSeriesSize == nil || fake.lastSeriesSize.GetVcpus() != int32(m.VCPUs.ValueInt64()) {
		t.Fatalf("the change did not carry the configured size: %v", fake.lastSeriesSize)
	}
}

// Allowed addresses are set once the Server runs, read back for the networks the configuration names (and any other
// that has some), changed and cleared in place, and a change made outside shows on the next read.
func TestServerAllowedAddresses(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}

	m := testServerModel()
	m.PrivateNetworkIDs = stringsToSet([]string{"pn-1", "pn-2"})
	m.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-1": {"10.0.0.51", "10.0.0.50"}})
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(fake.allowedCalls) != 1 || fake.allowedCalls[0].GetPrivateNetworkId() != "pn-1" ||
		strings.Join(fake.allowedCalls[0].GetAllowedAddresses(), ",") != "10.0.0.50,10.0.0.51" {
		t.Fatalf("create sent %+v", fake.allowedCalls)
	}

	// Read keeps the named network and adds none that has nothing.
	read := *m
	if gone, err := r.doRead(ctx, &read); err != nil || gone {
		t.Fatalf("read: gone=%v err=%v", gone, err)
	}
	got, err := allowedAddressesOf(ctx, read.PrivateNetworkAllowed)
	if err != nil || len(got) != 1 || strings.Join(got["pn-1"], ",") != "10.0.0.50,10.0.0.51" {
		t.Fatalf("read gave %v, %v", got, err)
	}

	// An unchanged plan makes no call; a changed list, a new network and a dropped network each make one.
	if got := attachments(t, m, m); len(got) != 0 {
		t.Fatalf("unchanged: %+v", got)
	}
	plan := *m
	plan.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-1": {"10.0.0.50"}, "pn-2": {"10.0.0.60"}})
	if got := attachments(t, &plan, m); len(got) != 2 || got[0].network != "pn-1" || got[1].network != "pn-2" || got[0].bootURL != nil {
		t.Fatalf("change: %+v", got)
	}
	drop := plan
	drop.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-2": {"10.0.0.60"}})
	if got := attachments(t, &drop, &plan); len(got) != 1 || got[0].network != "pn-1" || len(got[0].allowed) != 0 {
		t.Fatalf("drop: %+v", got)
	}

	// An update that only changes the list reads the Server back: state and power may not stay unknown after an apply.
	upd := *m
	upd.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-1": {"10.0.0.70"}})
	upd.State = types.StringUnknown()
	upd.Power = types.StringUnknown()
	if err := r.doUpdate(ctx, &upd, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.State.IsUnknown() || upd.Power.IsUnknown() {
		t.Fatalf("an allowed-addresses-only update left state %v and power %v unknown", upd.State, upd.Power)
	}

	// A change made outside Terraform: a configuration that names no allowed addresses reads the drift back.
	fake.servers["srv-1"].PrivateNetworks[0].AllowedAddresses = []string{"10.0.0.99"}
	outside := *m
	outside.PrivateNetworkAllowed = types.MapNull(types.SetType{ElemType: types.StringType})
	if _, err := r.doRead(ctx, &outside); err != nil {
		t.Fatalf("read: %v", err)
	}
	got, _ = allowedAddressesOf(ctx, outside.PrivateNetworkAllowed)
	if strings.Join(got["pn-1"], ",") != "10.0.0.99" {
		t.Fatalf("drift not read: %v", got)
	}
	// And a Server with none leaves the unset attribute unset.
	none := *m
	none.PrivateNetworkAllowed = types.MapNull(types.SetType{ElemType: types.StringType})
	for _, n := range fake.servers["srv-1"].PrivateNetworks {
		n.AllowedAddresses = nil
	}
	if _, err := r.doRead(ctx, &none); err != nil || !none.PrivateNetworkAllowed.IsNull() {
		t.Fatalf("an unset attribute became %v (%v)", none.PrivateNetworkAllowed, err)
	}
}

// Boot URLs are set once the Server runs, with the plan's allowed addresses of the network (the call replaces that list
// whole), read back for the networks the configuration names (and any other that has one), changed and removed in place,
// and left alone by a change of the allowed addresses only.
func TestServerBootURLs(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}

	m := testServerModel()
	m.PrivateNetworkIDs = stringsToSet([]string{"pn-1", "pn-2"})
	m.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-1": {"10.0.0.50"}})
	m.PrivateNetworkBootURLs = bootURLsValue(map[string]string{"pn-1": " http://10.0.0.2/boot.ipxe "})
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	// One call for the network, with its allowed addresses and its boot URL.
	if len(fake.allowedCalls) != 1 {
		t.Fatalf("create made %d calls: %+v", len(fake.allowedCalls), fake.allowedCalls)
	}
	url := fake.allowedCalls[0]
	if url.GetPrivateNetworkId() != "pn-1" || url.BootUrl == nil || url.GetBootUrl() != "http://10.0.0.2/boot.ipxe" ||
		strings.Join(url.GetAllowedAddresses(), ",") != "10.0.0.50" {
		t.Fatalf("the URL call was %+v", url)
	}

	// Read keeps the named network and shows what the platform has.
	read := *m
	if gone, err := r.doRead(ctx, &read); err != nil || gone {
		t.Fatalf("read: gone=%v err=%v", gone, err)
	}
	got, err := bootURLsOf(ctx, read.PrivateNetworkBootURLs)
	if err != nil || len(got) != 1 || got["pn-1"] != "http://10.0.0.2/boot.ipxe" {
		t.Fatalf("read gave %v, %v", got, err)
	}

	// Unchanged: no call. A new URL on a second network and a changed one each make one, carrying the network's allowed
	// addresses (the call replaces them whole); a dropped one removes it.
	if got := attachments(t, m, m); len(got) != 0 {
		t.Fatalf("unchanged: %+v", got)
	}
	plan := *m
	plan.PrivateNetworkBootURLs = bootURLsValue(map[string]string{"pn-1": "tftp://10.0.0.2/boot.ipxe", "pn-2": "http://10.0.0.2/b"})
	got1 := attachments(t, &plan, m)
	if len(got1) != 2 || got1[0].bootURL == nil || *got1[0].bootURL != "tftp://10.0.0.2/boot.ipxe" || strings.Join(got1[0].allowed, ",") != "10.0.0.50" {
		t.Fatalf("change: %+v", got1)
	}
	drop := plan
	drop.PrivateNetworkBootURLs = bootURLsValue(map[string]string{"pn-2": "http://10.0.0.2/b"})
	if got := attachments(t, &drop, &plan); len(got) != 1 || got[0].network != "pn-1" || got[0].bootURL == nil || *got[0].bootURL != "" {
		t.Fatalf("the removal: %+v", got)
	}

	// A change of the allowed addresses alone leaves the URL where it is: the call leaves boot_url out.
	only := *m
	only.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-1": {"10.0.0.51"}})
	if got := attachments(t, &only, m); len(got) != 1 || got[0].bootURL != nil {
		t.Fatalf("an allowed-addresses change carried a boot URL: %+v", got)
	}
	// Both changed on one network: one call with both.
	both := only
	both.PrivateNetworkBootURLs = bootURLsValue(map[string]string{"pn-1": "http://10.0.0.3/x"})
	if got := attachments(t, &both, m); len(got) != 1 || got[0].bootURL == nil || strings.Join(got[0].allowed, ",") != "10.0.0.51" {
		t.Fatalf("both: %+v", got)
	}

	// A change made outside Terraform: a configuration that names no boot URLs reads the drift back; none leaves it unset.
	fake.servers["srv-1"].PrivateNetworks[0].BootUrl = "http://10.0.0.9/x"
	outside := *m
	outside.PrivateNetworkBootURLs = types.MapNull(types.StringType)
	if _, err := r.doRead(ctx, &outside); err != nil {
		t.Fatalf("read: %v", err)
	}
	got, _ = bootURLsOf(ctx, outside.PrivateNetworkBootURLs)
	if got["pn-1"] != "http://10.0.0.9/x" {
		t.Fatalf("drift not read: %v", got)
	}
	for _, n := range fake.servers["srv-1"].PrivateNetworks {
		n.BootUrl = ""
	}
	none := *m
	none.PrivateNetworkBootURLs = types.MapNull(types.StringType)
	if _, err := r.doRead(ctx, &none); err != nil || !none.PrivateNetworkBootURLs.IsNull() {
		t.Fatalf("an unset attribute became %v (%v)", none.PrivateNetworkBootURLs, err)
	}
}

// attachments is the attachment calls planned to turn prior into plan.
func attachments(t *testing.T, plan, prior *serverModel) []attachmentChange {
	t.Helper()
	got, err := attachmentChanges(context.Background(), plan, prior)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

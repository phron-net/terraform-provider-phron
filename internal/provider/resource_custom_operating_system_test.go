package provider

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

type fakeCustomOSService struct {
	phronv1connect.UnimplementedServerServiceHandler

	mu          sync.Mutex
	items       map[string]*phronv1.CustomOperatingSystem
	byRequest   map[string]string
	gets        map[string]int
	creates     int
	failCreates int
	failImport  bool
	lastCreate  *phronv1.CreateCustomOperatingSystemRequest
	lastUpdate  *phronv1.UpdateCustomOperatingSystemRequest
}

func newFakeCustomOSService() *fakeCustomOSService {
	return &fakeCustomOSService{items: map[string]*phronv1.CustomOperatingSystem{}, byRequest: map[string]string{}, gets: map[string]int{}}
}

func (f *fakeCustomOSService) CreateCustomOperatingSystem(_ context.Context, req *connect.Request[phronv1.CreateCustomOperatingSystemRequest]) (*connect.Response[phronv1.CreateCustomOperatingSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCreates > 0 {
		f.failCreates--
		return nil, connect.NewError(connect.CodeUnavailable, errFake)
	}
	m := req.Msg
	f.lastCreate = m
	if id, ok := f.byRequest[m.GetRequestId()]; ok {
		return connect.NewResponse(&phronv1.CreateCustomOperatingSystemResponse{CustomOperatingSystem: f.items[id]}), nil
	}
	f.creates++
	c := &phronv1.CustomOperatingSystem{
		Id:          "cos-1",
		Name:        m.GetName(),
		Description: m.GetDescription(),
		WorkspaceId: "ws-default",
		State:       phronv1.CustomOperatingSystemState_CUSTOM_OPERATING_SYSTEM_STATE_IMPORTING,
		Location:    "fsn",
		CloudInit:   m.GetCloudInit(),
		LoginUser:   m.GetLoginUser(),
		Kind:        m.GetKind(),
		Firmware:    m.GetFirmware(),
		Tpm:         m.GetTpm(),
		CreatedAt:   timestamppb.New(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)),
	}
	switch s := m.GetSource().(type) {
	case *phronv1.CreateCustomOperatingSystemRequest_DiskBackup:
		c.Source = &phronv1.CustomOperatingSystem_DiskBackup{DiskBackup: s.DiskBackup}
	case *phronv1.CreateCustomOperatingSystemRequest_BucketObject:
		c.Source = &phronv1.CustomOperatingSystem_BucketObject{BucketObject: s.BucketObject}
	case *phronv1.CreateCustomOperatingSystemRequest_Url:
		// The API shows the address without its query string and fragment.
		c.Source = &phronv1.CustomOperatingSystem_Url{Url: &phronv1.CustomOperatingSystemUrlSource{
			HttpsUrl: withoutQuery(s.Url.GetHttpsUrl()), Sha256: s.Url.GetSha256(),
		}}
	case *phronv1.CreateCustomOperatingSystemRequest_CustomOperatingSystemId:
		c.Source = &phronv1.CustomOperatingSystem_CustomOperatingSystemId{CustomOperatingSystemId: s.CustomOperatingSystemId}
	}
	f.items[c.Id] = c
	f.byRequest[m.GetRequestId()] = c.Id
	return connect.NewResponse(&phronv1.CreateCustomOperatingSystemResponse{CustomOperatingSystem: c}), nil
}

func (f *fakeCustomOSService) GetCustomOperatingSystem(_ context.Context, req *connect.Request[phronv1.GetCustomOperatingSystemRequest]) (*connect.Response[phronv1.GetCustomOperatingSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.Msg.GetCustomOperatingSystemId()
	c, ok := f.items[id]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.gets[id]++
	if c.State == phronv1.CustomOperatingSystemState_CUSTOM_OPERATING_SYSTEM_STATE_IMPORTING && f.gets[id] >= 2 {
		if f.failImport {
			c.State = phronv1.CustomOperatingSystemState_CUSTOM_OPERATING_SYSTEM_STATE_FAILED
			c.FailureReason = "the object is not a disk image"
		} else {
			c.State = phronv1.CustomOperatingSystemState_CUSTOM_OPERATING_SYSTEM_STATE_READY
			c.SizeBytes = 10 << 30
			c.MinDiskGib = 10
		}
	}
	return connect.NewResponse(&phronv1.GetCustomOperatingSystemResponse{CustomOperatingSystem: c}), nil
}

func (f *fakeCustomOSService) UpdateCustomOperatingSystem(_ context.Context, req *connect.Request[phronv1.UpdateCustomOperatingSystemRequest]) (*connect.Response[phronv1.UpdateCustomOperatingSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.items[req.Msg.GetCustomOperatingSystemId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.lastUpdate = req.Msg
	c.Name, c.Description, c.CloudInit, c.LoginUser = req.Msg.GetName(), req.Msg.GetDescription(), req.Msg.GetCloudInit(), req.Msg.GetLoginUser()
	return connect.NewResponse(&phronv1.UpdateCustomOperatingSystemResponse{CustomOperatingSystem: c}), nil
}

func (f *fakeCustomOSService) DeleteCustomOperatingSystem(_ context.Context, req *connect.Request[phronv1.DeleteCustomOperatingSystemRequest]) (*connect.Response[phronv1.DeleteCustomOperatingSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.Msg.GetCustomOperatingSystemId()
	if _, ok := f.items[id]; !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	delete(f.items, id)
	return connect.NewResponse(&phronv1.DeleteCustomOperatingSystemResponse{CustomOperatingSystemId: id}), nil
}

func testCustomOSModel() *customOSModel {
	return &customOSModel{
		ID:               types.StringUnknown(),
		Name:             types.StringValue("golden"),
		Description:      types.StringValue("from a bucket"),
		WorkspaceID:      types.StringUnknown(),
		Location:         types.StringValue("fsn"),
		CloudInit:        types.BoolValue(true),
		LoginUser:        types.StringValue("ubuntu"),
		DiskBackup:       types.ObjectNull(cosDiskBackupAttrTypes),
		BucketObject:     types.ObjectValueMust(cosBucketAttrTypes, map[string]attr.Value{"bucket": types.StringValue("images"), "object_key": types.StringValue("golden.qcow2")}),
		URL:              types.ObjectNull(cosURLAttrTypes),
		SourceCustomOSID: types.StringNull(),
		State:            types.StringUnknown(),
		FailureReason:    types.StringUnknown(),
		SizeBytes:        types.Int64Unknown(),
		MinDiskGiB:       types.Int64Unknown(),
		CreatedAt:        types.StringUnknown(),
		Timeouts:         types.ObjectNull(timeoutsAttrTypes),
	}
}

func TestCustomOSLifecycle(t *testing.T) {
	ctx := context.Background()
	fake := newFakeCustomOSService()
	fake.failCreates = 2
	r := &customOSResource{clients: newTestClients(t, fake, nil)}

	m := testCustomOSModel()
	if err := r.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.creates != 1 {
		t.Fatalf("created %d, want 1 (retries must reuse the request id)", fake.creates)
	}
	if m.State.ValueString() != "ready" || m.MinDiskGiB.ValueInt64() != 10 || m.WorkspaceID.ValueString() != "ws-default" {
		t.Fatalf("after create: %+v", m)
	}
	b, ok := fake.lastCreate.GetSource().(*phronv1.CreateCustomOperatingSystemRequest_BucketObject)
	if !ok || b.BucketObject.GetBucket() != "images" || b.BucketObject.GetObjectKey() != "golden.qcow2" {
		t.Fatalf("source not mapped: %+v", fake.lastCreate.GetSource())
	}
	if fake.lastCreate.GetRequestId() == "" || fake.lastCreate.GetLoginUser() != "ubuntu" || !fake.lastCreate.GetCloudInit() {
		t.Fatalf("create request lost fields: %+v", fake.lastCreate)
	}

	// Update changes the in-place fields.
	res, err := r.clients.Server.UpdateCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.UpdateCustomOperatingSystemRequest{
		CustomOperatingSystemId: m.ID.ValueString(), Name: ptr("golden-2"), LoginUser: ptr("admin"),
	}))
	if err != nil || res.Msg.GetCustomOperatingSystem().GetName() != "golden-2" {
		t.Fatalf("update: %v", err)
	}

	// Read maps the source back from the API.
	read := *m
	got, err := r.clients.Server.GetCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.GetCustomOperatingSystemRequest{CustomOperatingSystemId: m.ID.ValueString()}))
	if err != nil {
		t.Fatal(err)
	}
	applyCustomOS(&read, got.Msg.GetCustomOperatingSystem(), true)
	if read.BucketObject.IsNull() || !read.DiskBackup.IsNull() || !read.SourceCustomOSID.IsNull() || read.Name.ValueString() != "golden-2" {
		t.Fatalf("read mapped wrongly: %+v", read)
	}
}

// An installer image is created with its kind, firmware and TPM, and they are read back.
func TestCustomOSInstallMedia(t *testing.T) {
	ctx := context.Background()
	fake := newFakeCustomOSService()
	r := &customOSResource{clients: newTestClients(t, fake, nil)}
	m := testCustomOSModel()
	m.CloudInit, m.LoginUser = types.BoolNull(), types.StringNull()
	m.BucketObject = types.ObjectValueMust(cosBucketAttrTypes, map[string]attr.Value{"bucket": types.StringValue("isos"), "object_key": types.StringValue("win11.iso")})
	m.Kind, m.Firmware, m.TPM = types.StringValue("install_media"), types.StringValue("uefi"), types.BoolValue(true)
	if err := r.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := fake.lastCreate
	if got.GetKind() != phronv1.CustomOperatingSystemKind_CUSTOM_OPERATING_SYSTEM_KIND_INSTALL_MEDIA || got.GetFirmware() != phronv1.ServerFirmware_SERVER_FIRMWARE_UEFI || !got.GetTpm() {
		t.Fatalf("create request: %+v", got)
	}
	if m.Kind.ValueString() != "install_media" || m.Firmware.ValueString() != "uefi" || !m.TPM.ValueBool() {
		t.Fatalf("model after create: kind=%q firmware=%q tpm=%v", m.Kind.ValueString(), m.Firmware.ValueString(), m.TPM.ValueBool())
	}
}

func TestCustomOSImportFailureCarriesReason(t *testing.T) {
	fake := newFakeCustomOSService()
	fake.failImport = true
	r := &customOSResource{clients: newTestClients(t, fake, nil)}
	m := testCustomOSModel()
	err := r.doCreate(context.Background(), m)
	if err == nil || describe(err) == "" {
		t.Fatal("want an error for a FAILED import")
	}
	if got := err.Error(); !strings.Contains(got, "the object is not a disk image") {
		t.Fatalf("failure reason missing: %v", got)
	}
	// The id is kept so the tainted resource is destroyed by the next apply.
	if m.ID.ValueString() != "cos-1" || m.State.ValueString() != "failed" {
		t.Fatalf("state after failure: id=%q state=%q", m.ID.ValueString(), m.State.ValueString())
	}
}

func TestCreateTimeout(t *testing.T) {
	obj := types.ObjectValueMust(timeoutsAttrTypes, map[string]attr.Value{"create": types.StringValue("45m")})
	if d, err := createTimeout(obj); err != nil || d != 45*time.Minute {
		t.Fatalf("got %v %v", d, err)
	}
	if d, _ := createTimeout(types.ObjectNull(timeoutsAttrTypes)); d != 30*time.Minute {
		t.Fatalf("default %v", d)
	}
	bad := types.ObjectValueMust(timeoutsAttrTypes, map[string]attr.Value{"create": types.StringValue("soon")})
	if _, err := createTimeout(bad); err == nil {
		t.Fatal("want an error for a bad duration")
	}
}

func ptr[T any](v T) *T { return &v }

// A file from an https URL is created from the url source, with its checksum, and read back as the address the API
// shows (no query string) unless the configured address is that one plus a query string: then the configuration stays.
func TestCustomOSURLSource(t *testing.T) {
	ctx := context.Background()
	fake := newFakeCustomOSService()
	r := &customOSResource{clients: newTestClients(t, fake, nil)}
	sum := strings.Repeat("ab", 32)
	m := testCustomOSModel()
	m.BucketObject = types.ObjectNull(cosBucketAttrTypes)
	m.URL = types.ObjectValueMust(cosURLAttrTypes, map[string]attr.Value{
		"https_url": types.StringValue("https://cloud.example.org/debian.qcow2?token=secret"),
		"sha256":    types.StringValue(sum),
	})
	if err := r.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	u, ok := fake.lastCreate.GetSource().(*phronv1.CreateCustomOperatingSystemRequest_Url)
	if !ok || u.Url.GetHttpsUrl() != "https://cloud.example.org/debian.qcow2?token=secret" || u.Url.GetSha256() != sum {
		t.Fatalf("source not mapped: %+v", fake.lastCreate.GetSource())
	}
	got, err := r.clients.Server.GetCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.GetCustomOperatingSystemRequest{CustomOperatingSystemId: m.ID.ValueString()}))
	if err != nil {
		t.Fatal(err)
	}
	// Read with the configured address in the state: the token is kept, nothing is planned.
	read := *m
	applyCustomOS(&read, got.Msg.GetCustomOperatingSystem(), true)
	var kept cosURLModel
	read.URL.As(ctx, &kept, basetypes.ObjectAsOptions{})
	if kept.HTTPSURL.ValueString() != "https://cloud.example.org/debian.qcow2?token=secret" || kept.SHA256.ValueString() != sum || !read.BucketObject.IsNull() {
		t.Fatalf("read changed the configured address: %+v", kept)
	}
	// A state with no address (an import) takes what the API shows.
	fresh := customOSModel{}
	applyCustomOS(&fresh, got.Msg.GetCustomOperatingSystem(), true)
	var shown cosURLModel
	fresh.URL.As(ctx, &shown, basetypes.ObjectAsOptions{})
	if shown.HTTPSURL.ValueString() != "https://cloud.example.org/debian.qcow2" {
		t.Fatalf("read did not take the shown address: %+v", shown)
	}
	// No checksum set: the attribute stays null.
	none := testCustomOSModel()
	none.BucketObject = types.ObjectNull(cosBucketAttrTypes)
	none.URL = types.ObjectValueMust(cosURLAttrTypes, map[string]attr.Value{"https_url": types.StringValue("https://cloud.example.org/b.iso"), "sha256": types.StringNull()})
	none.Kind = types.StringValue("install_media")
	none.CloudInit, none.LoginUser = types.BoolNull(), types.StringNull()
	if err := r.doCreate(ctx, none); err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.lastCreate.GetUrl().GetSha256() != "" {
		t.Fatalf("an empty checksum must not be sent: %+v", fake.lastCreate.GetUrl())
	}
}

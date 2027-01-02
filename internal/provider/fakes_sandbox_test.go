package provider

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// fakeSandboxService is an in-memory SandboxService of one Organization. It keeps the contract's rules the provider
// relies on: a create is idempotent on request_id and answers CREATING, the Sandbox is RUNNING when it is read next,
// a delete answers DELETING and the Sandbox is DELETED when it is read next, and SetSandboxTimeouts changes only the
// fields it carries (0 removes the lifetime).
type fakeSandboxService struct {
	phronv1connect.UnimplementedSandboxServiceHandler

	mu        sync.Mutex
	sandboxes map[string]*phronv1.Sandbox
	byRequest map[string]*phronv1.Sandbox
	next      int
	deletes   int
	pauses    int
	resumes   int

	// newestVersion is the template version a create without template_version starts from.
	newestVersion int32
	// refuseLocation is a Location whose creates are refused with RESOURCE_EXHAUSTED.
	refuseLocation string
	// quarantineOnCreate makes a created Sandbox end QUARANTINED instead of RUNNING.
	quarantineOnCreate bool

	// The Sandbox Templates and their versions (see fakes_sandbox_template_test.go).
	templates     map[string]*phronv1.SandboxTemplate
	versions      map[string][]*phronv1.SandboxTemplateVersion
	templateByReq map[string]string
	nextTemplate  int
	nextVersion   int
	// replacedOldest is replace_oldest_unused of every publish, in order.
	replacedOldest []bool

	// The Private Networks a Sandbox can be on (fakes_private_network_test.go).
	networks    map[string]*fakeNetwork
	nextNetwork int
}

func newFakeSandboxService() *fakeSandboxService {
	return &fakeSandboxService{
		sandboxes: map[string]*phronv1.Sandbox{}, byRequest: map[string]*phronv1.Sandbox{}, newestVersion: 1,
		templates: map[string]*phronv1.SandboxTemplate{}, versions: map[string][]*phronv1.SandboxTemplateVersion{},
		templateByReq: map[string]string{}, networks: map[string]*fakeNetwork{},
	}
}

func (f *fakeSandboxService) CreateSandbox(_ context.Context, req *connect.Request[phronv1.CreateSandboxRequest]) (*connect.Response[phronv1.CreateSandboxResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	if prev, ok := f.byRequest[m.GetRequestId()]; ok {
		return connect.NewResponse(&phronv1.CreateSandboxResponse{Sandbox: proto.Clone(prev).(*phronv1.Sandbox)}), nil
	}
	if m.GetLocation() == f.refuseLocation {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("the Workspace is at its limit of 8 running vCPUs"))
	}
	f.next++
	version := f.newestVersion
	if m.TemplateVersion != nil {
		version = m.GetTemplateVersion()
	}
	size := &phronv1.SandboxSize{Vcpus: 1, MemoryGib: 2}
	if m.GetSize() != nil {
		size = proto.Clone(m.GetSize()).(*phronv1.SandboxSize)
	}
	if size.DiskGib == nil {
		disk := int32(4)
		size.DiskGib = &disk
	}
	workspace := m.GetWorkspaceId()
	if workspace == "" {
		workspace = "ws-default"
	}
	idle, retention := int32(600), int32(2592000)
	if m.IdleTimeoutSeconds != nil {
		idle = m.GetIdleTimeoutSeconds()
	}
	if m.PausedRetentionSeconds != nil {
		retention = m.GetPausedRetentionSeconds()
	}
	sb := &phronv1.Sandbox{
		Id: fmt.Sprintf("sb-%d", f.next), Name: m.GetName(), WorkspaceId: workspace, Location: m.GetLocation(),
		TemplateId: m.GetTemplateId(), TemplateVersion: version, Size: size, Cpu: m.GetCpu(),
		State: phronv1.SandboxState_SANDBOX_STATE_CREATING, StateReason: phronv1.SandboxStateReason_SANDBOX_STATE_REASON_NONE,
		IdleTimeoutSeconds: idle, PausedRetentionSeconds: retention, CreatedAt: timestamppb.Now(),
		WakeOnPrivateNetworkConnection: true,
		WakeOnRequest:                  m.WakeOnRequest == nil || m.GetWakeOnRequest(),
	}
	if m.MaxLifetimeSeconds != nil {
		v := m.GetMaxLifetimeSeconds()
		sb.MaxLifetimeSeconds = &v
	}
	sb.EgressPolicy = &phronv1.SandboxEgressPolicy{DefaultAction: phronv1.EgressAction_EGRESS_ACTION_ALLOW}
	if m.GetEgressPolicy() != nil {
		sb.EgressPolicy = proto.Clone(m.GetEgressPolicy()).(*phronv1.SandboxEgressPolicy)
	}
	sb.FileSystems = m.GetFileSystems()
	if len(sb.FileSystems) == 0 && !m.GetWithoutFileSystems() {
		sb.FileSystems = f.templates[m.GetTemplateId()].GetFileSystems()
	}
	ids := m.GetPrivateNetworkIds()
	if len(ids) == 0 && !m.GetWithoutPrivateNetworks() {
		ids = f.templates[m.GetTemplateId()].GetPrivateNetworkIds()
	}
	networks, err := f.attach(ids, m.GetLocation())
	if err != nil {
		return nil, err
	}
	sb.PrivateNetworks = networks
	f.sandboxes[sb.GetId()] = sb
	f.byRequest[m.GetRequestId()] = sb
	return connect.NewResponse(&phronv1.CreateSandboxResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

// GetSandbox answers the Sandbox and moves it one step on: CREATING becomes RUNNING (or QUARANTINED), DELETING DELETED.
func (f *fakeSandboxService) GetSandbox(_ context.Context, req *connect.Request[phronv1.GetSandboxRequest]) (*connect.Response[phronv1.GetSandboxResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	out := proto.Clone(sb).(*phronv1.Sandbox)
	switch sb.GetState() {
	case phronv1.SandboxState_SANDBOX_STATE_CREATING:
		if f.quarantineOnCreate {
			sb.State = phronv1.SandboxState_SANDBOX_STATE_QUARANTINED
		} else {
			sb.State = phronv1.SandboxState_SANDBOX_STATE_RUNNING
		}
	case phronv1.SandboxState_SANDBOX_STATE_DELETING:
		sb.State = phronv1.SandboxState_SANDBOX_STATE_DELETED
	}
	return connect.NewResponse(&phronv1.GetSandboxResponse{Sandbox: out}), nil
}

func (f *fakeSandboxService) DeleteSandbox(_ context.Context, req *connect.Request[phronv1.DeleteSandboxRequest]) (*connect.Response[phronv1.DeleteSandboxResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	f.deletes++
	if sb.GetState() != phronv1.SandboxState_SANDBOX_STATE_DELETED {
		sb.State = phronv1.SandboxState_SANDBOX_STATE_DELETING
	}
	return connect.NewResponse(&phronv1.DeleteSandboxResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

func (f *fakeSandboxService) SetSandboxTimeouts(_ context.Context, req *connect.Request[phronv1.SetSandboxTimeoutsRequest]) (*connect.Response[phronv1.SetSandboxTimeoutsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	m := req.Msg
	if m.WakeOnPrivateNetworkConnection != nil {
		sb.WakeOnPrivateNetworkConnection = m.GetWakeOnPrivateNetworkConnection()
	}
	if m.WakeOnRequest != nil {
		sb.WakeOnRequest = m.GetWakeOnRequest()
	}
	if m.IdleTimeoutSeconds != nil {
		sb.IdleTimeoutSeconds = m.GetIdleTimeoutSeconds()
	}
	if m.MaxLifetimeSeconds != nil {
		if m.GetMaxLifetimeSeconds() == 0 {
			sb.MaxLifetimeSeconds = nil
		} else {
			v := m.GetMaxLifetimeSeconds()
			sb.MaxLifetimeSeconds = &v
		}
	}
	if m.PausedRetentionSeconds != nil {
		sb.PausedRetentionSeconds = m.GetPausedRetentionSeconds()
	}
	return connect.NewResponse(&phronv1.SetSandboxTimeoutsResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

func (f *fakeSandboxService) SetSandboxEgressPolicy(_ context.Context, req *connect.Request[phronv1.SetSandboxEgressPolicyRequest]) (*connect.Response[phronv1.SetSandboxEgressPolicyResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	sb.EgressPolicy = proto.Clone(req.Msg.GetPolicy()).(*phronv1.SandboxEgressPolicy)
	return connect.NewResponse(&phronv1.SetSandboxEgressPolicyResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

func (f *fakeSandboxService) SetSandboxStableName(_ context.Context, req *connect.Request[phronv1.SetSandboxStableNameRequest]) (*connect.Response[phronv1.SetSandboxStableNameResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	sb, ok := f.sandboxes[m.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	if sb.StableName != nil && sb.StableName.GetName() != m.GetName() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the name is set once"))
	}
	sb.StableName = &phronv1.SandboxStableName{Name: m.GetName(), Auth: m.GetAuth(), Url: "https://" + m.GetName() + ".phronsandbox.com"}
	token := ""
	if m.GetAuth() == phronv1.StableNameAuth_STABLE_NAME_AUTH_BEARER_TOKEN {
		token = "tok-" + m.GetName()
	}
	return connect.NewResponse(&phronv1.SetSandboxStableNameResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox), StableNameToken: token}), nil
}

func (f *fakeSandboxService) PauseSandbox(_ context.Context, req *connect.Request[phronv1.PauseSandboxRequest]) (*connect.Response[phronv1.PauseSandboxResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	f.pauses++
	sb.State = phronv1.SandboxState_SANDBOX_STATE_PAUSED
	sb.StateReason = phronv1.SandboxStateReason_SANDBOX_STATE_REASON_REQUESTED
	return connect.NewResponse(&phronv1.PauseSandboxResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

func (f *fakeSandboxService) ResumeSandbox(_ context.Context, req *connect.Request[phronv1.ResumeSandboxRequest]) (*connect.Response[phronv1.ResumeSandboxResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	f.resumes++
	sb.State = phronv1.SandboxState_SANDBOX_STATE_RUNNING
	sb.StateReason = phronv1.SandboxStateReason_SANDBOX_STATE_REASON_NONE
	return connect.NewResponse(&phronv1.ResumeSandboxResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

func (f *fakeSandboxService) SetSandboxFileSystems(_ context.Context, req *connect.Request[phronv1.SetSandboxFileSystemsRequest]) (*connect.Response[phronv1.SetSandboxFileSystemsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	if sb.GetState() != phronv1.SandboxState_SANDBOX_STATE_PAUSED {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("pause the Sandbox first"))
	}
	sb.FileSystems = req.Msg.GetFileSystems()
	return connect.NewResponse(&phronv1.SetSandboxFileSystemsResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

// pause moves a running Sandbox to PAUSED, as the idle timeout does outside Terraform.
func (f *fakeSandboxService) pause(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sandboxes[id].State = phronv1.SandboxState_SANDBOX_STATE_PAUSED
	f.sandboxes[id].StateReason = phronv1.SandboxStateReason_SANDBOX_STATE_REASON_IDLE_TIMEOUT
}

// remove deletes a Sandbox outside Terraform: the API answers NotFound for it from then on.
func (f *fakeSandboxService) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sandboxes, id)
}

// live is the number of Sandboxes that are not deleted.
func (f *fakeSandboxService) live() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, sb := range f.sandboxes {
		if sb.GetState() != phronv1.SandboxState_SANDBOX_STATE_DELETED {
			n++
		}
	}
	return n
}

func (f *fakeSandboxService) idOf(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, sb := range f.sandboxes {
		if sb.GetName() == name && sb.GetState() != phronv1.SandboxState_SANDBOX_STATE_DELETED {
			return sb.GetId()
		}
	}
	return ""
}

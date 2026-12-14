package provider

import (
	"context"
	"fmt"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// The virtual BMC calls of the fake Server service: each turn-on and rotation issues the next password
// ("pw-1", "pw-2", ...), and turning on a BMC that is on answers no password, as the API does.

func (f *fakeServerService) EnableServerBmc(_ context.Context, req *connect.Request[phronv1.EnableServerBmcRequest]) (*connect.Response[phronv1.EnableServerBmcResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if s.GetBmc().GetEnabled() {
		return connect.NewResponse(&phronv1.EnableServerBmcResponse{Server: s}), nil
	}
	s.Bmc = &phronv1.ServerBmc{Enabled: true, Address: "https://" + s.Id + ".bmc.example/redfish/v1/", Username: "admin"}
	return connect.NewResponse(&phronv1.EnableServerBmcResponse{Server: s, Password: f.nextBmcPassword()}), nil
}

func (f *fakeServerService) RotateServerBmcCredential(_ context.Context, req *connect.Request[phronv1.RotateServerBmcCredentialRequest]) (*connect.Response[phronv1.RotateServerBmcCredentialResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok || !s.GetBmc().GetEnabled() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errFake)
	}
	return connect.NewResponse(&phronv1.RotateServerBmcCredentialResponse{Server: s, Password: f.nextBmcPassword()}), nil
}

func (f *fakeServerService) DisableServerBmc(_ context.Context, req *connect.Request[phronv1.DisableServerBmcRequest]) (*connect.Response[phronv1.DisableServerBmcResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	s.Bmc = nil
	return connect.NewResponse(&phronv1.DisableServerBmcResponse{Server: s}), nil
}

// nextBmcPassword is called with f.mu held.
func (f *fakeServerService) nextBmcPassword() string {
	f.bmcPasswords++
	return fmt.Sprintf("pw-%d", f.bmcPasswords)
}

// fakeLoadBalancerService answers like the API: a new or changed load balancer is PROVISIONING until it has been read
// twice, and a listener without a health check is answered with the TCP connect check the API applies to it.
type fakeLoadBalancerService struct {
	phronv1connect.UnimplementedLoadBalancerServiceHandler

	mu      sync.Mutex
	lbs     map[string]*phronv1.LoadBalancer
	gets    map[string]int
	updates int
}

func newFakeLoadBalancerService() *fakeLoadBalancerService {
	return &fakeLoadBalancerService{lbs: map[string]*phronv1.LoadBalancer{}, gets: map[string]int{}}
}

// echoListeners is what the API holds for the listeners asked for: a TCP connect check where none was given.
func echoListeners(ls []*phronv1.LoadBalancerListener) []*phronv1.LoadBalancerListener {
	for _, l := range ls {
		if l.HealthCheck == nil {
			l.HealthCheck = &phronv1.LoadBalancerHealthCheck{Protocol: phronv1.LoadBalancerHealthCheckProtocol_LOAD_BALANCER_HEALTH_CHECK_PROTOCOL_TCP}
		}
	}
	return ls
}

func lbTargets(ids []string) []*phronv1.LoadBalancerTarget {
	out := make([]*phronv1.LoadBalancerTarget, 0, len(ids))
	for _, id := range ids {
		out = append(out, &phronv1.LoadBalancerTarget{ServerId: id})
	}
	return out
}

func (f *fakeLoadBalancerService) CreateLoadBalancer(_ context.Context, req *connect.Request[phronv1.CreateLoadBalancerRequest]) (*connect.Response[phronv1.CreateLoadBalancerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	workspace := m.GetWorkspaceId()
	if workspace == "" {
		workspace = "ws-default"
	}
	lb := &phronv1.LoadBalancer{
		Id:          fmt.Sprintf("lb-%d", len(f.lbs)+1),
		Name:        m.GetName(),
		WorkspaceId: workspace,
		Location:    m.GetLocation(),
		Type:        m.GetType(),
		Algorithm:   m.GetAlgorithm(),
		State:       phronv1.LoadBalancerState_LOAD_BALANCER_STATE_PROVISIONING,
		Ipv6Address: "2001:db8:lb::1",
		Listeners:   echoListeners(m.GetListeners()),
		Targets:     lbTargets(m.GetTargetServerIds()),
		CreatedAt:   timestamppb.Now(),
	}
	f.lbs[lb.Id] = lb
	return connect.NewResponse(&phronv1.CreateLoadBalancerResponse{LoadBalancer: lb}), nil
}

func (f *fakeLoadBalancerService) GetLoadBalancer(_ context.Context, req *connect.Request[phronv1.GetLoadBalancerRequest]) (*connect.Response[phronv1.GetLoadBalancerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	lb, ok := f.lbs[req.Msg.GetLoadBalancerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.gets[lb.Id]++
	if f.gets[lb.Id] >= 2 {
		lb.State = phronv1.LoadBalancerState_LOAD_BALANCER_STATE_ACTIVE
	}
	return connect.NewResponse(&phronv1.GetLoadBalancerResponse{LoadBalancer: lb}), nil
}

func (f *fakeLoadBalancerService) UpdateLoadBalancer(_ context.Context, req *connect.Request[phronv1.UpdateLoadBalancerRequest]) (*connect.Response[phronv1.UpdateLoadBalancerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	lb, ok := f.lbs[m.GetLoadBalancerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.updates++
	if m.GetName() != "" {
		lb.Name = m.GetName()
	}
	if m.GetType() != phronv1.LoadBalancerType_LOAD_BALANCER_TYPE_UNSPECIFIED {
		lb.Type = m.GetType()
	}
	if m.GetAlgorithm() != phronv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_UNSPECIFIED {
		lb.Algorithm = m.GetAlgorithm()
	}
	if m.Listeners != nil {
		lb.Listeners = echoListeners(m.GetListeners().GetListeners())
	}
	if m.Targets != nil {
		lb.Targets = lbTargets(m.GetTargets().GetServerIds())
	}
	lb.State = phronv1.LoadBalancerState_LOAD_BALANCER_STATE_PROVISIONING
	f.gets[lb.Id] = 0
	return connect.NewResponse(&phronv1.UpdateLoadBalancerResponse{LoadBalancer: lb}), nil
}

func (f *fakeLoadBalancerService) DeleteLoadBalancer(_ context.Context, req *connect.Request[phronv1.DeleteLoadBalancerRequest]) (*connect.Response[phronv1.DeleteLoadBalancerResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.lbs[req.Msg.GetLoadBalancerId()]; !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	delete(f.lbs, req.Msg.GetLoadBalancerId())
	return connect.NewResponse(&phronv1.DeleteLoadBalancerResponse{}), nil
}

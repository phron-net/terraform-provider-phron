package provider

// The Private Network half of the fakes. One store serves both services, so a network with a Sandbox on it cannot be
// deleted, as at the API. The refusals are the API's sentences.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// fakeNetwork is one Private Network. refusal, when set, is why it cannot be attached.
type fakeNetwork struct {
	network *phronv1.PrivateNetwork
	refusal string
}

// addNetwork makes a ready network in loc-1 outside Terraform and returns its id.
func (f *fakeSandboxService) addNetwork(name, location, cidr, refusal string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.newNetwork(name, location, cidr, refusal).network.GetId()
}

func (f *fakeSandboxService) newNetwork(name, location, cidr, refusal string) *fakeNetwork {
	f.nextNetwork++
	n := &fakeNetwork{refusal: refusal, network: &phronv1.PrivateNetwork{
		Id: fmt.Sprintf("net-%d", f.nextNetwork), Name: name, WorkspaceId: "ws-default", Location: location, Ipv4Cidr: cidr,
		State: phronv1.PrivateNetworkState_PRIVATE_NETWORK_STATE_READY, CreatedAt: timestamppb.Now(),
	}}
	f.networks[n.network.GetId()] = n
	return n
}

// attach is what a Sandbox in location reports for these networks, or the API's refusal. The caller holds the lock.
func (f *fakeSandboxService) attach(ids []string, location string) ([]*phronv1.SandboxPrivateNetwork, error) {
	refuse := func(format string, args ...any) error {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(format, args...))
	}
	var out []*phronv1.SandboxPrivateNetwork
	var taken []*phronv1.PrivateNetwork
	for _, id := range ids {
		n, ok := f.networks[id]
		if !ok {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Private Network"))
		}
		if n.refusal != "" {
			return nil, refuse("%s", n.refusal)
		}
		if n.network.GetLocation() != location {
			return nil, refuse("Private Network %s is in %s, and the Sandbox is in %s. Attach a Private Network of the Sandbox's Location.",
				n.network.GetName(), n.network.GetLocation(), location)
		}
		for _, other := range taken {
			if other.GetIpv4Cidr() == n.network.GetIpv4Cidr() {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
					"The address ranges of Private Networks %s and %s overlap, so a Sandbox cannot be on both.", other.GetName(), n.network.GetName()))
			}
		}
		taken = append(taken, n.network)
		out = append(out, &phronv1.SandboxPrivateNetwork{PrivateNetworkId: id, GatewayAddresses: []string{id + "-gateway-1", id + "-gateway-2"}})
	}
	return out, nil
}

func (f *fakeSandboxService) SetSandboxPrivateNetworks(_ context.Context, req *connect.Request[phronv1.SetSandboxPrivateNetworksRequest]) (*connect.Response[phronv1.SetSandboxPrivateNetworksResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	if s := sb.GetState(); s != phronv1.SandboxState_SANDBOX_STATE_RUNNING && s != phronv1.SandboxState_SANDBOX_STATE_PAUSED {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The Private Networks of a Sandbox can be changed while it runs or is paused."))
	}
	networks, err := f.attach(req.Msg.GetPrivateNetworkIds(), sb.GetLocation())
	if err != nil {
		return nil, err
	}
	// A network that stays keeps its accepted ports and its address.
	for i, n := range networks {
		for _, old := range sb.GetPrivateNetworks() {
			if old.GetPrivateNetworkId() == n.GetPrivateNetworkId() {
				networks[i] = old
			}
		}
	}
	sb.PrivateNetworks = networks
	return connect.NewResponse(&phronv1.SetSandboxPrivateNetworksResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
}

func (f *fakeSandboxService) SetSandboxPrivateNetworkPorts(_ context.Context, req *connect.Request[phronv1.SetSandboxPrivateNetworkPortsRequest]) (*connect.Response[phronv1.SetSandboxPrivateNetworkPortsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[req.Msg.GetSandboxId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Sandbox"))
	}
	for _, n := range sb.GetPrivateNetworks() {
		if n.GetPrivateNetworkId() != req.Msg.GetPrivateNetworkId() {
			continue
		}
		n.AcceptedPorts = req.Msg.GetPorts()
		n.Ipv4Address = ""
		if len(n.AcceptedPorts) > 0 {
			n.Ipv4Address = "10.0.0.9"
		}
		return connect.NewResponse(&phronv1.SetSandboxPrivateNetworkPortsResponse{Sandbox: proto.Clone(sb).(*phronv1.Sandbox)}), nil
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Private Network"))
}

// networksOf is the ids of the networks the Sandbox of this name is on.
func (f *fakeSandboxService) networksOf(name string) []string {
	id := f.idOf(name)
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, n := range f.sandboxes[id].GetPrivateNetworks() {
		out = append(out, n.GetPrivateNetworkId())
	}
	slices.Sort(out)
	return out
}

func (f *fakeSandboxService) liveNetworks() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.networks)
}

// fakeSandboxNetworks is the ServerService over the Sandbox fake's networks.
type fakeSandboxNetworks struct {
	phronv1connect.UnimplementedServerServiceHandler

	store *fakeSandboxService
}

func (s *fakeSandboxNetworks) CreatePrivateNetwork(_ context.Context, req *connect.Request[phronv1.CreatePrivateNetworkRequest]) (*connect.Response[phronv1.CreatePrivateNetworkResponse], error) {
	f := s.store
	f.mu.Lock()
	defer f.mu.Unlock()
	cidr := req.Msg.GetIpv4Cidr()
	if cidr == "" {
		cidr = fmt.Sprintf("10.%d.0.0/24", f.nextNetwork)
	}
	n := f.newNetwork(req.Msg.GetName(), req.Msg.GetLocation(), cidr, "")
	return connect.NewResponse(&phronv1.CreatePrivateNetworkResponse{PrivateNetwork: proto.Clone(n.network).(*phronv1.PrivateNetwork)}), nil
}

func (s *fakeSandboxNetworks) GetPrivateNetwork(_ context.Context, req *connect.Request[phronv1.GetPrivateNetworkRequest]) (*connect.Response[phronv1.GetPrivateNetworkResponse], error) {
	f := s.store
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.networks[req.Msg.GetPrivateNetworkId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such Private Network"))
	}
	return connect.NewResponse(&phronv1.GetPrivateNetworkResponse{PrivateNetwork: proto.Clone(n.network).(*phronv1.PrivateNetwork)}), nil
}

func (s *fakeSandboxNetworks) DeletePrivateNetwork(_ context.Context, req *connect.Request[phronv1.DeletePrivateNetworkRequest]) (*connect.Response[phronv1.DeletePrivateNetworkResponse], error) {
	f := s.store
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.Msg.GetPrivateNetworkId()
	for _, sb := range f.sandboxes {
		if sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_DELETED {
			continue
		}
		for _, n := range sb.GetPrivateNetworks() {
			if n.GetPrivateNetworkId() == id {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(
					"Detach every Sandbox from this Private Network, or delete the Sandbox, before deleting it."))
			}
		}
	}
	delete(f.networks, id)
	return connect.NewResponse(&phronv1.DeletePrivateNetworkResponse{}), nil
}

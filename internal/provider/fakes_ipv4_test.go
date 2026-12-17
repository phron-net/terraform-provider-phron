package provider

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// fakeIPv4s is the IPv4 Address stock of the fake Server service. Addresses are numbered from 203.0.113.1 in the order
// they are bought, a create is idempotent on request_id, and an attached address is listed in its Server's
// ipv4_addresses, main first, as the API does. The fake has no stock limit.
type fakeIPv4s struct {
	byID      map[string]*phronv1.Ipv4Address
	byRequest map[string]string
	next      int
}

func (f *fakeIPv4s) init() {
	if f.byID == nil {
		f.byID = map[string]*phronv1.Ipv4Address{}
		f.byRequest = map[string]string{}
	}
}

// defaultRDNS is the generic name the provider gives an address while none is set.
func defaultRDNS(address string) string {
	return "static-" + strings.ReplaceAll(address, ".", "-") + ".ipv4.example.net"
}

// buyAddresses buys n addresses for a new Server of the fake and attaches them, the first one main. Callers hold f.mu.
func (f *fakeServerService) buyAddresses(s *phronv1.Server, n int) {
	f.ipv4.init()
	for i := 0; i < n; i++ {
		a := f.newAddress(s.GetLocation(), "ws-default")
		f.attach(a, s)
	}
}

// newAddress holds a new address. Callers hold f.mu.
func (f *fakeServerService) newAddress(location, workspace string) *phronv1.Ipv4Address {
	f.ipv4.next++
	addr := fmt.Sprintf("203.0.113.%d", f.ipv4.next)
	a := &phronv1.Ipv4Address{
		Id:          fmt.Sprintf("ip-%d", f.ipv4.next),
		WorkspaceId: workspace,
		Location:    location,
		Address:     addr,
		ReverseDns:  defaultRDNS(addr),
		State:       phronv1.Ipv4AddressState_IPV4_ADDRESS_STATE_HELD,
	}
	f.ipv4.byID[a.GetId()] = a
	return a
}

// attach puts a held, unattached address on s as its newest address, main when s has none. Callers hold f.mu.
func (f *fakeServerService) attach(a *phronv1.Ipv4Address, s *phronv1.Server) {
	a.ServerId = s.GetId()
	a.Main = len(s.Ipv4Addresses) == 0
	s.Ipv4Addresses = append(s.Ipv4Addresses, a)
}

// detachFromServer takes a off its Server; the next address becomes main. Callers hold f.mu.
func (f *fakeServerService) detachFromServer(a *phronv1.Ipv4Address) {
	s := f.servers[a.GetServerId()]
	if s != nil {
		kept := s.Ipv4Addresses[:0]
		for _, x := range s.Ipv4Addresses {
			if x != a {
				kept = append(kept, x)
			}
		}
		s.Ipv4Addresses = kept
		if a.GetMain() && len(s.Ipv4Addresses) > 0 {
			s.Ipv4Addresses[0].Main = true
		}
	}
	a.ServerId = ""
	a.Main = false
}

// detachAllOf keeps the addresses of a deleted Server: they are detached and held, billed as before.
func (f *fakeServerService) detachAllOf(serverID string) {
	for _, a := range f.ipv4.byID {
		if a.GetServerId() == serverID {
			a.ServerId = ""
			a.Main = false
		}
	}
}

func (f *fakeServerService) ipv4Get(id string) (*phronv1.Ipv4Address, error) {
	f.ipv4.init()
	a, ok := f.ipv4.byID[id]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	return a, nil
}

func (f *fakeServerService) ListIpv4Addresses(_ context.Context, req *connect.Request[phronv1.ListIpv4AddressesRequest]) (*connect.Response[phronv1.ListIpv4AddressesResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ipv4.init()
	var out []*phronv1.Ipv4Address
	for i := 1; i <= f.ipv4.next; i++ {
		a := f.ipv4.byID[fmt.Sprintf("ip-%d", i)]
		if a != nil && (req.Msg.GetWorkspaceId() == "" || a.GetWorkspaceId() == req.Msg.GetWorkspaceId()) {
			out = append(out, a)
		}
	}
	return connect.NewResponse(&phronv1.ListIpv4AddressesResponse{Ipv4Addresses: out}), nil
}

func (f *fakeServerService) CreateIpv4Address(_ context.Context, req *connect.Request[phronv1.CreateIpv4AddressRequest]) (*connect.Response[phronv1.CreateIpv4AddressResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ipv4.init()
	if id, ok := f.ipv4.byRequest[req.Msg.GetRequestId()]; ok {
		return connect.NewResponse(&phronv1.CreateIpv4AddressResponse{Ipv4Address: f.ipv4.byID[id]}), nil
	}
	workspace := req.Msg.GetWorkspaceId()
	if workspace == "" {
		workspace = "ws-default"
	}
	a := f.newAddress(req.Msg.GetLocation(), workspace)
	f.ipv4.byRequest[req.Msg.GetRequestId()] = a.GetId()
	return connect.NewResponse(&phronv1.CreateIpv4AddressResponse{Ipv4Address: a}), nil
}

func (f *fakeServerService) GetIpv4Address(_ context.Context, req *connect.Request[phronv1.GetIpv4AddressRequest]) (*connect.Response[phronv1.GetIpv4AddressResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, err := f.ipv4Get(req.Msg.GetIpv4AddressId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&phronv1.GetIpv4AddressResponse{Ipv4Address: a}), nil
}

func (f *fakeServerService) DeleteIpv4Address(_ context.Context, req *connect.Request[phronv1.DeleteIpv4AddressRequest]) (*connect.Response[phronv1.DeleteIpv4AddressResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, err := f.ipv4Get(req.Msg.GetIpv4AddressId())
	if err != nil {
		return nil, err
	}
	if a.GetServerId() != "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("detach it first"))
	}
	delete(f.ipv4.byID, a.GetId())
	return connect.NewResponse(&phronv1.DeleteIpv4AddressResponse{Ipv4AddressId: a.GetId()}), nil
}

func (f *fakeServerService) AttachIpv4Address(_ context.Context, req *connect.Request[phronv1.AttachIpv4AddressRequest]) (*connect.Response[phronv1.AttachIpv4AddressResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, err := f.ipv4Get(req.Msg.GetIpv4AddressId())
	if err != nil {
		return nil, err
	}
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if s.GetLocation() != a.GetLocation() {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("the Server is in another Location"))
	}
	if a.GetServerId() != "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the address is attached to another Server; detach it first"))
	}
	f.attach(a, s)
	return connect.NewResponse(&phronv1.AttachIpv4AddressResponse{Ipv4Address: a}), nil
}

func (f *fakeServerService) DetachIpv4Address(_ context.Context, req *connect.Request[phronv1.DetachIpv4AddressRequest]) (*connect.Response[phronv1.DetachIpv4AddressResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, err := f.ipv4Get(req.Msg.GetIpv4AddressId())
	if err != nil {
		return nil, err
	}
	f.detachFromServer(a)
	return connect.NewResponse(&phronv1.DetachIpv4AddressResponse{Ipv4Address: a}), nil
}

func (f *fakeServerService) SetIpv4AddressReverseDns(_ context.Context, req *connect.Request[phronv1.SetIpv4AddressReverseDnsRequest]) (*connect.Response[phronv1.SetIpv4AddressReverseDnsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, err := f.ipv4Get(req.Msg.GetIpv4AddressId())
	if err != nil {
		return nil, err
	}
	if name := req.Msg.GetReverseDns(); name != "" {
		a.ReverseDns = name
	} else {
		a.ReverseDns = defaultRDNS(a.GetAddress())
	}
	return connect.NewResponse(&phronv1.SetIpv4AddressReverseDnsResponse{Ipv4Address: a}), nil
}

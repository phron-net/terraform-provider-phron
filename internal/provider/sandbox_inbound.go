package provider

// Connections into a Sandbox from its Private Networks: the TCP ports it accepts on each (replaced as a whole, per
// network), the address it has there, and whether such a connection, or a request to the Sandbox's addresses, wakes it.

import (
	"context"
	"maps"
	"slices"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// maxAcceptedPorts is the most ports a Sandbox accepts from one Private Network.
const maxAcceptedPorts = 16

var portSetType = types.SetType{ElemType: types.Int64Type}

// addInboundAttributes adds the attributes of this file to the phron_sandbox schema.
func addInboundAttributes(attrs map[string]schema.Attribute) {
	attrs["private_network_ports"] = schema.MapAttribute{
		ElementType: portSetType,
		Optional:    true,
		Description: "For each Private Network, by its id, the TCP ports the Sandbox accepts connections on from it, at most 16 each; 25, 80, 465 and 49983 cannot be accepted: port 80 belongs to the Sandbox itself, so serve an app that would use it on another port, such as 8080. " +
			"The network must be in the Sandbox's `private_network_ids` or its template's. None is accepted until you name one. " +
			"Servers and Sandboxes on the network then connect to the Sandbox's address in `private_network_addresses`, without a token, so protect the app with a password. " +
			"The app must listen on IPv4 or on all addresses, and does not see the caller's address. " +
			"A connection wakes a paused Sandbox unless `wake_on_private_network_connection` is false, and a running Sandbox is billed. Accepting connections has no charge. " +
			"Set, it is the whole list: a network left out accepts none, and `{}` is none anywhere. Left out, what is accepted is not managed, and removing the argument leaves it. Changed in place.",
		Validators: []validator.Map{mapvalidator.ValueSetsAre(
			setvalidator.SizeAtMost(maxAcceptedPorts),
			setvalidator.ValueInt64sAre(int64validator.Between(1, 65535), int64validator.NoneOf(25, 80, 465, 49983)),
		)},
	}
	attrs["private_network_addresses"] = schema.MapAttribute{
		ElementType:   types.StringType,
		Computed:      true,
		Description:   "For each Private Network the Sandbox accepts ports from, by its id, the Sandbox's IPv4 address there. It stays the same over a pause and a resume.",
		PlanModifiers: []planmodifier.Map{keepAddresses{mapplanmodifier.UseStateForUnknown()}},
	}
	attrs["wake_on_private_network_connection"] = schema.BoolAttribute{
		Optional:      true,
		Computed:      true,
		Description:   "Whether a connection from a Private Network wakes the Sandbox while it is paused. Left out, it is true for a new Sandbox. A health check from a Server keeps a Sandbox that it wakes running, and billed. Changed in place.",
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
	attrs["wake_on_request"] = schema.BoolAttribute{
		Optional:      true,
		Computed:      true,
		Description:   "Whether a request to one of the Sandbox's addresses (a preview URL or its stable name) wakes the Sandbox while it is paused. While false, the addresses stay the same and answer again once the Sandbox is resumed. Left out, it is true for a new Sandbox. Changed in place.",
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
}

// keepAddresses keeps the addresses in a plan that leaves the networks and the ports as they are.
type keepAddresses struct{ planmodifier.Map }

func (keepAddresses) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if req.State.Raw.IsNull() || req.StateValue.IsNull() {
		return
	}
	var ids, priorIDs types.Set
	var ports, priorPorts types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("private_network_ids"), &ids)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("private_network_ids"), &priorIDs)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("private_network_ports"), &ports)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("private_network_ports"), &priorPorts)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if (ids.IsNull() || ids.Equal(priorIDs)) && (ports.IsNull() || ports.Equal(priorPorts)) {
		resp.PlanValue = req.StateValue
	}
}

// networkAddresses is the Sandbox's own address on each network it accepts ports from.
func networkAddresses(sb *phronv1.Sandbox) types.Map {
	out := map[string]attr.Value{}
	for _, n := range sb.GetPrivateNetworks() {
		if n.GetIpv4Address() != "" {
			out[n.GetPrivateNetworkId()] = types.StringValue(n.GetIpv4Address())
		}
	}
	return types.MapValueMust(types.StringType, out)
}

func portSet(ports []uint32) types.Set {
	elements := make([]attr.Value, 0, len(ports))
	for _, p := range ports {
		elements = append(elements, types.Int64Value(int64(p)))
	}
	return types.SetValueMust(types.Int64Type, elements)
}

// acceptedPorts is what the API reports, as the configured map writes it: every configured network, accepting none
// included, and every other network that accepts a port.
func acceptedPorts(configured types.Map, sb *phronv1.Sandbox) types.Map {
	out := map[string]attr.Value{}
	for id := range configured.Elements() {
		out[id] = portSet(nil)
	}
	for _, n := range sb.GetPrivateNetworks() {
		if len(n.GetAcceptedPorts()) > 0 {
			out[n.GetPrivateNetworkId()] = portSet(n.GetAcceptedPorts())
		}
	}
	return types.MapValueMust(portSetType, out)
}

// setPorts makes the ports accepted on every network the wanted ones, one network at a time.
func (r *sandboxResource) setPorts(ctx context.Context, id string, wanted types.Map, diags *diag.Diagnostics) error {
	lists := map[string][]int64{}
	diags.Append(wanted.ElementsAs(ctx, &lists, false)...)
	if diags.HasError() {
		return nil
	}
	sb, err := getSandbox(ctx, r.clients, id)
	if err != nil {
		return err
	}
	current := map[string][]uint32{}
	for _, n := range sb.GetPrivateNetworks() {
		current[n.GetPrivateNetworkId()] = slices.Sorted(slices.Values(n.GetAcceptedPorts()))
	}
	// A network named with ports and not attached is sent too: the API says what is wrong with it.
	for network, list := range lists {
		if _, ok := current[network]; !ok && len(list) > 0 {
			current[network] = nil
		}
	}
	for _, network := range slices.Sorted(maps.Keys(current)) {
		ports := make([]uint32, 0, len(lists[network]))
		for _, p := range lists[network] {
			ports = append(ports, uint32(p))
		}
		slices.Sort(ports)
		if slices.Equal(ports, current[network]) {
			continue
		}
		err := retryUnavailable(ctx, func() error {
			_, err := r.clients.Sandbox.SetSandboxPrivateNetworkPorts(ctx, connect.NewRequest(&phronv1.SetSandboxPrivateNetworkPortsRequest{
				SandboxId: id, PrivateNetworkId: network, Ports: ports,
			}))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// setWake changes whether a connection from a Private Network wakes the Sandbox.
func (r *sandboxResource) setWake(ctx context.Context, id string, wake bool) error {
	_, err := r.clients.Sandbox.SetSandboxTimeouts(ctx, connect.NewRequest(&phronv1.SetSandboxTimeoutsRequest{
		SandboxId: id, WakeOnPrivateNetworkConnection: &wake,
	}))
	return err
}

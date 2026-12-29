package provider

// The Private Networks of a Sandbox and of a Sandbox Template: sets of ids. A Sandbox's list changes in place, running
// or paused. A Sandbox whose configuration does not name the list has its template's, and reports it.

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// maxPrivateNetworks is the most Private Networks one Sandbox or template takes.
const maxPrivateNetworks = 4

var gatewayAddressesType = types.SetType{ElemType: types.StringType}

func privateNetworkIDValidators() []validator.Set {
	return []validator.Set{
		setvalidator.SizeAtMost(maxPrivateNetworks),
		setvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1)),
	}
}

// privateNetworkIDs is the list a set names; a null or unknown set names none.
func privateNetworkIDs(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	var ids []string
	diags.Append(set.ElementsAs(ctx, &ids, false)...)
	return ids
}

func stringSet(values []string) types.Set {
	elements := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elements = append(elements, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, elements)
}

// attachedNetworks is the set of the networks the API reports a Sandbox on; empty when it is on none.
func attachedNetworks(sb *phronv1.Sandbox) types.Set {
	ids := make([]string, 0, len(sb.GetPrivateNetworks()))
	for _, n := range sb.GetPrivateNetworks() {
		ids = append(ids, n.GetPrivateNetworkId())
	}
	return stringSet(ids)
}

// gatewayAddresses is, for each network the Sandbox is on, the addresses its connections come from.
func gatewayAddresses(sb *phronv1.Sandbox) types.Map {
	out := map[string]attr.Value{}
	for _, n := range sb.GetPrivateNetworks() {
		out[n.GetPrivateNetworkId()] = stringSet(n.GetGatewayAddresses())
	}
	return types.MapValueMust(gatewayAddressesType, out)
}

// keepWhileSameNetworks keeps the addresses in a plan that leaves the Sandbox's networks as they are, so that what uses
// them is not planned again. With other networks they are known after the apply.
func keepWhileSameNetworks() planmodifier.Map {
	return keepGatewayAddresses{mapplanmodifier.UseStateForUnknown()}
}

type keepGatewayAddresses struct{ planmodifier.Map }

func (keepGatewayAddresses) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if req.State.Raw.IsNull() || req.StateValue.IsNull() {
		return
	}
	var configured, prior types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("private_network_ids"), &configured)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("private_network_ids"), &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured.IsNull() || (!configured.IsUnknown() && configured.Equal(prior)) {
		resp.PlanValue = req.StateValue
	}
}

// replaceWhenOtherPrivateNetworks replaces a template when its list names other networks. A list left out and an empty
// one are the same list.
func replaceWhenOtherPrivateNetworks() planmodifier.Set {
	const why = "Changing the Private Networks replaces the template."
	return setplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
		bothNone := len(req.StateValue.Elements()) == 0 && len(req.PlanValue.Elements()) == 0
		resp.RequiresReplace = req.PlanValue.IsUnknown() || (!bothNone && !req.PlanValue.Equal(req.StateValue))
	}, why, why)
}

// setPrivateNetworks makes the Sandbox's list the wanted one. The API changes it on a running and on a paused Sandbox,
// which keeps its memory.
func (r *sandboxResource) setPrivateNetworks(ctx context.Context, id string, wanted []string) error {
	return retryUnavailable(ctx, func() error {
		_, err := r.clients.Sandbox.SetSandboxPrivateNetworks(ctx, connect.NewRequest(&phronv1.SetSandboxPrivateNetworksRequest{
			SandboxId: id, PrivateNetworkIds: wanted,
		}))
		return err
	})
}

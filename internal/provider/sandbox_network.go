package provider

// A phron_sandbox's stable name and egress policy. Both are set with their own calls, and both are managed only when
// the configuration names them: a Sandbox whose configuration names neither keeps its template's egress policy, and
// what another client sets on it is not a difference to apply.

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var egressRuleType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"action":    types.StringType,
	"domain":    types.StringType,
	"cidr":      types.StringType,
	"port_from": types.Int64Type,
	"port_to":   types.Int64Type,
}}

type egressRuleModel struct {
	Action   types.String `tfsdk:"action"`
	Domain   types.String `tfsdk:"domain"`
	CIDR     types.String `tfsdk:"cidr"`
	PortFrom types.Int64  `tfsdk:"port_from"`
	PortTo   types.Int64  `tfsdk:"port_to"`
}

// replaceWhenRemoved replaces the Sandbox when a set value is taken out of the configuration: the API has no call
// that takes it back.
func replaceWhenRemoved() planmodifier.String {
	const why = "Removing it replaces the Sandbox."
	return stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull() && req.ConfigValue.IsNull()
	}, why, why)
}

// addNetworkAttributes adds the attributes of this file to the phron_sandbox schema.
func addNetworkAttributes(attrs map[string]schema.Attribute) {
	port := []validator.Int64{int64validator.Between(1, 65535)}
	attrs["egress_default"] = schema.StringAttribute{
		Optional: true,
		Description: "What the Sandbox's outgoing connections do when no rule of `egress_rules` matches: `allow` or `deny`. " +
			"Left out, the Sandbox keeps its template's egress policy. Changed in place; removing it replaces the Sandbox. " +
			"Private address ranges, Phron's own networks and mail ports 25 and 465 are closed whatever the policy says. The one exception is the address ranges of the Private Networks in `private_network_ids`: " +
			"there the rules that name addresses or no destination apply and a `domain` rule does not; ports 25 and 465 stay closed there too.",
		Validators:    []validator.String{stringvalidator.OneOf("allow", "deny")},
		PlanModifiers: []planmodifier.String{replaceWhenRemoved()},
	}
	attrs["egress_rules"] = schema.ListNestedAttribute{
		Optional:    true,
		Description: "Egress rules: the most specific rule that matches a connection decides it, and between equally specific ones a `deny` wins; their order means nothing. At most 100. Needs `egress_default`. Changed in place.",
		Validators: []validator.List{
			listvalidator.SizeBetween(1, 100),
			listvalidator.AlsoRequires(path.MatchRoot("egress_default")),
		},
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"action": schema.StringAttribute{
				Required:    true,
				Description: "`allow` or `deny`.",
				Validators:  []validator.String{stringvalidator.OneOf("allow", "deny")},
			},
			"domain": schema.StringAttribute{
				Optional:    true,
				Description: "The destination by name, such as `api.example.com` or `*.example.com`. Left out together with `cidr`, the rule matches any destination.",
				Validators:  []validator.String{stringvalidator.ConflictsWith(path.MatchRelative().AtParent().AtName("cidr"))},
			},
			"cidr": schema.StringAttribute{
				Optional:    true,
				Description: "The destination by address block, such as `192.0.2.0/24`.",
			},
			"port_from": schema.Int64Attribute{
				Optional:    true,
				Description: "The first port of a range. Left out together with `port_to`, the rule matches every port.",
				Validators:  append([]validator.Int64{int64validator.AlsoRequires(path.MatchRelative().AtParent().AtName("port_to"))}, port...),
			},
			"port_to": schema.Int64Attribute{
				Optional:    true,
				Description: "The last port of the range.",
				Validators:  append([]validator.Int64{int64validator.AlsoRequires(path.MatchRelative().AtParent().AtName("port_from"))}, port...),
			},
		}},
	}
	attrs["stable_name"] = schema.StringAttribute{
		Optional: true,
		Description: "The Sandbox's stable name: it answers at `https://<name>.phronsandbox.com` on port 8080. 3 to 40 lowercase letters, " +
			"digits and single hyphens, starting with a letter. A name is set once: changing or removing it replaces the Sandbox. " +
			"Once a Sandbox is deleted, only a Sandbox of the same Workspace can take its name, and the name then has a new token. Set together with `stable_name_auth`.",
		Validators: []validator.String{stringvalidator.LengthBetween(3, 40)},
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.StateValue.IsNull() && !req.PlanValue.Equal(req.StateValue)
		}, "A name is set once.", "A name is set once.")},
	}
	attrs["stable_name_auth"] = schema.StringAttribute{
		Optional:    true,
		Description: "How a request to the stable name is checked: `bearer_token` (the name's own token, `stable_name_token`) or `api_key` (a Phron API Key whose Role may act on the Workspace). Changed in place.",
		Validators:  []validator.String{stringvalidator.OneOf("bearer_token", "api_key")},
	}
	attrs["stable_name_url"] = schema.StringAttribute{Computed: true, Description: "The stable name's address."}
	attrs["stable_name_token"] = schema.StringAttribute{
		Computed:    true,
		Sensitive:   true,
		Description: "The token of a `bearer_token` stable name. Null with `api_key`, and after an import.",
	}
}

func egressActionWord(a phronv1.EgressAction) string {
	if a == phronv1.EgressAction_EGRESS_ACTION_DENY {
		return "deny"
	}
	return "allow"
}

// egressPolicy is the policy the model names, or nil when it names none.
func egressPolicy(ctx context.Context, m *sandboxModel, diags *diag.Diagnostics) *phronv1.SandboxEgressPolicy {
	if m.EgressDefault.IsNull() || m.EgressDefault.IsUnknown() {
		return nil
	}
	policy := &phronv1.SandboxEgressPolicy{DefaultAction: egressActionProto(m.EgressDefault.ValueString())}
	var rules []egressRuleModel
	if !m.EgressRules.IsNull() && !m.EgressRules.IsUnknown() {
		diags.Append(m.EgressRules.ElementsAs(ctx, &rules, false)...)
	}
	for _, r := range rules {
		rule := &phronv1.EgressRule{Action: egressActionProto(r.Action.ValueString())}
		switch {
		case !r.Domain.IsNull():
			rule.Destination = &phronv1.EgressRule_Domain{Domain: r.Domain.ValueString()}
		case !r.CIDR.IsNull():
			rule.Destination = &phronv1.EgressRule_Cidr{Cidr: r.CIDR.ValueString()}
		}
		if !r.PortFrom.IsNull() {
			from, to := int32(r.PortFrom.ValueInt64()), int32(r.PortTo.ValueInt64())
			rule.PortFrom, rule.PortTo = &from, &to
		}
		policy.Rules = append(policy.Rules, rule)
	}
	return policy
}

// applyNetwork copies the policy and the name the API reports into the model, only for what the model manages.
func applyNetwork(m *sandboxModel, sb *phronv1.Sandbox) {
	if !m.EgressDefault.IsNull() {
		policy := sb.GetEgressPolicy()
		m.EgressDefault = types.StringValue(egressActionWord(policy.GetDefaultAction()))
		m.EgressRules = types.ListNull(egressRuleType)
		if len(policy.GetRules()) > 0 {
			values := make([]attr.Value, 0, len(policy.GetRules()))
			for _, r := range policy.GetRules() {
				domain, cidr := types.StringNull(), types.StringNull()
				switch d := r.GetDestination().(type) {
				case *phronv1.EgressRule_Domain:
					domain = types.StringValue(d.Domain)
				case *phronv1.EgressRule_Cidr:
					cidr = types.StringValue(d.Cidr)
				}
				from, to := types.Int64Null(), types.Int64Null()
				if r.PortFrom != nil {
					from = types.Int64Value(int64(r.GetPortFrom()))
				}
				if r.PortTo != nil {
					to = types.Int64Value(int64(r.GetPortTo()))
				}
				values = append(values, types.ObjectValueMust(egressRuleType.AttrTypes, map[string]attr.Value{
					"action": types.StringValue(egressActionWord(r.GetAction())), "domain": domain, "cidr": cidr, "port_from": from, "port_to": to,
				}))
			}
			m.EgressRules = types.ListValueMust(egressRuleType, values)
		}
	}
	if m.StableName.IsNull() {
		m.StableNameURL = types.StringNull()
		m.StableNameToken = types.StringNull()
		return
	}
	name := sb.GetStableName()
	if name == nil {
		// Not set yet (a create or an update that failed before the call): null, so the next plan sets it.
		m.StableName, m.StableNameAuth = types.StringNull(), types.StringNull()
		m.StableNameURL, m.StableNameToken = types.StringNull(), types.StringNull()
		return
	}
	m.StableName = types.StringValue(name.GetName())
	m.StableNameAuth = types.StringValue(enumWord("STABLE_NAME_AUTH_", name.GetAuth().String()))
	m.StableNameURL = types.StringValue(name.GetUrl())
	if m.StableNameToken.IsUnknown() || m.StableNameAuth.ValueString() == "api_key" {
		m.StableNameToken = types.StringNull()
	}
}

// setStableName sets the model's name and auth on the Sandbox and records the token the answer carries.
func (r *sandboxResource) setStableName(ctx context.Context, id string, m *sandboxModel) error {
	auth := phronv1.StableNameAuth_STABLE_NAME_AUTH_BEARER_TOKEN
	if m.StableNameAuth.ValueString() == "api_key" {
		auth = phronv1.StableNameAuth_STABLE_NAME_AUTH_API_KEY
	}
	res, err := r.clients.Sandbox.SetSandboxStableName(ctx, connect.NewRequest(&phronv1.SetSandboxStableNameRequest{
		SandboxId: id, Name: m.StableName.ValueString(), Auth: auth,
	}))
	if err != nil {
		return err
	}
	m.StableNameToken = types.StringNull()
	if token := res.Msg.GetStableNameToken(); token != "" {
		m.StableNameToken = types.StringValue(token)
	}
	return nil
}

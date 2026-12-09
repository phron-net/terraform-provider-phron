package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                   = (*loadBalancerResource)(nil)
	_ resource.ResourceWithConfigure      = (*loadBalancerResource)(nil)
	_ resource.ResourceWithImportState    = (*loadBalancerResource)(nil)
	_ resource.ResourceWithValidateConfig = (*loadBalancerResource)(nil)
)

// loadBalancerTimeout bounds the wait for a load balancer to be set up or to reach a new configuration.
var loadBalancerTimeout = 15 * time.Minute

// What each load balancer type allows, from the API's description of LoadBalancerType.
var (
	loadBalancerMaxListeners = map[string]int{"lb11": 5, "lb21": 15, "lb31": 30}
	loadBalancerMaxTargets   = map[string]int{"lb11": 25, "lb21": 75, "lb31": 150}
)

const (
	lbTypePrefix      = "LOAD_BALANCER_TYPE_"
	lbAlgorithmPrefix = "LOAD_BALANCER_ALGORITHM_"
	lbProxyPrefix     = "LOAD_BALANCER_PROXY_PROTOCOL_"
	lbHealthPrefix    = "LOAD_BALANCER_HEALTH_CHECK_PROTOCOL_"
	lbStatePrefix     = "LOAD_BALANCER_STATE_"
)

// NewLoadBalancerResource returns the phron_load_balancer resource.
func NewLoadBalancerResource() resource.Resource { return &loadBalancerResource{} }

type loadBalancerResource struct {
	clients *Clients
}

type loadBalancerModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	WorkspaceID     types.String `tfsdk:"workspace_id"`
	Location        types.String `tfsdk:"location"`
	Type            types.String `tfsdk:"type"`
	Algorithm       types.String `tfsdk:"algorithm"`
	Listeners       types.Set    `tfsdk:"listener"`
	TargetServerIDs types.Set    `tfsdk:"target_server_ids"`
	IPv6Address     types.String `tfsdk:"ipv6_address"`
	State           types.String `tfsdk:"state"`
	CreatedAt       types.String `tfsdk:"created_at"`
}

type lbListenerModel struct {
	Port          types.Int64  `tfsdk:"port"`
	TargetPort    types.Int64  `tfsdk:"target_port"`
	ProxyProtocol types.String `tfsdk:"proxy_protocol"`
	HealthCheck   types.Object `tfsdk:"health_check"`
}

type lbHealthCheckModel struct {
	Protocol types.String `tfsdk:"protocol"`
	HTTPPath types.String `tfsdk:"http_path"`
}

var lbHealthCheckAttrTypes = map[string]attr.Type{
	"protocol":  types.StringType,
	"http_path": types.StringType,
}

var lbListenerAttrTypes = map[string]attr.Type{
	"port":           types.Int64Type,
	"target_port":    types.Int64Type,
	"proxy_protocol": types.StringType,
	"health_check":   types.ObjectType{AttrTypes: lbHealthCheckAttrTypes},
}

var lbListenerObjectType = types.ObjectType{AttrTypes: lbListenerAttrTypes}

// visibleASCIIPath accepts the path of an HTTP health check: it starts with "/" and has at most 255 characters of
// visible ASCII.
type visibleASCIIPath struct{}

func (visibleASCIIPath) Description(context.Context) string {
	return `starting with "/", at most 255 characters of visible ASCII`
}

func (v visibleASCIIPath) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (visibleASCIIPath) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	ok := strings.HasPrefix(s, "/") && len(s) <= 255
	for i := 0; ok && i < len(s); i++ {
		ok = s[i] >= 0x21 && s[i] <= 0x7e
	}
	if !ok {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid health check path",
			fmt.Sprintf("http_path is %q. It must start with \"/\" and have at most 255 characters of visible ASCII (no spaces).", s))
	}
}

func (r *loadBalancerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer"
}

func (r *loadBalancerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A Phron Load Balancer: a TCP load balancer with one public IPv6 address of its own for as long as it exists, " +
			"that spreads connections over Servers of its Workspace and Location. It is billed by the hour it exists, by type, and outbound traffic above the monthly allowance is billed too. " +
			"Creating it waits until it is active. The address never changes; destroying the load balancer gives it up and leaves the target Servers as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The load balancer id.",
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "The name, 1 to 63 characters. Changing it updates the load balancer in place.",
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 63)},
			},
			"workspace_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The Workspace it belongs to, for good. Leave it out for the Organization's default Workspace (an empty value is refused). Changing it replaces the load balancer.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"location": schema.StringAttribute{
				Required:      true,
				Description:   "The Location id it is in, for good (see `data.phron_locations`). Only Servers of that Location can be targets. Changing it replaces the load balancer.",
				PlanModifiers: replace,
			},
			"type": schema.StringAttribute{
				Required: true,
				Description: "The size: `lb11` (5 listeners, 25 targets, 10,000 connections), `lb21` (15 listeners, 75 targets, 20,000 connections) or `lb31` (30 listeners, 150 targets, 40,000 connections). " +
					"Changing it updates the load balancer in place; the new type must hold the current listeners and targets.",
				Validators: []validator.String{stringvalidator.OneOf("lb11", "lb21", "lb31")},
			},
			"algorithm": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString("round_robin"),
				Description: "How a new connection picks its target: `round_robin` (default; each target in turn), `least_connections` (the target with the fewest open connections) " +
					"or `source_hash` (the same client address reaches the same target while the set of healthy targets stays the same).",
				Validators: []validator.String{stringvalidator.OneOf("round_robin", "least_connections", "source_hash")},
			},
			"target_server_ids": schema.SetAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
				Description: "The Servers (`phron_server.id`) that get the connections: Servers of the same Workspace and Location. A Server that is deleted leaves the set (the next plan shows the difference). " +
					"A change replaces the whole list of targets. The load balancer holds 25 (`lb11`), 75 (`lb21`) or 150 (`lb31`) targets.",
			},
			"ipv6_address": schema.StringAttribute{
				Computed:      true,
				Description:   "The public IPv6 address of the load balancer, fixed for its life.",
				PlanModifiers: keep,
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"provisioning\" (being set up, accepts no connections yet) or \"active\".",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When it was created (RFC 3339, UTC).",
				PlanModifiers: keep,
			},
		},
		Blocks: map[string]schema.Block{
			"listener": schema.SetNestedBlock{
				Description: "A TCP port the load balancer accepts connections on, and the port on the targets it sends them to. 1 to 5 (`lb11`), 15 (`lb21`) or 30 (`lb31`) listeners; `port` is unique within the load balancer. " +
					"A change replaces the whole list of listeners.",
				Validators: []validator.Set{setvalidator.SizeBetween(1, 30)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"port": schema.Int64Attribute{
							Required:    true,
							Description: "The port on the load balancer's address, 1 to 65535.",
							Validators:  []validator.Int64{int64validator.Between(1, 65535)},
						},
						"target_port": schema.Int64Attribute{
							Required:    true,
							Description: "The port on the targets, 1 to 65535.",
							Validators:  []validator.Int64{int64validator.Between(1, 65535)},
						},
						"proxy_protocol": schema.StringAttribute{
							Optional: true,
							Description: "Tells the target the client's address with the PROXY protocol: `v1` or `v2`. The target's software must expect it. Leave it out to send no PROXY header (the default); " +
								"`none` is not accepted, because the API's answer for it is the same as leaving it out.",
							Validators: []validator.String{stringvalidator.OneOf("v1", "v2")},
						},
						"health_check": schema.SingleNestedAttribute{
							Optional:    true,
							Description: "How the load balancer decides that a target can take this listener's connections. Leave it out for a TCP connect check to the target port.",
							Attributes: map[string]schema.Attribute{
								"protocol": schema.StringAttribute{
									Required:    true,
									Description: "`http`: an HTTP GET of `http_path` on the target port must answer with a 2xx or 3xx status. To check with a TCP connection instead, leave the `health_check` block out.",
									Validators:  []validator.String{stringvalidator.OneOf("http")},
								},
								"http_path": schema.StringAttribute{
									Optional:    true,
									Description: "The path of an HTTP check, starting with \"/\", at most 255 characters of visible ASCII. Required for `http` and left out for `tcp`.",
									Validators:  []validator.String{visibleASCIIPath{}},
								},
							},
						},
					},
				},
			},
		},
	}
}

func (r *loadBalancerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

// ValidateConfig checks the rules that span listeners: unique ports, the health check's path against its protocol, and
// what the type allows.
func (r *loadBalancerResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m loadBalancerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.Listeners.IsNull() && !m.Listeners.IsUnknown() {
		var ls []lbListenerModel
		if d := m.Listeners.ElementsAs(ctx, &ls, false); d.HasError() {
			resp.Diagnostics.Append(d...)
			return
		}
		seen := map[int64]bool{}
		for _, l := range ls {
			if !l.Port.IsNull() && !l.Port.IsUnknown() {
				if seen[l.Port.ValueInt64()] {
					resp.Diagnostics.AddAttributeError(path.Root("listener"), "Duplicate listener port",
						fmt.Sprintf("Port %d is used by more than one listener. A port is unique within one load balancer.", l.Port.ValueInt64()))
				}
				seen[l.Port.ValueInt64()] = true
			}
			if l.HealthCheck.IsNull() || l.HealthCheck.IsUnknown() {
				continue
			}
			var hc lbHealthCheckModel
			if d := l.HealthCheck.As(ctx, &hc, basetypes.ObjectAsOptions{}); d.HasError() {
				resp.Diagnostics.Append(d...)
				return
			}
			if hc.Protocol.IsUnknown() || hc.HTTPPath.IsUnknown() {
				continue
			}
			switch {
			case hc.Protocol.ValueString() == "http" && hc.HTTPPath.IsNull():
				resp.Diagnostics.AddAttributeError(path.Root("listener"), "Missing health check path",
					fmt.Sprintf("The health check of port %d is http, which needs http_path.", l.Port.ValueInt64()))
			case hc.Protocol.ValueString() == "tcp" && !hc.HTTPPath.IsNull():
				resp.Diagnostics.AddAttributeError(path.Root("listener"), "Unexpected health check path",
					fmt.Sprintf("The health check of port %d is tcp, which takes no http_path.", l.Port.ValueInt64()))
			}
		}
		if !m.Type.IsNull() && !m.Type.IsUnknown() {
			if max, ok := loadBalancerMaxListeners[m.Type.ValueString()]; ok && len(ls) > max {
				resp.Diagnostics.AddAttributeError(path.Root("listener"), "Too many listeners",
					fmt.Sprintf("Type %s holds at most %d listeners; the configuration has %d.", m.Type.ValueString(), max, len(ls)))
			}
		}
	}
	if !m.TargetServerIDs.IsNull() && !m.TargetServerIDs.IsUnknown() && !m.Type.IsNull() && !m.Type.IsUnknown() {
		if max, ok := loadBalancerMaxTargets[m.Type.ValueString()]; ok && len(m.TargetServerIDs.Elements()) > max {
			resp.Diagnostics.AddAttributeError(path.Root("target_server_ids"), "Too many targets",
				fmt.Sprintf("Type %s holds at most %d targets; the configuration has %d.", m.Type.ValueString(), max, len(m.TargetServerIDs.Elements())))
		}
	}
}

// lbEnum turns a word such as "lb11" into its enum number: LOAD_BALANCER_TYPE_LB11 is 1. An unknown word is 0, the
// UNSPECIFIED value of every load balancer enum.
func lbEnum(prefix, word string, values map[string]int32) int32 {
	return values[prefix+strings.ToUpper(word)]
}

// buildListeners turns the listener blocks into the API's listeners.
func buildListeners(ctx context.Context, set types.Set) ([]*phronv1.LoadBalancerListener, error) {
	var ls []lbListenerModel
	if d := set.ElementsAs(ctx, &ls, false); d.HasError() {
		return nil, fmt.Errorf("reading listeners: %s", d.Errors()[0].Detail())
	}
	out := make([]*phronv1.LoadBalancerListener, 0, len(ls))
	for _, l := range ls {
		pb := &phronv1.LoadBalancerListener{
			Port:       uint32(l.Port.ValueInt64()),
			TargetPort: uint32(l.TargetPort.ValueInt64()),
		}
		if !l.ProxyProtocol.IsNull() && !l.ProxyProtocol.IsUnknown() {
			pb.ProxyProtocol = phronv1.LoadBalancerProxyProtocol(lbEnum(lbProxyPrefix, l.ProxyProtocol.ValueString(), phronv1.LoadBalancerProxyProtocol_value))
		}
		if !l.HealthCheck.IsNull() && !l.HealthCheck.IsUnknown() {
			var hc lbHealthCheckModel
			if d := l.HealthCheck.As(ctx, &hc, basetypes.ObjectAsOptions{}); d.HasError() {
				return nil, fmt.Errorf("reading health check: %s", d.Errors()[0].Detail())
			}
			pb.HealthCheck = &phronv1.LoadBalancerHealthCheck{
				Protocol: phronv1.LoadBalancerHealthCheckProtocol(lbEnum(lbHealthPrefix, hc.Protocol.ValueString(), phronv1.LoadBalancerHealthCheckProtocol_value)),
				HttpPath: hc.HTTPPath.ValueString(),
			}
		}
		out = append(out, pb)
	}
	return out, nil
}

// listenerValues turns the API's listeners into attribute values. For the resource (explicit false) a listener without
// a PROXY header and a TCP connect check are left unset, as the configuration leaves them; for the data source (explicit
// true) they are shown as "none" and "tcp".
func listenerValues(ls []*phronv1.LoadBalancerListener, explicit bool) []attr.Value {
	out := make([]attr.Value, 0, len(ls))
	for _, l := range ls {
		proxy := types.StringNull()
		switch l.GetProxyProtocol() {
		case phronv1.LoadBalancerProxyProtocol_LOAD_BALANCER_PROXY_PROTOCOL_V1, phronv1.LoadBalancerProxyProtocol_LOAD_BALANCER_PROXY_PROTOCOL_V2:
			proxy = types.StringValue(enumWord(lbProxyPrefix, l.GetProxyProtocol().String()))
		default:
			if explicit {
				proxy = types.StringValue("none")
			}
		}
		hc := types.ObjectNull(lbHealthCheckAttrTypes)
		// The API echoes a TCP connect check on a listener that has none: for the resource that is the same as leaving the block out,
		// so only an HTTP check is set there (the data source shows the TCP check as "tcp").
		if h := l.GetHealthCheck(); explicit || h.GetProtocol() == phronv1.LoadBalancerHealthCheckProtocol_LOAD_BALANCER_HEALTH_CHECK_PROTOCOL_HTTP {
			word, hcPath := "tcp", types.StringNull()
			if h.GetProtocol() == phronv1.LoadBalancerHealthCheckProtocol_LOAD_BALANCER_HEALTH_CHECK_PROTOCOL_HTTP {
				word = "http"
			}
			if p := h.GetHttpPath(); p != "" {
				hcPath = types.StringValue(p)
			}
			hc = types.ObjectValueMust(lbHealthCheckAttrTypes, map[string]attr.Value{
				"protocol":  types.StringValue(word),
				"http_path": hcPath,
			})
		}
		out = append(out, types.ObjectValueMust(lbListenerAttrTypes, map[string]attr.Value{
			"port":           types.Int64Value(int64(l.GetPort())),
			"target_port":    types.Int64Value(int64(l.GetTargetPort())),
			"proxy_protocol": proxy,
			"health_check":   hc,
		}))
	}
	return out
}

// targetIDs is the Server ids of the load balancer's targets, as a set.
func targetIDs(lb *phronv1.LoadBalancer) types.Set {
	ids := make([]string, 0, len(lb.GetTargets()))
	for _, t := range lb.GetTargets() {
		ids = append(ids, t.GetServerId())
	}
	return stringsToSet(ids)
}

// applyLoadBalancer copies what the API reports into the model. Health results are not kept in the state.
func applyLoadBalancer(m *loadBalancerModel, lb *phronv1.LoadBalancer) {
	m.ID = types.StringValue(lb.GetId())
	m.Name = types.StringValue(lb.GetName())
	m.WorkspaceID = types.StringValue(lb.GetWorkspaceId())
	m.Location = types.StringValue(lb.GetLocation())
	m.Type = types.StringValue(enumWord(lbTypePrefix, lb.GetType().String()))
	m.Algorithm = types.StringValue(enumWord(lbAlgorithmPrefix, lb.GetAlgorithm().String()))
	m.Listeners = types.SetValueMust(lbListenerObjectType, listenerValues(lb.GetListeners(), false))
	m.TargetServerIDs = targetIDs(lb)
	m.IPv6Address = types.StringValue(lb.GetIpv6Address())
	m.State = types.StringValue(enumWord(lbStatePrefix, lb.GetState().String()))
	m.CreatedAt = types.StringValue(rfc3339(lb.GetCreatedAt()))
}

// getLoadBalancer reads one load balancer.
func getLoadBalancer(ctx context.Context, c *Clients, id string) (*phronv1.LoadBalancer, error) {
	res, err := c.LoadBalancer.GetLoadBalancer(ctx, connect.NewRequest(&phronv1.GetLoadBalancerRequest{LoadBalancerId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetLoadBalancer(), nil
}

// waitLoadBalancerActive polls the load balancer until it is active. It returns the last answer, which the caller
// records even when the wait fails.
func (r *loadBalancerResource) waitLoadBalancerActive(ctx context.Context, id string) (*phronv1.LoadBalancer, error) {
	var last *phronv1.LoadBalancer
	err := pollUntil(ctx, "the load balancer to be active", loadBalancerTimeout, func(ctx context.Context) (bool, error) {
		lb, err := getLoadBalancer(ctx, r.clients, id)
		if err != nil {
			return false, err
		}
		last = lb
		return lb.GetState() == phronv1.LoadBalancerState_LOAD_BALANCER_STATE_ACTIVE, nil
	})
	return last, err
}

// doCreate makes the load balancer and waits until it is active. The id is in the model from the moment the API
// answers, so a failed wait leaves the load balancer tainted rather than orphaned.
func (r *loadBalancerResource) doCreate(ctx context.Context, m *loadBalancerModel) error {
	listeners, err := buildListeners(ctx, m.Listeners)
	if err != nil {
		return err
	}
	targets, err := setToStrings(ctx, m.TargetServerIDs)
	if err != nil {
		return err
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	req := &phronv1.CreateLoadBalancerRequest{
		RequestId:       requestID,
		Name:            m.Name.ValueString(),
		WorkspaceId:     m.WorkspaceID.ValueString(),
		Location:        m.Location.ValueString(),
		Type:            phronv1.LoadBalancerType(lbEnum(lbTypePrefix, m.Type.ValueString(), phronv1.LoadBalancerType_value)),
		Algorithm:       phronv1.LoadBalancerAlgorithm(lbEnum(lbAlgorithmPrefix, m.Algorithm.ValueString(), phronv1.LoadBalancerAlgorithm_value)),
		Listeners:       listeners,
		TargetServerIds: targets,
	}
	var created *phronv1.LoadBalancer
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.LoadBalancer.CreateLoadBalancer(ctx, connect.NewRequest(req))
		if err != nil {
			return err
		}
		created = res.Msg.GetLoadBalancer()
		return nil
	})
	if err != nil {
		return err
	}
	applyLoadBalancer(m, created)
	last, err := r.waitLoadBalancerActive(ctx, created.GetId())
	if last != nil {
		applyLoadBalancer(m, last)
	}
	return err
}

func (r *loadBalancerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m loadBalancerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doCreate(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Creating the load balancer failed", err)
	}
	// Nothing was created when the id is still unknown: there is no state to keep.
	if m.ID.IsUnknown() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *loadBalancerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lb, err := getLoadBalancer(ctx, r.clients, m.ID.ValueString())
	if isNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the load balancer failed", err)
		return
	}
	applyLoadBalancer(&m, lb)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// doUpdate sends only what changed: the listeners and the targets are whole lists, sent when their set differs.
func (r *loadBalancerResource) doUpdate(ctx context.Context, plan, prior *loadBalancerModel) error {
	req := &phronv1.UpdateLoadBalancerRequest{LoadBalancerId: prior.ID.ValueString()}
	changed := false
	if !plan.Name.Equal(prior.Name) {
		req.Name = plan.Name.ValueString()
		changed = true
	}
	if !plan.Type.Equal(prior.Type) {
		req.Type = phronv1.LoadBalancerType(lbEnum(lbTypePrefix, plan.Type.ValueString(), phronv1.LoadBalancerType_value))
		changed = true
	}
	if !plan.Algorithm.Equal(prior.Algorithm) {
		req.Algorithm = phronv1.LoadBalancerAlgorithm(lbEnum(lbAlgorithmPrefix, plan.Algorithm.ValueString(), phronv1.LoadBalancerAlgorithm_value))
		changed = true
	}
	if !plan.Listeners.Equal(prior.Listeners) {
		listeners, err := buildListeners(ctx, plan.Listeners)
		if err != nil {
			return err
		}
		req.Listeners = &phronv1.LoadBalancerListenerList{Listeners: listeners}
		changed = true
	}
	if !plan.TargetServerIDs.Equal(prior.TargetServerIDs) {
		targets, err := setToStrings(ctx, plan.TargetServerIDs)
		if err != nil {
			return err
		}
		req.Targets = &phronv1.LoadBalancerTargetList{ServerIds: targets}
		changed = true
	}
	plan.ID = prior.ID
	if !changed {
		// Nothing the API holds changed: keep what it reported.
		plan.WorkspaceID, plan.IPv6Address, plan.State, plan.CreatedAt = prior.WorkspaceID, prior.IPv6Address, prior.State, prior.CreatedAt
		return nil
	}
	err := retryUnavailable(ctx, func() error {
		_, err := r.clients.LoadBalancer.UpdateLoadBalancer(ctx, connect.NewRequest(req))
		return err
	})
	if err != nil {
		return err
	}
	// The load balancer reaches the new configuration later: wait until it is active, then record what it holds.
	last, err := r.waitLoadBalancerActive(ctx, prior.ID.ValueString())
	if last != nil {
		applyLoadBalancer(plan, last)
	}
	return err
}

func (r *loadBalancerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior loadBalancerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doUpdate(ctx, &plan, &prior); err != nil {
		addErr(&resp.Diagnostics, "Updating the load balancer failed", err)
		// The next refresh reads what the load balancer really is; keep the prior state until then.
		resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := retryUnavailable(ctx, func() error {
		_, err := r.clients.LoadBalancer.DeleteLoadBalancer(ctx, connect.NewRequest(&phronv1.DeleteLoadBalancerRequest{LoadBalancerId: m.ID.ValueString()}))
		return err
	})
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Deleting the load balancer failed", err)
	}
}

// ImportState imports a load balancer by its id: `terraform import phron_load_balancer.x <load balancer id>`.
func (r *loadBalancerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

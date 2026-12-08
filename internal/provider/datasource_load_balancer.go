package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*loadBalancerDataSource)(nil)

// NewLoadBalancerDataSource returns the phron_load_balancer data source.
func NewLoadBalancerDataSource() datasource.DataSource { return &loadBalancerDataSource{} }

type loadBalancerDataSource struct{ clients *Clients }

type loadBalancerDataModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	WorkspaceID     types.String `tfsdk:"workspace_id"`
	Location        types.String `tfsdk:"location"`
	Type            types.String `tfsdk:"type"`
	Algorithm       types.String `tfsdk:"algorithm"`
	Listeners       types.List   `tfsdk:"listeners"`
	TargetServerIDs types.Set    `tfsdk:"target_server_ids"`
	IPv6Address     types.String `tfsdk:"ipv6_address"`
	State           types.String `tfsdk:"state"`
	CreatedAt       types.String `tfsdk:"created_at"`
}

func (d *loadBalancerDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer"
}

func (d *loadBalancerDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Phron Load Balancer read by its id: its address, state, listeners and target Servers.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Required: true, Description: "The load balancer id."},
			"name":         schema.StringAttribute{Computed: true, Description: "The name."},
			"workspace_id": schema.StringAttribute{Computed: true, Description: "The Workspace it belongs to."},
			"location":     schema.StringAttribute{Computed: true, Description: "The Location id it is in."},
			"type":         schema.StringAttribute{Computed: true, Description: "The size: `lb11`, `lb21` or `lb31`."},
			"algorithm":    schema.StringAttribute{Computed: true, Description: "`round_robin`, `least_connections` or `source_hash`."},
			"listeners": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The listeners, ordered by port.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"port":           schema.Int64Attribute{Computed: true, Description: "The port on the load balancer's address."},
					"target_port":    schema.Int64Attribute{Computed: true, Description: "The port on the targets."},
					"proxy_protocol": schema.StringAttribute{Computed: true, Description: "`none`, `v1` or `v2`."},
					"health_check": schema.SingleNestedAttribute{
						Computed:    true,
						Description: "How a target is checked for this listener.",
						Attributes: map[string]schema.Attribute{
							"protocol":  schema.StringAttribute{Computed: true, Description: "`tcp` or `http`."},
							"http_path": schema.StringAttribute{Computed: true, Description: "The path of an HTTP check; null for `tcp`."},
						},
					},
				}},
			},
			"target_server_ids": schema.SetAttribute{Computed: true, ElementType: types.StringType, Description: "The Servers that get the connections."},
			"ipv6_address":      schema.StringAttribute{Computed: true, Description: "The public IPv6 address, fixed for the life of the load balancer."},
			"state":             schema.StringAttribute{Computed: true, Description: "\"provisioning\" or \"active\"."},
			"created_at":        schema.StringAttribute{Computed: true, Description: "When it was created (RFC 3339, UTC)."},
		},
	}
}

func (d *loadBalancerDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *loadBalancerDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m loadBalancerDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var lb *phronv1.LoadBalancer
	err := retryUnavailable(ctx, func() error {
		var err error
		lb, err = getLoadBalancer(ctx, d.clients, m.ID.ValueString())
		return err
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the load balancer failed", err)
		return
	}
	m.ID = types.StringValue(lb.GetId())
	m.Name = types.StringValue(lb.GetName())
	m.WorkspaceID = types.StringValue(lb.GetWorkspaceId())
	m.Location = types.StringValue(lb.GetLocation())
	m.Type = types.StringValue(enumWord(lbTypePrefix, lb.GetType().String()))
	m.Algorithm = types.StringValue(enumWord(lbAlgorithmPrefix, lb.GetAlgorithm().String()))
	m.Listeners = types.ListValueMust(lbListenerObjectType, listenerValues(lb.GetListeners(), true))
	m.TargetServerIDs = targetIDs(lb)
	m.IPv6Address = types.StringValue(lb.GetIpv6Address())
	m.State = types.StringValue(enumWord(lbStatePrefix, lb.GetState().String()))
	m.CreatedAt = types.StringValue(rfc3339(lb.GetCreatedAt()))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Package provider implements the Phron Terraform provider.
package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

const (
	defaultEndpoint = "https://api.phron.net"
	defaultTokenURL = "https://api.phron.net/oauth/token"
)

// Clients holds the typed API clients every resource and data source uses.
type Clients struct {
	Server       phronv1connect.ServerServiceClient
	Storage      phronv1connect.StorageServiceClient
	FileSystem   phronv1connect.FileSystemServiceClient
	LoadBalancer phronv1connect.LoadBalancerServiceClient
	Workspace    phronv1connect.WorkspaceServiceClient
	Sandbox      phronv1connect.SandboxServiceClient
}

// NewClients builds the clients over httpClient. The API is plain Connect
// (JSON over HTTP POST), as the console's API clients page shows with curl.
// Every read-only call is retried while the API answers Unavailable (retryReads).
func NewClients(httpClient connect.HTTPClient, endpoint string) *Clients {
	endpoint = strings.TrimRight(endpoint, "/")
	opts := []connect.ClientOption{connect.WithProtoJSON(), connect.WithInterceptors(retryReads())}
	return &Clients{
		Server:       phronv1connect.NewServerServiceClient(httpClient, endpoint, opts...),
		Storage:      phronv1connect.NewStorageServiceClient(httpClient, endpoint, opts...),
		FileSystem:   phronv1connect.NewFileSystemServiceClient(httpClient, endpoint, opts...),
		LoadBalancer: phronv1connect.NewLoadBalancerServiceClient(httpClient, endpoint, opts...),
		Workspace:    phronv1connect.NewWorkspaceServiceClient(httpClient, endpoint, opts...),
		Sandbox:      phronv1connect.NewSandboxServiceClient(httpClient, endpoint, opts...),
	}
}

// readOnly reports whether a procedure ("/zonhoren.phron.v1.ServerService/GetServer") only reads: its method is a Get,
// List or Quote. The API's protos carry no idempotency level, so the method name is the rule.
func readOnly(procedure string) bool {
	method := procedure[strings.LastIndex(procedure, "/")+1:]
	return strings.HasPrefix(method, "Get") || strings.HasPrefix(method, "List") || strings.HasPrefix(method, "Quote")
}

// retryReads runs a read-only call again while it fails with Unavailable (a gateway 429 or a dropped connection),
// as retryUnavailable does. A call that changes something is sent once; the ones that are safe to repeat (a create with
// a request id) retry at their call site.
func retryReads() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if !readOnly(req.Spec().Procedure) {
				return next(ctx, req)
			}
			var res connect.AnyResponse
			err := retryUnavailable(ctx, func() error {
				var err error
				res, err = next(ctx, req)
				return err
			})
			return res, err
		}
	}
}

// configureResource gives a resource the provider's clients in its Configure method.
func configureResource(req resource.ConfigureRequest, resp *resource.ConfigureResponse, dst **Clients) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	*dst = c
}

var _ provider.Provider = (*phronProvider)(nil)

type phronProvider struct {
	version string
	// clients, when set, are used instead of signing in: the unit tests give the provider clients of an in-process
	// fake API, so Terraform plans and applies against it. Unset, Configure signs in with the configured API client.
	clients *Clients
}

// New returns the provider constructor for providerserver.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &phronProvider{version: version} }
}

type providerModel struct {
	ClientID     types.String `tfsdk:"client_id"`
	ClientSecret types.String `tfsdk:"client_secret"`
	Endpoint     types.String `tfsdk:"endpoint"`
	TokenURL     types.String `tfsdk:"token_url"`
}

func (p *phronProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "phron"
	resp.Version = p.version
}

func (p *phronProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage Phron Servers and Object Storage through the Phron API, signed in as an API client (an OAuth client-credentials machine user of your Organization or individual account).",
		Attributes: map[string]schema.Attribute{
			"client_id": schema.StringAttribute{
				Optional:    true,
				Description: "The API client's client ID (shown once on the console's API clients page). Defaults to the PHRON_CLIENT_ID environment variable.",
			},
			"client_secret": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "The API client's client secret. Defaults to the PHRON_CLIENT_SECRET environment variable.",
			},
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "The API base URL. Defaults to the PHRON_ENDPOINT environment variable, then " + defaultEndpoint + ".",
			},
			"token_url": schema.StringAttribute{
				Optional:    true,
				Description: "The OAuth token endpoint. Defaults to the PHRON_TOKEN_URL environment variable, then " + defaultTokenURL + ".",
			},
		},
	}
}

// pick returns the configured value, else the environment variable, else the
// fallback. An unknown configured value is reported through ok=false.
func pick(v types.String, env, fallback string) (value string, ok bool) {
	if v.IsUnknown() {
		return "", false
	}
	if !v.IsNull() && v.ValueString() != "" {
		return v.ValueString(), true
	}
	if e := os.Getenv(env); e != "" {
		return e, true
	}
	return fallback, true
}

func (p *phronProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	if p.clients != nil {
		resp.DataSourceData = p.clients
		resp.ResourceData = p.clients
		return
	}
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clientID, ok1 := pick(cfg.ClientID, "PHRON_CLIENT_ID", "")
	clientSecret, ok2 := pick(cfg.ClientSecret, "PHRON_CLIENT_SECRET", "")
	endpoint, ok3 := pick(cfg.Endpoint, "PHRON_ENDPOINT", defaultEndpoint)
	tokenURL, ok4 := pick(cfg.TokenURL, "PHRON_TOKEN_URL", defaultTokenURL)
	if !(ok1 && ok2 && ok3 && ok4) {
		resp.Diagnostics.AddError("Unknown provider configuration",
			"A provider attribute depends on a value that is not known until apply. Set it from a variable or an environment variable.")
		return
	}
	if clientID == "" {
		resp.Diagnostics.AddError("Missing client_id", "Set client_id or the PHRON_CLIENT_ID environment variable.")
	}
	if clientSecret == "" {
		resp.Diagnostics.AddError("Missing client_secret", "Set client_secret or the PHRON_CLIENT_SECRET environment variable.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	// The token source must outlive the request context, so it gets its own.
	base := &http.Client{Timeout: 60 * time.Second}
	tokenCtx := context.WithValue(context.Background(), oauth2.HTTPClient, base)
	cc := &clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     tokenURL,
	}
	httpClient := cc.Client(tokenCtx)
	httpClient.Timeout = 120 * time.Second

	clients := NewClients(httpClient, endpoint)
	resp.DataSourceData = clients
	resp.ResourceData = clients
}

func (p *phronProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewServerResource,
		NewCustomOperatingSystemResource,
		NewPrivateNetworkResource,
		NewSSHKeyResource,
		NewIPv4AddressResource,
		NewStorageBucketResource,
		NewStorageBucketLimitResource,
		NewStorageKeyResource,
		NewStorageLocationReplicationResource,
		NewStorageReplicationRuleResource,
		NewDedicatedStorageResource,
		NewDedicatedStorageBlocksResource,
		NewFileSystemResource,
		NewFileSystemMountResource,
		NewLoadBalancerResource,
		NewServerBmcResource,
		NewServerDiskResource,
		NewWorkspaceResource,
		NewSandboxResource,
		NewSandboxTemplateResource,
	}
}

func (p *phronProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewSandboxTemplateDataSource,
		NewCustomOperatingSystemDataSource,
		NewCustomOperatingSystemsDataSource,
		NewLocationsDataSource,
		NewOperatingSystemsDataSource,
		NewServerQuoteDataSource,
		NewStorageOverviewDataSource,
		NewDedicatedStorageQuoteDataSource,
		NewDedicatedStorageAvailabilityDataSource,
		NewFileSystemQuoteDataSource,
		NewLoadBalancerDataSource,
		NewWorkspaceDataSource,
		NewWorkspaceCostsDataSource,
		NewWorkspaceCostDataSource,
	}
}

// clientsFrom extracts the provider's clients in a Configure method.
func clientsFrom(data any) (*Clients, error) {
	if data == nil {
		return nil, nil
	}
	c, ok := data.(*Clients)
	if !ok {
		return nil, fmt.Errorf("unexpected provider data type %T", data)
	}
	return c, nil
}

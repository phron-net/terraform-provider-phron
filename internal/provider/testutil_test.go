package provider

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

func init() {
	// Keep the tests fast: the waits poll in milliseconds.
	pollInterval = time.Millisecond
	retryDelay = time.Millisecond
}

// testAPI is an in-process fake of the Phron API: each service left nil is not served.
type testAPI struct {
	Server       phronv1connect.ServerServiceHandler
	Storage      phronv1connect.StorageServiceHandler
	FileSystem   phronv1connect.FileSystemServiceHandler
	LoadBalancer phronv1connect.LoadBalancerServiceHandler
	Workspace    phronv1connect.WorkspaceServiceHandler
	Sandbox      phronv1connect.SandboxServiceHandler
}

// clients serves the fake over httptest and returns clients that talk to it with the same JSON Connect protocol
// the provider uses.
func (a testAPI) clients(t *testing.T) *Clients {
	t.Helper()
	mux := http.NewServeMux()
	if a.Server != nil {
		mux.Handle(phronv1connect.NewServerServiceHandler(a.Server))
	}
	if a.Storage != nil {
		mux.Handle(phronv1connect.NewStorageServiceHandler(a.Storage))
	}
	if a.FileSystem != nil {
		mux.Handle(phronv1connect.NewFileSystemServiceHandler(a.FileSystem))
	}
	if a.LoadBalancer != nil {
		mux.Handle(phronv1connect.NewLoadBalancerServiceHandler(a.LoadBalancer))
	}
	if a.Workspace != nil {
		mux.Handle(phronv1connect.NewWorkspaceServiceHandler(a.Workspace))
	}
	if a.Sandbox != nil {
		mux.Handle(phronv1connect.NewSandboxServiceHandler(a.Sandbox))
	}
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return NewClients(ts.Client(), ts.URL)
}

// newTestClients serves a Server and a Storage fake (either may be nil).
func newTestClients(t *testing.T, srv phronv1connect.ServerServiceHandler, stg phronv1connect.StorageServiceHandler) *Clients {
	t.Helper()
	return testAPI{Server: srv, Storage: stg}.clients(t)
}

// unitTest runs Terraform plan and apply steps against the fake API: the provider is given the fake's clients
// instead of signing in. It runs without TF_ACC, so in CI, and Terraform checks every apply's result against its plan
// (the "inconsistent result after apply" check) and that the plan after each step is empty.
func unitTest(t *testing.T, api testAPI, steps ...resource.TestStep) {
	t.Helper()
	c := api.clients(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"phron": providerserver.NewProtocol6WithError(&phronProvider{version: "test", clients: c}),
		},
		Steps: steps,
	})
}

var errFake = errors.New("fake api error")

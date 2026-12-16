package provider

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

type fakeOverviewService struct {
	phronv1connect.UnimplementedStorageServiceHandler
}

func (fakeOverviewService) GetStorageOverview(_ context.Context, _ *connect.Request[phronv1.GetStorageOverviewRequest]) (*connect.Response[phronv1.GetStorageOverviewResponse], error) {
	return connect.NewResponse(&phronv1.GetStorageOverviewResponse{
		Pricing: &phronv1.StoragePricing{PricePerGbHour: "0.000010", PricePerGbMonthUsd: "0.0073", PricePerTbEgressInternet: "1.00", EgressInternetFreeGb: 0, EgressInternetFreeStoredRatio: "3", Currency: "EUR"},
	}), nil
}

func TestStorageOverviewPrices(t *testing.T) {
	ctx := context.Background()
	d := &storageOverviewDataSource{clients: newTestClients(t, nil, fakeOverviewService{})}

	var schemaResp datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &schemaResp)
	objectType, ok := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	values := map[string]tftypes.Value{}
	for name, attrType := range objectType.AttributeTypes {
		values[name] = tftypes.NewValue(attrType, nil)
	}

	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, nil)}}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, values)}}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}

	// The rate keeps every digit the API sent, trailing zeros included.
	for name, want := range map[string]string{"price_per_gb_hour": "0.000010", "price_per_gb_month_usd": "0.0073", "price_per_tb_egress_internet": "1.00", "egress_internet_free_stored_ratio": "3", "pricing_currency": "EUR"} {
		var got types.String
		if diags := resp.State.GetAttribute(ctx, path.Root(name), &got); diags.HasError() {
			t.Fatalf("%s: %v", name, diags)
		}
		if got.ValueString() != want {
			t.Fatalf("%s = %q, want %q", name, got.ValueString(), want)
		}
	}
}

func TestEgressFiguresAreNullWhenUnavailable(t *testing.T) {
	internet, phron := egressFigures(&phronv1.StorageUsage{EgressBytesThisMonth: 5, EgressPhronBytesThisMonth: 7})
	if internet.ValueInt64() != 5 || phron.ValueInt64() != 7 || internet.IsNull() || phron.IsNull() {
		t.Fatalf("readable figures: got %v and %v, want 5 and 7", internet, phron)
	}
	// A figure billing could not give is null, never a 0 that reads as "nothing sent".
	for _, u := range []*phronv1.StorageUsage{nil, {EgressBytesThisMonth: 5, EgressUnavailable: true}} {
		internet, phron = egressFigures(u)
		if !internet.IsNull() || !phron.IsNull() {
			t.Fatalf("unavailable figures for %v: got %v and %v, want null", u, internet, phron)
		}
	}
}

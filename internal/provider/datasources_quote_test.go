package provider

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// QuoteServer prices the size on the uplink asked for: 1 Gbps has no fee, and
// the 10 Gbps fee is part of the hourly price.
func (f *fakeServerService) QuoteServer(_ context.Context, req *connect.Request[phronv1.QuoteServerRequest]) (*connect.Response[phronv1.QuoteServerResponse], error) {
	price := &phronv1.ServerSizePrice{HourlyPrice: "0.0200", UplinkHourlyPrice: "0", ServerFeeHourlyPrice: "0.0052"}
	if req.Msg.GetUplink() == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		price.HourlyPrice, price.UplinkHourlyPrice = "0.0250", "0.0050"
	}
	return connect.NewResponse(&phronv1.QuoteServerResponse{
		Price:                price,
		Available:            true,
		Uplink:               req.Msg.GetUplink(),
		Uplink_10GAvailable:  true,
		OwnPrefixComingBack:  f.quoteOwnPrefixComingBack,
		OwnPrefixSwitchPrice: f.quoteOwnPrefixSwitchPrice,
	}), nil
}

// readServerQuote reads phron_server_quote for a 2 vCPU, 2 GiB, 40 GiB Server in fsn1 against the fake's answers and returns the state.
func readServerQuote(t *testing.T, f *fakeServerService) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	d := &serverQuoteDataSource{clients: newTestClients(t, f, nil)}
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
	values["vcpus"] = tftypes.NewValue(tftypes.Number, 2)
	values["memory_gib"] = tftypes.NewValue(tftypes.Number, 2)
	values["disk_gib"] = tftypes.NewValue(tftypes.Number, 40)
	values["location"] = tftypes.NewValue(tftypes.String, "fsn1")

	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, nil)}}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, values)}}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	return resp.State
}

// The quote answers the own /64 a plain purchase takes back, and the one-time switch fee (ticket 03's contract, phron-net/api v0.103.0).
func TestServerQuoteOwnPrefixPool(t *testing.T) {
	ctx := context.Background()
	f := newFakeServerService()
	f.quoteOwnPrefixComingBack = &phronv1.OwnPrefixComingBack{
		Prefix:         "2001:db8:1:2::/64",
		ComesBackUntil: timestamppb.New(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)),
	}
	f.quoteOwnPrefixSwitchPrice = "2.00"
	state := readServerQuote(t, f)

	var pool types.Object
	if diags := state.GetAttribute(ctx, path.Root("own_prefix_coming_back"), &pool); diags.HasError() {
		t.Fatalf("own_prefix_coming_back: %v", diags)
	}
	if pool.IsNull() {
		t.Fatal("own_prefix_coming_back is null; want the /64 that comes back")
	}
	prefix, ok := pool.Attributes()["prefix"].(types.String)
	if !ok || prefix.ValueString() != "2001:db8:1:2::/64" {
		t.Fatalf("own_prefix_coming_back.prefix = %v; want 2001:db8:1:2::/64", pool.Attributes()["prefix"])
	}
	until, ok := pool.Attributes()["comes_back_until"].(types.String)
	if !ok || until.ValueString() != "2026-12-31T09:00:00Z" {
		t.Fatalf("own_prefix_coming_back.comes_back_until = %v; want 2026-12-31T09:00:00Z", pool.Attributes()["comes_back_until"])
	}

	var fee types.String
	if diags := state.GetAttribute(ctx, path.Root("own_prefix_switch_price"), &fee); diags.HasError() {
		t.Fatalf("own_prefix_switch_price: %v", diags)
	}
	if fee.ValueString() != "2.00" {
		t.Fatalf("own_prefix_switch_price = %q; want 2.00", fee.ValueString())
	}
}

// An empty pool answers no /64 (a null object) and no switch price: the attributes are read, not invented.
func TestServerQuoteOwnPrefixPoolEmpty(t *testing.T) {
	ctx := context.Background()
	state := readServerQuote(t, newFakeServerService())

	var pool types.Object
	if diags := state.GetAttribute(ctx, path.Root("own_prefix_coming_back"), &pool); diags.HasError() {
		t.Fatalf("own_prefix_coming_back: %v", diags)
	}
	if !pool.IsNull() {
		t.Fatalf("own_prefix_coming_back = %v; want null for an empty pool", pool)
	}
	var fee types.String
	if diags := state.GetAttribute(ctx, path.Root("own_prefix_switch_price"), &fee); diags.HasError() {
		t.Fatalf("own_prefix_switch_price: %v", diags)
	}
	if fee.ValueString() != "" {
		t.Fatalf("own_prefix_switch_price = %q; want empty while no switch is priced", fee.ValueString())
	}
}

func TestServerQuoteUplinkAnswers(t *testing.T) {
	ctx := context.Background()
	d := &serverQuoteDataSource{clients: newTestClients(t, newFakeServerService(), nil)}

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
	values["vcpus"] = tftypes.NewValue(tftypes.Number, 2)
	values["memory_gib"] = tftypes.NewValue(tftypes.Number, 2)
	values["disk_gib"] = tftypes.NewValue(tftypes.Number, 40)
	values["uplink"] = tftypes.NewValue(tftypes.String, "10gbps")

	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, nil)}}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, values)}}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}

	var fee types.String
	if diags := resp.State.GetAttribute(ctx, path.Root("uplink_hourly_price"), &fee); diags.HasError() {
		t.Fatalf("uplink_hourly_price: %v", diags)
	}
	var available types.Bool
	if diags := resp.State.GetAttribute(ctx, path.Root("uplink_10g_available"), &available); diags.HasError() {
		t.Fatalf("uplink_10g_available: %v", diags)
	}
	if fee.ValueString() != "0.0050" || !available.ValueBool() {
		t.Fatalf("uplink_hourly_price = %q, uplink_10g_available = %v; want 0.0050 and true", fee.ValueString(), available.ValueBool())
	}

	var serverFee types.String
	if diags := resp.State.GetAttribute(ctx, path.Root("server_fee_hourly_price"), &serverFee); diags.HasError() {
		t.Fatalf("server_fee_hourly_price: %v", diags)
	}
	if serverFee.ValueString() != "0.0052" {
		t.Fatalf("server_fee_hourly_price = %q; want 0.0052", serverFee.ValueString())
	}
}

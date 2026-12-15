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
)

// QuoteServer prices the size on the uplink asked for: 1 Gbps has no fee, and
// the 10 Gbps fee is part of the hourly price.
func (f *fakeServerService) QuoteServer(_ context.Context, req *connect.Request[phronv1.QuoteServerRequest]) (*connect.Response[phronv1.QuoteServerResponse], error) {
	price := &phronv1.ServerSizePrice{HourlyPrice: "0.0200", UplinkHourlyPrice: "0", ServerFeeHourlyPrice: "0.0052"}
	if req.Msg.GetUplink() == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		price.HourlyPrice, price.UplinkHourlyPrice = "0.0250", "0.0050"
	}
	return connect.NewResponse(&phronv1.QuoteServerResponse{Price: price, Available: true, Uplink: req.Msg.GetUplink(), Uplink_10GAvailable: true}), nil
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

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// commitmentFake is a fake API that sells the offers of fakeLiteOffers at 123.45.
func commitmentFake() *fakeServerService {
	fake := newFakeServerService()
	fake.commit.offers = fakeLiteOffers()
	fake.commit.total = 12345
	return fake
}

// committedModel is the model of a new Server of the tier with a commitment of that many months.
func committedModel(tier string, months int64) *serverModel {
	m := testServerModel()
	// A set with no element type is never equal to another, which the comparison of two plans needs.
	m.PrivateNetworkIDs = types.SetNull(types.StringType)
	m.Tier = types.StringValue(tier)
	m.Commitment = types.Int64Value(months)
	if tier == "lite" {
		m.VCPUs, m.MemoryGiB, m.DiskGiB = types.Int64Value(2), types.Int64Value(16), types.Int64Value(20)
	}
	return m
}

func TestCommitmentTermHours(t *testing.T) {
	if got := commitmentTermHours(18); got != 13140 {
		t.Fatalf("18 months is %d hours, want 13140", got)
	}
	if got := commitmentTermHours(24); got != 17520 {
		t.Fatalf("24 months is %d hours, want 17520", got)
	}
}

// The offer is the one whose key starts as the tier's offers do and whose term is the months asked for.
func TestPickCommitmentOffer(t *testing.T) {
	offers := fakeLiteOffers()
	for _, c := range []struct {
		tier   phronv1.ServerTier
		months int64
		want   string // the key, or "" for no offer
	}{
		{phronv1.ServerTier_SERVER_TIER_LITE, 18, "lite-server-18m"},
		{phronv1.ServerTier_SERVER_TIER_LITE, 36, ""},
		{phronv1.ServerTier_SERVER_TIER_SHARED, 18, "server-18m"},
		{phronv1.ServerTier_SERVER_TIER_DEDICATED, 18, "server-18m"},
		{phronv1.ServerTier_SERVER_TIER_SHARED, 24, ""},
		{phronv1.ServerTier_SERVER_TIER_DEDICATED, 24, ""},
	} {
		got, err := pickCommitmentOffer(offers, c.tier, c.months)
		if c.want == "" {
			want := fmt.Sprintf("no commitment of %d months is on sale for this size yet", c.months)
			if err == nil || err.Error() != want {
				t.Fatalf("%v, %d months: got %v, %v; want the error %q", c.tier, c.months, got, err, want)
			}
			continue
		}
		if err != nil || got.GetKey() != c.want {
			t.Fatalf("%v, %d months: got %v, %v; want %s", c.tier, c.months, got, err, c.want)
		}
	}
	if _, err := pickCommitmentOffer(nil, phronv1.ServerTier_SERVER_TIER_LITE, 18); err == nil {
		t.Fatal("no offers on sale must be an error")
	}
}

// A create sends the offer, its version, the preview's total and the preview's lines as quoted, without a request id of
// its own for the commitment (the create's request id is its key), and waits until the order is COMPLETED.
func TestServerCreateWithCommitment(t *testing.T) {
	for _, c := range []struct {
		tier    string
		months  int64
		key     string
		version int32
	}{
		{"lite", 18, "lite-server-18m", 3},
		{"shared", 18, "server-18m", 2},
	} {
		t.Run(fmt.Sprintf("%s %d months", c.tier, c.months), func(t *testing.T) {
			fake := commitmentFake()
			r := &serverResource{clients: newTestClients(t, fake, nil)}
			m := committedModel(c.tier, c.months)
			if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
				t.Fatalf("create: %v", err)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			choice := fake.lastCreate.GetCommitment()
			if choice.GetOfferKey() != c.key || choice.GetOfferVersion() != c.version {
				t.Fatalf("sent offer %q version %d, want %q version %d", choice.GetOfferKey(), choice.GetOfferVersion(), c.key, c.version)
			}
			if choice.GetExpectedTotal().GetMinorUnits() != 12345 || choice.GetExpectedTotal().GetCurrency() != "EUR" {
				t.Fatalf("sent total %v, want the preview's 12345 EUR", choice.GetExpectedTotal())
			}
			if len(choice.GetLines()) != len(fakeLines(fake.lastCreate.GetSize())) || choice.GetRequestId() != "" {
				t.Fatalf("sent lines %v and request id %q: want the preview's lines and no request id", choice.GetLines(), choice.GetRequestId())
			}
			if len(fake.commit.quotes) != 2 {
				t.Fatalf("%d commitment quotes, want 2 (the offers, then the preview of the offer)", len(fake.commit.quotes))
			}
			offers, preview := fake.commit.quotes[0], fake.commit.quotes[1]
			if !offers.GetOrderedSale() || offers.GetOfferKey() != "" || offers.GetLocation() != "fsn" || int64(offers.GetSize().GetVcpus()) != m.VCPUs.ValueInt64() {
				t.Fatalf("the quote of the offers: %v", offers)
			}
			if !preview.GetOrderedSale() || preview.GetOfferKey() != c.key {
				t.Fatalf("the quote of the preview: %v", preview)
			}
			if fake.commit.reads["ord-1"] < 1 {
				t.Fatal("the create did not read its commitment order")
			}
			if m.ID.ValueString() != "srv-1" || m.State.ValueString() != "running" || m.Commitment.ValueInt64() != c.months {
				t.Fatalf("model after create: id=%q state=%q commitment=%v", m.ID.ValueString(), m.State.ValueString(), m.Commitment)
			}
		})
	}
}

// A Server with no commitment is created as before: nothing is quoted and the create carries no commitment.
func TestServerCreateWithoutCommitmentIsUnchanged(t *testing.T) {
	fake := commitmentFake()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.lastCreate.GetCommitment() != nil || len(fake.commit.quotes) != 0 || len(fake.commit.reads) != 0 {
		t.Fatalf("a Server with no commitment quoted or sent one: %v, %d quotes, %v reads", fake.lastCreate.GetCommitment(), len(fake.commit.quotes), fake.commit.reads)
	}
	if m.ID.ValueString() != "srv-1" || m.State.ValueString() != "running" || !m.Commitment.IsNull() {
		t.Fatalf("model after create: id=%q state=%q commitment=%v", m.ID.ValueString(), m.State.ValueString(), m.Commitment)
	}
}

// The API answers a Lite create without a commitment with failed_precondition.
func TestServerCreateLiteWithoutCommitmentIsRefusedByTheAPI(t *testing.T) {
	fake := commitmentFake()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	m.Commitment = types.Int64Null()
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("want failed_precondition, got %v", err)
	}
	if !m.ID.IsUnknown() || fake.creates != 0 {
		t.Fatalf("a refused create left a Server: id=%v, %d created", m.ID, fake.creates)
	}
}

// An order that is refused when the create is made (the terms changed, or the Wallet cannot pay) creates nothing, leaves
// no Server in the model, and the error carries the reason and says to apply again when the terms changed.
func TestServerCreateCommitmentRefusedAtOnce(t *testing.T) {
	fake := commitmentFake()
	fake.commit.refuseAtCreate = true
	fake.commit.reason = "The Wallet cannot pay the total."
	fake.commit.termsChanged = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil {
		t.Fatal("a refused commitment must fail the create")
	}
	for _, want := range []string{"The Wallet cannot pay the total.", "run the apply again so the new terms are quoted", "nothing was charged"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error lacks %q: %v", want, err)
		}
	}
	if !m.ID.IsUnknown() || len(fake.servers) != 0 {
		t.Fatalf("a refused create left a Server: id=%v, %d Servers", m.ID, len(fake.servers))
	}
}

// The terms the create sends must be the quoted ones: when the price moved after the quote, the API refuses with
// terms_changed, and the error says to apply again so the new terms are quoted.
func TestServerCreateCommitmentTermsChangedAfterTheQuote(t *testing.T) {
	fake := commitmentFake()
	fake.commit.priceMovesAfterPreview = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil || !strings.Contains(err.Error(), "run the apply again so the new terms are quoted") {
		t.Fatalf("want the apply-again error, got %v", err)
	}
	if !m.ID.IsUnknown() || len(fake.servers) != 0 {
		t.Fatalf("a refused create left a Server: id=%v, %d Servers", m.ID, len(fake.servers))
	}
}

// An order refused after the Server was created (its build failed) leaves no Server in the model either, and says which
// Server stays listed as failed.
func TestServerCreateCommitmentRefusedAfterTheBuild(t *testing.T) {
	fake := commitmentFake()
	fake.commit.steps = []phronv1.CommitmentOrderState{
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CHANGING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CANCELLING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED,
	}
	fake.commit.reason = "The Server could not be built."
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil {
		t.Fatal("a refused commitment must fail the create")
	}
	for _, want := range []string{"The Server could not be built.", "(order ord-1)", "Server srv-1 did not build"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "run the apply again") {
		t.Fatalf("the terms did not change, but the error says to apply again: %v", err)
	}
	if !m.ID.IsUnknown() {
		t.Fatalf("a refused order left the Server %v in the model", m.ID)
	}
}

// The order is read until it is COMPLETED, whatever its states in between.
func TestServerCreateCommitmentWaitsThroughEveryState(t *testing.T) {
	fake := commitmentFake()
	fake.commit.steps = []phronv1.CommitmentOrderState{
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_BUYING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CHANGING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_ACTIVATING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED,
	}
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := fake.commit.reads["ord-1"]; got != 4 {
		t.Fatalf("the order was read %d times, want 4", got)
	}
}

// An order that is not final when the wait ends is not a success: the error names the order and the Server, and the
// Server stays in the model (it is recorded, tainted, as a Server that does not finish building is).
func TestServerCreateCommitmentPendingAfterTheWait(t *testing.T) {
	was := commitmentTimeout
	commitmentTimeout = 40 * time.Millisecond
	defer func() { commitmentTimeout = was }()
	fake := commitmentFake()
	fake.commit.steps = []phronv1.CommitmentOrderState{phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_BUYING}
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil {
		t.Fatal("an order that is still pending must not be reported as a success")
	}
	for _, want := range []string{"commitment order ord-1", "Server srv-1", "still buying", "terraform untaint"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error lacks %q: %v", want, err)
		}
	}
	if m.ID.ValueString() != "srv-1" {
		t.Fatalf("the Server is not recorded: id=%v", m.ID)
	}
}

// When the Organization's commitments already cover the Server, none is bought: the create carries no commitment and
// the apply warns.
func TestServerCreateCommitmentAlreadyCovered(t *testing.T) {
	fake := commitmentFake()
	fake.commit.covered = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	var diags diag.Diagnostics
	if err := r.doCreate(context.Background(), m, &diags); err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.lastCreate.GetCommitment() != nil || len(fake.commit.reads) != 0 {
		t.Fatalf("a Server whose commitments are held bought one: %v", fake.lastCreate.GetCommitment())
	}
	if diags.WarningsCount() != 1 || diags.HasError() {
		t.Fatalf("want one warning and no error, got %v", diags)
	}
	if m.Commitment.ValueInt64() != 18 {
		t.Fatalf("the configured commitment was changed: %v", m.Commitment)
	}
}

// A caller that may not buy a commitment is told so before anything is created.
func TestServerCreateCommitmentCallerMayNotBuy(t *testing.T) {
	fake := commitmentFake()
	fake.commit.cannotBuy = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil || err.Error() != errCannotBuyCommitment.Error() {
		t.Fatalf("want the role error, got %v", err)
	}
	if fake.creates != 0 || !m.ID.IsUnknown() {
		t.Fatalf("a create went on without the right to buy: %d created", fake.creates)
	}
}

// The sentence for a caller whose Role may not buy is the console's: it names no Role and says nothing of billing, and
// it tells the caller what to do.
func TestCannotBuyCommitmentWording(t *testing.T) {
	const want = "Your role does not allow buying a commitment. Ask an Admin of your Organization."
	if got := errCannotBuyCommitment.Error(); got != want {
		t.Fatalf("the refusal reads %q, want %q", got, want)
	}
	if strings.Contains(strings.ToLower(errCannotBuyCommitment.Error()), "billing") {
		t.Fatalf("the refusal talks of billing: %q", errCannotBuyCommitment.Error())
	}
}

// An Organization no Wallet pays for yet is told so, not that its caller's Role may not buy: the Role is not the cause.
func TestServerCreateCommitmentNoBillingAccount(t *testing.T) {
	fake := commitmentFake()
	fake.commit.noWallet = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 18)
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil || err.Error() != "This Organization has no billing account yet." {
		t.Fatalf("want the billing account error, got %v", err)
	}
	if strings.Contains(err.Error(), "role") {
		t.Fatalf("the billing account error names a Role: %v", err)
	}
	if fake.creates != 0 || !m.ID.IsUnknown() {
		t.Fatalf("a create went on with no billing account: %d created", fake.creates)
	}
}

// A term that is not on sale for the size fails before anything is created.
func TestServerCreateCommitmentNoOfferForTheTerm(t *testing.T) {
	fake := commitmentFake()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", 36) // the API sells no 36-month Lite offer
	err := r.doCreate(context.Background(), m, &diag.Diagnostics{})
	if err == nil || err.Error() != "no commitment of 36 months is on sale for this size yet" {
		t.Fatalf("want the no-offer error, got %v", err)
	}
	if fake.creates != 0 {
		t.Fatalf("a create went on with no offer: %d created", fake.creates)
	}
}

// The coverage lines say what is covered; only all of it covered means nothing needs buying.
func TestCommitmentsCover(t *testing.T) {
	size := &phronv1.ServerSize{Vcpus: 2, MemoryGib: 16, DiskGib: 20}
	if !commitmentsCover(fakeCoverage(size, true)) {
		t.Fatal("all of it covered must cover")
	}
	if commitmentsCover(fakeCoverage(size, false)) {
		t.Fatal("none of it covered must not cover")
	}
	if commitmentsCover(nil) {
		t.Fatal("no coverage lines must not cover")
	}
	partly := fakeCoverage(size, true)
	partly[1].Uncovered = "0.5"
	if commitmentsCover(partly) {
		t.Fatal("a resource with something uncovered must not cover")
	}
}

// planCommitmentChange refuses a commitment that differs between the configuration and an existing Server, unless the
// Server is replaced anyway, and never asks for a replacement itself. A Server created without a commitment (a Lite
// Server too) is never given one: that is refused like any other change.
func TestPlanCommitmentChange(t *testing.T) {
	existing := func(tier string, commitment types.Int64) *serverModel {
		m := committedModel(tier, 18)
		m.ID = types.StringValue("srv-1")
		m.Commitment = commitment
		return m
	}
	withCommitment := func(m *serverModel, c types.Int64) *serverModel {
		next := *m
		next.Commitment = c
		return &next
	}
	renamed := func(m *serverModel) *serverModel {
		next := *m
		next.Name = types.StringValue("web-2")
		return &next
	}
	retiered := func(m *serverModel) *serverModel {
		next := *m
		next.Tier = types.StringValue("lite")
		return &next
	}
	standard := existing("shared", types.Int64Null())
	committed := existing("shared", types.Int64Value(18))
	lite := existing("lite", types.Int64Value(18))
	legacyLite := existing("lite", types.Int64Null())

	for _, c := range []struct {
		name           string
		plan, prior    *serverModel
		errors, warned int
	}{
		{"unchanged", committed, committed, 0, 0},
		{"unchanged, none", standard, standard, 0, 0},
		{"added to a Standard Server", withCommitment(standard, types.Int64Value(18)), standard, 1, 0},
		{"removed from a Standard Server", standard, committed, 1, 0},
		{"changed on a Standard Server", withCommitment(committed, types.Int64Value(24)), committed, 1, 0},
		{"changed on a Lite Server", withCommitment(lite, types.Int64Value(24)), lite, 1, 0},
		{"removed from a Lite Server", withCommitment(lite, types.Int64Null()), lite, 1, 0},
		{"unknown until the apply", withCommitment(committed, types.Int64Unknown()), committed, 0, 0},
		{"changed with a rename: the Server is replaced", withCommitment(renamed(committed), types.Int64Value(24)), committed, 0, 0},
		{"added with a tier change: the Server is replaced", withCommitment(retiered(standard), types.Int64Value(18)), standard, 0, 0},
		{"added to a Lite Server created without one", withCommitment(legacyLite, types.Int64Value(18)), legacyLite, 1, 0},
		{"added to a Lite Server, with the Server replaced anyway", withCommitment(renamed(legacyLite), types.Int64Value(18)), legacyLite, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			var diags diag.Diagnostics
			planCommitmentChange(&diags, c.plan, c.prior)
			if diags.ErrorsCount() != c.errors || diags.WarningsCount() != c.warned {
				t.Fatalf("want %d errors and %d warnings, got %v", c.errors, c.warned, diags)
			}
			if c.errors > 0 && diags.Errors()[0].Summary() != "A commitment is set at creation only" {
				t.Fatalf("the error is %q", diags.Errors()[0].Summary())
			}
		})
	}
}

// serverReplaceAttributes is the list of attributes whose change replaces a Server: it must be the attributes of the
// schema that carry a RequiresReplace plan modifier, or planCommitmentChange would refuse a commitment on a Server the
// plan replaces, or let one through on a Server it does not.
func TestServerReplaceAttributesMatchTheSchema(t *testing.T) {
	ctx := context.Background()
	var resp fwresource.SchemaResponse
	(&serverResource{}).Schema(ctx, fwresource.SchemaRequest{}, &resp)
	type replacing struct{ replace, unlessImported bool }
	read := func(descs []string) replacing {
		var r replacing
		for _, d := range descs {
			r.replace = r.replace || strings.Contains(d, "recreate the resource") || strings.Contains(d, "replaces the resource")
			r.unlessImported = r.unlessImported || strings.Contains(d, "unless the state has no value")
		}
		return r
	}
	inSchema := map[string]replacing{}
	for name, a := range resp.Schema.Attributes {
		var descs []string
		switch a := a.(type) {
		case schema.StringAttribute:
			for _, pm := range a.StringPlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		case schema.BoolAttribute:
			for _, pm := range a.BoolPlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		case schema.Int64Attribute:
			for _, pm := range a.Int64PlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		case schema.SetAttribute:
			for _, pm := range a.SetPlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		case schema.ListAttribute:
			for _, pm := range a.ListPlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		case schema.MapAttribute:
			for _, pm := range a.MapPlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		case schema.ListNestedAttribute:
			for _, pm := range a.ListPlanModifiers() {
				descs = append(descs, pm.Description(ctx))
			}
		default:
			t.Fatalf("attribute %s has the type %T: teach this test to read its plan modifiers", name, a)
		}
		if r := read(descs); r.replace {
			inSchema[name] = r
		}
	}
	inList := map[string]replacing{}
	for _, a := range serverReplaceAttributes {
		inList[a.name] = replacing{replace: true, unlessImported: a.unlessImported}
	}
	if len(inSchema) != len(inList) {
		t.Fatalf("the schema replaces the Server on %v; serverReplaceAttributes lists %v", inSchema, inList)
	}
	for name, want := range inSchema {
		if got, ok := inList[name]; !ok || got != want {
			t.Fatalf("attribute %s: the schema says %+v, serverReplaceAttributes says %+v (listed: %v)", name, want, got, ok)
		}
	}
	if n := len(resp.Schema.Attributes["commitment"].(schema.Int64Attribute).Int64PlanModifiers()); n != 0 {
		t.Fatalf("commitment has %d plan modifiers: it must have none, since a replacement deletes the Server while its commitment keeps running", n)
	}
}

// validateServerConfig runs the resource's ValidateConfig on the configuration of a Server with a platform Operating
// System, the tier and the commitment (nil for none, tftypes.UnknownValue for one not known yet), and returns what it said.
func validateServerConfig(t *testing.T, tier, commitment any) diag.Diagnostics {
	t.Helper()
	ctx := context.Background()
	r := &serverResource{}
	var schemaResp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	objectType, ok := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	values := map[string]tftypes.Value{}
	for name, attrType := range objectType.AttributeTypes {
		values[name] = tftypes.NewValue(attrType, nil)
	}
	values["name"] = tftypes.NewValue(tftypes.String, "web")
	values["operating_system_id"] = tftypes.NewValue(tftypes.String, "debian-13")
	values["tier"] = tftypes.NewValue(tftypes.String, tier)
	values["commitment"] = tftypes.NewValue(tftypes.Number, commitment)
	var resp fwresource.ValidateConfigResponse
	r.ValidateConfig(ctx, fwresource.ValidateConfigRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, values)}}, &resp)
	return resp.Diagnostics
}

// A Lite Server is sold on a commitment of 18 months only, and the configuration that says otherwise is refused when it is
// validated, before any call to the API, with what to set. The other tiers take 18 or 24 months (36 months was retired on 2026-12-15).
func TestValidateServerCommitmentByTier(t *testing.T) {
	const (
		needsOne = "A Lite Server is sold only with a commitment. Set commitment = 18 (months, paid up front); it is bought with the Server when the Server is created."
		only18   = "A Lite Server is sold on an 18-month commitment only: set commitment to 18."
	)
	for _, c := range []struct {
		name            string
		tier            any    // nil for none
		commitment      any    // nil for none
		summary, detail string // of the one error, or "" for none
	}{
		{"Lite, 18 months", "lite", 18, "", ""},
		{"Lite, 36 months", "lite", 36, "A Lite Server is sold on 18 months only", only18},
		{"Lite, another term", "lite", 24, "A Lite Server is sold on 18 months only", only18},
		{"Lite, none", "lite", nil, "A Lite Server needs a commitment", needsOne},
		{"Lite, not known yet", "lite", tftypes.UnknownValue, "", ""},
		{"Standard, 18 months", "shared", 18, "", ""},
		{"Standard, 24 months", "shared", 24, "", ""},
		{"Standard, none", "shared", nil, "", ""},
		{"Dedicated, 18 months", "dedicated", 18, "", ""},
		{"Dedicated, 24 months", "dedicated", 24, "", ""},
		{"no tier (Standard), 24 months", nil, 24, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			diags := validateServerConfig(t, c.tier, c.commitment)
			if c.summary == "" {
				if len(diags) != 0 {
					t.Fatalf("want no diagnostics, got %v", diags)
				}
				return
			}
			if len(diags) != 1 || diags.ErrorsCount() != 1 || diags[0].Summary() != c.summary || diags[0].Detail() != c.detail {
				t.Fatalf("want the one error %q: %q, got %v", c.summary, c.detail, diags)
			}
		})
	}
}

func liteServerConfig(extra string) string {
	return serverConfig(`
  tier       = "lite"
  vcpus      = 2
  memory_gib = 16
  disk_gib   = 20
` + extra)
}

// A Lite Server is planned only with a commitment, is created with it, and its commitment cannot change afterwards.
// Terraform checks the plan of each step against its apply, so the commitment is read back as configured.
func TestPlanApplyServerCommitment(t *testing.T) {
	fake := commitmentFake()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config: liteServerConfig(`  commitment = 18`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "commitment", "18"),
				resource.TestCheckResourceAttr(web, "tier", "lite"),
				resource.TestCheckResourceAttr(web, "state", "running"),
			),
		},
		resource.TestStep{
			Config:      liteServerConfig(""),
			ExpectError: regexp.MustCompile(`Lite Server needs a commitment`),
		},
		resource.TestStep{
			Config:      liteServerConfig(`  commitment = 24`),
			ExpectError: regexp.MustCompile(`Lite Server is sold on 18 months only`),
		},
		resource.TestStep{
			Config:           liteServerConfig(`  commitment = 18`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.creates != 1 || fake.lastCreate.GetCommitment().GetOfferKey() != "lite-server-18m" {
		t.Fatalf("%d Servers created, last with %v: want one, with the 18-month Lite offer", fake.creates, fake.lastCreate.GetCommitment())
	}
}

// A commitment cannot be added to a Server that exists, and a Server without one is created without a quote.
func TestPlanApplyServerCommitmentCannotBeAdded(t *testing.T) {
	fake := commitmentFake()
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{Config: serverConfig(serverSizeHCL)},
		resource.TestStep{
			Config:      serverConfig(serverSizeHCL + `  commitment = 18`),
			ExpectError: regexp.MustCompile(`set at creation only`),
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.commit.quotes) != 0 || fake.creates != 1 {
		t.Fatalf("%d quotes and %d creates: want no quote and one create", len(fake.commit.quotes), fake.creates)
	}
}

// A change that replaces the Server for another reason buys the commitment with the new Server.
func TestPlanApplyServerCommitmentWithAReplacement(t *testing.T) {
	fake := commitmentFake()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{Config: serverConfig(serverSizeHCL)},
		resource.TestStep{
			Config:           liteServerConfig(`  commitment = 18`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(web, plancheck.ResourceActionReplace)}},
			Check:            resource.TestCheckResourceAttr(web, "commitment", "18"),
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.creates != 2 || fake.lastCreate.GetCommitment().GetOfferKey() != "lite-server-18m" {
		t.Fatalf("%d Servers created, last with %v: want two, the second with the 18-month Lite offer", fake.creates, fake.lastCreate.GetCommitment())
	}
}

// A create whose commitment is refused leaves nothing in the state: the next apply creates the Server, it does not
// replace one.
func TestPlanApplyServerCommitmentRefused(t *testing.T) {
	fake := commitmentFake()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			PreConfig: func() {
				fake.mu.Lock()
				defer fake.mu.Unlock()
				fake.commit.refuseAtCreate, fake.commit.reason = true, "InsufficientFunds"
			},
			Config:      liteServerConfig(`  commitment = 18`),
			ExpectError: regexp.MustCompile(`InsufficientFunds`),
		},
		resource.TestStep{
			PreConfig: func() {
				fake.mu.Lock()
				defer fake.mu.Unlock()
				fake.commit.refuseAtCreate = false
			},
			Config:           liteServerConfig(`  commitment = 18`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(web, plancheck.ResourceActionCreate)}},
			Check:            resource.TestCheckResourceAttr(web, "state", "running"),
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.creates != 1 {
		t.Fatalf("%d Servers created, want 1: the refused create made none", fake.creates)
	}
}

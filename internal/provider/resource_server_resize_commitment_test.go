package provider

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// liteFixture creates a Lite Server of 2 vCPUs, 16 GiB of memory and 20 GiB of disk with a commitment of that many months in
// a fake that sells the Lite offers, and returns the resource, the fake and the model as the state holds it. The quotes
// the create made are forgotten.
func liteFixture(t *testing.T, months int64) (*serverResource, *fakeServerService, *serverModel) {
	t.Helper()
	fake := commitmentFake()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := committedModel("lite", months)
	if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	fake.commit.quotes = nil
	return r, fake, m
}

// grown is the plan that gives the Server of m 4 vCPUs, 32 GiB of memory and 40 GiB of disk: 2, 16 and 20 more.
func grown(m *serverModel) *serverModel {
	p := *m
	p.VCPUs, p.MemoryGiB, p.DiskGiB = types.Int64Value(4), types.Int64Value(32), types.Int64Value(40)
	return &p
}

func serverSizeOf(fake *fakeServerService) [3]int32 {
	s := fake.servers["srv-1"].GetSize()
	return [3]int32{s.GetVcpus(), s.GetMemoryGib(), s.GetDiskGib()}
}

// A resize of a Lite Server that adds usage no commitment covers quotes the commitment for the Server and the new size
// (the API reads the Server's Location and Workspace itself), sends the offer of the Server's term as quoted with a key of
// its own, waits until the order is COMPLETED, and the Server then has its new size.
func TestLiteResizeBuysTheUncoveredPartWithACommitment(t *testing.T) {
	for _, c := range []struct {
		name    string
		months  int64
		covered map[string]bool
		key     string
		version int32
	}{
		{"18 months", 18, nil, "lite-server-18m", 3},
		{"36 months", 36, nil, "lite-server-3y", 4},
		{"only the disk is uncovered", 18, map[string]bool{"vcpu": true, "memory": true}, "lite-server-18m", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, fake, m := liteFixture(t, c.months)
			fake.commit.coveredResources = c.covered
			plan := grown(m)
			var diags diag.Diagnostics
			if err := r.doUpdate(context.Background(), plan, m, &diags); err != nil {
				t.Fatalf("resize: %v", err)
			}
			if diags.HasError() || diags.WarningsCount() != 0 {
				t.Fatalf("a resize that buys its commitment adds no diagnostics: %v", diags)
			}
			if len(fake.resizes) != 1 {
				t.Fatalf("%d ResizeServer calls, want 1", len(fake.resizes))
			}
			sent := fake.resizes[0]
			choice := sent.GetCommitment()
			if choice.GetOfferKey() != c.key || choice.GetOfferVersion() != c.version {
				t.Fatalf("sent offer %q version %d, want %q version %d", choice.GetOfferKey(), choice.GetOfferVersion(), c.key, c.version)
			}
			if choice.GetExpectedTotal().GetMinorUnits() != 12345 || choice.GetExpectedTotal().GetCurrency() != "EUR" {
				t.Fatalf("sent total %v, want the preview's 12345 EUR", choice.GetExpectedTotal())
			}
			if len(choice.GetLines()) != len(fakeLines(sent.GetSize())) {
				t.Fatalf("sent lines %v, want the preview's", choice.GetLines())
			}
			if choice.GetRequestId() == "" {
				t.Fatal("a resize's commitment needs a request id of its own")
			}
			if sent.GetSize().GetVcpus() != 4 || sent.GetSize().GetMemoryGib() != 32 || sent.GetSize().GetDiskGib() != 40 {
				t.Fatalf("sent size %v, want 4 vCPUs, 32 GiB, 40 GiB", sent.GetSize())
			}
			if len(fake.commit.quotes) != 2 {
				t.Fatalf("%d commitment quotes, want 2 (the offers, then the preview of the offer)", len(fake.commit.quotes))
			}
			offers, preview := fake.commit.quotes[0], fake.commit.quotes[1]
			if !offers.GetOrderedSale() || offers.GetServerId() != "srv-1" || offers.GetOfferKey() != "" || offers.GetLocation() != "" || offers.GetWorkspaceId() != "" ||
				offers.GetSize().GetTier() != phronv1.ServerTier_SERVER_TIER_LITE || offers.GetSize().GetVcpus() != 4 {
				t.Fatalf("the quote of the offers: %v", offers)
			}
			if !preview.GetOrderedSale() || preview.GetServerId() != "srv-1" || preview.GetOfferKey() != c.key {
				t.Fatalf("the quote of the preview: %v", preview)
			}
			if fake.commit.reads["ord-2"] < 1 {
				t.Fatal("the resize did not read its commitment order")
			}
			if got := serverSizeOf(fake); got != [3]int32{4, 32, 40} {
				t.Fatalf("the Server has the size %v after the order completed, want 4/32/40", got)
			}
		})
	}
}

// The order is read until it is COMPLETED, whatever its states in between, and the Server is then waited for.
func TestLiteResizeWaitsThroughEveryState(t *testing.T) {
	r, fake, m := liteFixture(t, 18)
	fake.commit.steps = []phronv1.CommitmentOrderState{
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_BUYING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CHANGING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_ACTIVATING,
		phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED,
	}
	if err := r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if got := fake.commit.reads["ord-2"]; got != 4 {
		t.Fatalf("the order was read %d times, want 4", got)
	}
}

// An order that is refused leaves the Server as it was, charges nothing, and the error says why; when the price or the
// terms changed it says to apply again so the new terms are quoted.
func TestLiteResizeCommitmentRefused(t *testing.T) {
	for _, c := range []struct {
		name    string
		setup   func(*fakeCommitments)
		want    []string
		notWant []string
	}{
		{"refused after the purchase started", func(c *fakeCommitments) {
			c.steps = []phronv1.CommitmentOrderState{phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CHANGING, phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED}
			c.reason = "The payment was declined."
		}, []string{"The payment was declined.", "(order ord-2)", "Server srv-1 was not resized", "nothing was charged"}, []string{"run the apply again"}},
		{"refused at once, the terms changed", func(c *fakeCommitments) {
			c.refuseAtResize, c.reason, c.termsChanged = true, "The offer changed.", true
		}, []string{"The offer changed.", "Server srv-1 was not resized", "run the apply again so the new terms are quoted"}, []string{"(order"}},
		{"the price moved after the quote", func(c *fakeCommitments) { c.priceMovesAfterPreview = true },
			[]string{"The price changed after it was quoted.", "run the apply again so the new terms are quoted", "nothing was charged"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, fake, m := liteFixture(t, 18)
			c.setup(&fake.commit)
			err := r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{})
			if err == nil {
				t.Fatal("a refused commitment must fail the resize")
			}
			for _, want := range c.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("the error lacks %q: %v", want, err)
				}
			}
			for _, not := range c.notWant {
				if strings.Contains(err.Error(), not) {
					t.Fatalf("the error has %q: %v", not, err)
				}
			}
			if got := serverSizeOf(fake); got != [3]int32{2, 16, 20} {
				t.Fatalf("a refused resize left the Server at %v, want 2/16/20", got)
			}
		})
	}
}

// An order that is not final when the wait ends is not a success: the error names the order and the Server and says how to
// settle the state, and the Server keeps its size until the order completes. While the order is open, an apply buys
// nothing: a second commitment is never bought.
func TestLiteResizeCommitmentPendingAfterTheWait(t *testing.T) {
	was := commitmentTimeout
	commitmentTimeout = 40 * time.Millisecond
	defer func() { commitmentTimeout = was }()
	r, fake, m := liteFixture(t, 18)
	fake.commit.steps = []phronv1.CommitmentOrderState{phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_BUYING}

	err := r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{})
	if err == nil {
		t.Fatal("an order that is still pending must not be reported as a success")
	}
	for _, want := range []string{"commitment order ord-2", "Server srv-1", "still buying", "terraform apply -refresh-only", "no second commitment is bought"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error lacks %q: %v", want, err)
		}
	}
	if got := serverSizeOf(fake); got != [3]int32{2, 16, 20} {
		t.Fatalf("the Server has the size %v while its order is open, want 2/16/20", got)
	}

	// The next apply finds the order open and buys nothing.
	err = r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{})
	if err == nil || !strings.Contains(err.Error(), "still being carried out") || !strings.Contains(err.Error(), "order ord-2") {
		t.Fatalf("want the open-order error, got %v", err)
	}
	if len(fake.resizes) != 1 || len(fake.commit.orders) != 2 {
		t.Fatalf("%d resizes and %d orders: want the one resize and the create's and its order only", len(fake.resizes), len(fake.commit.orders))
	}
}

// A repeat of the resize after Unavailable carries the same key, so one commitment is bought.
func TestLiteResizeRetriesWithTheSameKey(t *testing.T) {
	r, fake, m := liteFixture(t, 18)
	fake.commit.unavailableResizes = 1
	if err := r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("resize: %v", err)
	}
	keys := fake.commit.resizeKeys
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
		t.Fatalf("the two calls carried the keys %q, want one non-empty key twice", keys)
	}
	if len(fake.resizes) != 1 || len(fake.commit.orders) != 2 {
		t.Fatalf("%d resizes and %d orders: want one resize and one order after the create's", len(fake.resizes), len(fake.commit.orders))
	}
}

// When the Organization's commitments cover what the resize adds, it is sent with no commitment, nothing is ordered, and
// the apply says no commitment was bought.
func TestLiteResizeCoveredBuysNothing(t *testing.T) {
	r, fake, m := liteFixture(t, 18)
	fake.commit.covered = true
	var diags diag.Diagnostics
	if err := r.doUpdate(context.Background(), grown(m), m, &diags); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if len(fake.resizes) != 1 || fake.resizes[0].GetCommitment() != nil {
		t.Fatalf("a resize whose usage is covered carried a commitment: %v", fake.resizes)
	}
	if len(fake.commit.quotes) != 1 || len(fake.commit.orders) != 1 {
		t.Fatalf("%d quotes and %d orders: want the one quote of the coverage and the create's order only", len(fake.commit.quotes), len(fake.commit.orders))
	}
	if diags.WarningsCount() != 1 || diags.HasError() || diags.Warnings()[0].Summary() != "No new commitment was bought" {
		t.Fatalf("want the one warning that no commitment was bought, got %v", diags)
	}
	if got := serverSizeOf(fake); got != [3]int32{4, 32, 40} {
		t.Fatalf("the Server has the size %v, want 4/32/40", got)
	}
}

// A resize that adds usage no commitment covers cannot be bought without a commitment in the configuration: it fails
// before anything is sent.
func TestLiteResizeNeedsACommitment(t *testing.T) {
	r, fake, m := liteFixture(t, 18)
	plan := grown(m)
	plan.Commitment = types.Int64Null()
	err := r.doUpdate(context.Background(), plan, m, &diag.Diagnostics{})
	if err == nil || !strings.Contains(err.Error(), "The resize adds usage that no commitment covers") || !strings.Contains(err.Error(), "2 vCPUs, 16 GiB of memory and 20 GiB of disk") {
		t.Fatalf("want the needs-a-commitment error, got %v", err)
	}
	if len(fake.resizes) != 0 {
		t.Fatalf("a resize went on without a commitment: %v", fake.resizes)
	}
}

// A caller that may not buy a commitment is told so before anything is resized, with the sentence a create uses.
func TestLiteResizeCallerMayNotBuy(t *testing.T) {
	r, fake, m := liteFixture(t, 18)
	fake.commit.cannotBuy = true
	err := r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{})
	if err == nil || err.Error() != errCannotBuyCommitment.Error() || !strings.Contains(err.Error(), "Your role does not allow buying a commitment. Ask an Admin of your Organization.") {
		t.Fatalf("want the role error, got %v", err)
	}
	if len(fake.resizes) != 0 {
		t.Fatalf("a resize went on without the right to buy: %v", fake.resizes)
	}
}

// A term that is not on sale fails before anything is resized.
func TestLiteResizeNoOfferForTheTerm(t *testing.T) {
	r, fake, m := liteFixture(t, 36)
	fake.commit.offers = fake.commit.offers[:2] // no 36-month Lite offer
	err := r.doUpdate(context.Background(), grown(m), m, &diag.Diagnostics{})
	if err == nil || err.Error() != "no commitment of 36 months is on sale for this size yet" {
		t.Fatalf("want the no-offer error, got %v", err)
	}
	if len(fake.resizes) != 0 {
		t.Fatalf("a resize went on with no offer: %v", fake.resizes)
	}
}

// A shrink of a Lite Server and a resize of a Standard Server buy nothing: no quote, no commitment, as before.
func TestResizeThatAddsNoLiteUsageIsUnchanged(t *testing.T) {
	t.Run("a Lite shrink", func(t *testing.T) {
		r, fake, m := liteFixture(t, 18)
		plan := *m
		plan.VCPUs, plan.MemoryGiB = types.Int64Value(1), types.Int64Value(8)
		if err := r.doUpdate(context.Background(), &plan, m, &diag.Diagnostics{}); err != nil {
			t.Fatalf("resize: %v", err)
		}
		if len(fake.resizes) != 1 || fake.resizes[0].GetCommitment() != nil || len(fake.commit.quotes) != 0 {
			t.Fatalf("a shrink quoted or bought a commitment: %v, %d quotes", fake.resizes, len(fake.commit.quotes))
		}
		if got := serverSizeOf(fake); got != [3]int32{1, 8, 20} {
			t.Fatalf("the Server has the size %v, want 1/8/20", got)
		}
	})
	t.Run("a Standard resize", func(t *testing.T) {
		fake := commitmentFake()
		r := &serverResource{clients: newTestClients(t, fake, nil)}
		m := testServerModel()
		if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
			t.Fatalf("create: %v", err)
		}
		plan := *m
		plan.VCPUs, plan.MemoryGiB, plan.DiskGiB = types.Int64Value(4), types.Int64Value(8), types.Int64Value(80)
		if err := r.doUpdate(context.Background(), &plan, m, &diag.Diagnostics{}); err != nil {
			t.Fatalf("resize: %v", err)
		}
		if len(fake.resizes) != 1 || fake.resizes[0].GetCommitment() != nil || len(fake.commit.quotes) != 0 {
			t.Fatalf("a Standard resize quoted or bought a commitment: %v, %d quotes", fake.resizes, len(fake.commit.quotes))
		}
	})
}

// planLiteResize shows what a resize of a Lite Server buys when the plan is made: a warning with the units and the amount, an
// error when the configuration has no commitment to buy them with, and nothing when nothing is uncovered or the change
// is not a growth of a Lite Server that stays in place. It only ever reads.
func TestPlanLiteResize(t *testing.T) {
	standard := func() *serverModel {
		m := committedModel("shared", 18)
		m.ID, m.Commitment = types.StringValue("srv-1"), types.Int64Value(18)
		return m
	}
	for _, c := range []struct {
		name           string
		months         int64
		setup          func(*fakeCommitments)
		prior          func(*serverModel) *serverModel // the state, from the Lite Server the fixture made
		plan           func(*serverModel) *serverModel
		errors, warned int
		summary        string
		want           []string
		quotes         int
	}{
		{name: "grows, the commitment is bought", months: 18, errors: 0, warned: 1, summary: "This resize buys a commitment", quotes: 2,
			want: []string{"2 vCPUs, 16 GiB of memory and 20 GiB of disk", "a commitment of 18 months", "paid up front", "123.45 EUR, tax included", "buys at the price quoted then"}},
		{name: "36 months", months: 36, warned: 1, summary: "This resize buys a commitment", quotes: 2, want: []string{"a commitment of 36 months", "123.45 EUR"}},
		{name: "only the disk is uncovered", months: 18, warned: 1, summary: "This resize buys a commitment", quotes: 2,
			setup: func(c *fakeCommitments) { c.coveredResources = map[string]bool{"vcpu": true, "memory": true} },
			want:  []string{"adds 20 GiB of disk that"}},
		{name: "no commitment in the configuration", months: 18, errors: 1, summary: "The resize adds usage that no commitment covers", quotes: 1,
			plan: func(m *serverModel) *serverModel { m.Commitment = types.Int64Null(); return m },
			want: []string{"A commitment is needed to buy them, and the configuration sets none"}},
		{name: "everything is covered", months: 18, quotes: 1, setup: func(c *fakeCommitments) { c.covered = true }},
		{name: "a shrink", months: 18, quotes: 0, plan: func(m *serverModel) *serverModel {
			m.VCPUs, m.MemoryGiB, m.DiskGiB = types.Int64Value(1), types.Int64Value(8), types.Int64Value(20)
			return m
		}},
		{name: "the size is unchanged", months: 18, quotes: 0, plan: func(m *serverModel) *serverModel {
			m.VCPUs, m.MemoryGiB, m.DiskGiB = types.Int64Value(2), types.Int64Value(16), types.Int64Value(20)
			return m
		}},
		{name: "a Standard Server", months: 18, quotes: 0, prior: func(*serverModel) *serverModel { return standard() }},
		{name: "another Server tier replaces the Server", months: 18, quotes: 0,
			plan: func(m *serverModel) *serverModel { m.Tier = types.StringValue("shared"); return m }},
		{name: "a rename replaces the Server", months: 18, quotes: 0,
			plan: func(m *serverModel) *serverModel { m.Name = types.StringValue("web-2"); return m }},
		{name: "a change of series is not a resize", months: 18, quotes: 0,
			plan: func(m *serverModel) *serverModel { m.SeriesCode = types.StringValue("A-RPH"); return m }},
		{name: "the size is not known yet", months: 18, quotes: 0,
			plan: func(m *serverModel) *serverModel { m.VCPUs = types.Int64Unknown(); return m }},
		{name: "the commitment is not known yet", months: 18, quotes: 0,
			plan: func(m *serverModel) *serverModel { m.Commitment = types.Int64Unknown(); return m }},
		{name: "the role may not buy", months: 18, warned: 1, summary: "The resize cannot buy its commitment", quotes: 1,
			setup: func(c *fakeCommitments) { c.cannotBuy = true },
			want:  []string{"Your role does not allow buying a commitment. Ask an Admin of your Organization.", "buys a commitment of 18 months"}},
		{name: "the term is not on sale", months: 36, warned: 1, summary: "The resize cannot buy its commitment", quotes: 1,
			setup: func(c *fakeCommitments) { c.offers = c.offers[:2] },
			want:  []string{"no commitment of 36 months is on sale for this size yet", "the apply would fail"}},
		{name: "the quote cannot be made", months: 18, warned: 1, summary: "The commitments could not be checked", quotes: 1,
			prior: func(m *serverModel) *serverModel { m.ID = types.StringValue("srv-404"); return m },
			want:  []string{"not_found", "buys a commitment for the added usage if one is needed"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, fake, prior := liteFixture(t, c.months)
			if c.prior != nil {
				prior = c.prior(prior)
			}
			plan := grown(prior)
			if c.plan != nil {
				plan = c.plan(grown(prior))
			}
			if c.setup != nil {
				c.setup(&fake.commit)
			}
			var diags diag.Diagnostics
			r.planLiteResize(context.Background(), &diags, plan, prior)
			if diags.ErrorsCount() != c.errors || diags.WarningsCount() != c.warned {
				t.Fatalf("want %d errors and %d warnings, got %v", c.errors, c.warned, diags)
			}
			if len(fake.commit.quotes) != c.quotes {
				t.Fatalf("%d commitment quotes, want %d", len(fake.commit.quotes), c.quotes)
			}
			if len(fake.resizes) != 0 || len(fake.commit.orders) != 1 {
				t.Fatalf("a plan wrote: %d resizes, %d orders (the create's is the one)", len(fake.resizes), len(fake.commit.orders))
			}
			for _, d := range diags {
				if d.Summary() != c.summary {
					t.Fatalf("the diagnostic is %q, want %q", d.Summary(), c.summary)
				}
				for _, want := range c.want {
					if !strings.Contains(d.Detail(), want) {
						t.Fatalf("the diagnostic lacks %q: %s", want, d.Detail())
					}
				}
			}
		})
	}

	t.Run("no clients yet", func(t *testing.T) {
		prior := committedModel("lite", 18)
		prior.ID = types.StringValue("srv-1")
		var diags diag.Diagnostics
		(&serverResource{}).planLiteResize(context.Background(), &diags, grown(prior), prior)
		if len(diags) != 0 {
			t.Fatalf("a plan made before the provider is configured says %v", diags)
		}
	})
}

// A Lite resize is planned with its warning, is refused once and then applied with its commitment, and the plan after it is
// empty. A change of the commitment is still refused at plan time.
func TestPlanApplyLiteResize(t *testing.T) {
	fake := commitmentFake()
	const web = "phron_server.web"
	grownConfig := func(extra string) string {
		return serverConfig(`
  tier       = "lite"
  vcpus      = 4
  memory_gib = 32
  disk_gib   = 40
` + extra)
	}
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{Config: liteServerConfig(`  commitment = 18`)},
		resource.TestStep{
			PreConfig: func() {
				fake.mu.Lock()
				defer fake.mu.Unlock()
				fake.commit.steps = []phronv1.CommitmentOrderState{phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED}
				fake.commit.reason = "InsufficientFunds"
			},
			Config:      grownConfig(`  commitment = 18`),
			ExpectError: regexp.MustCompile(`InsufficientFunds`),
		},
		resource.TestStep{
			PreConfig: func() {
				fake.mu.Lock()
				defer fake.mu.Unlock()
				fake.commit.steps = nil
			},
			Config:           grownConfig(`  commitment = 18`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(web, plancheck.ResourceActionUpdate)}},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "vcpus", "4"),
				resource.TestCheckResourceAttr(web, "memory_gib", "32"),
				resource.TestCheckResourceAttr(web, "disk_gib", "40"),
				resource.TestCheckResourceAttr(web, "commitment", "18"),
			),
		},
		resource.TestStep{
			Config:      grownConfig(`  commitment = 36`),
			ExpectError: regexp.MustCompile(`set at creation only`),
		},
		resource.TestStep{
			Config:           grownConfig(`  commitment = 18`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.resizes) != 2 {
		t.Fatalf("%d resizes accepted, want 2 (the refused one and the one that completed)", len(fake.resizes))
	}
	if last := fake.resizes[1].GetCommitment(); last.GetOfferKey() != "lite-server-18m" || last.GetRequestId() == "" || last.GetRequestId() == fake.resizes[0].GetCommitment().GetRequestId() {
		t.Fatalf("the second resize carried %v: want the 18-month Lite offer with a key of its own", last)
	}
	planQuotes := 0
	for _, q := range fake.commit.quotes {
		if q.GetServerId() == "srv-1" {
			planQuotes++
		}
	}
	if planQuotes < 4 {
		t.Fatalf("%d commitment quotes of the Server: the plans and the applies each quote it", planQuotes)
	}
}

package provider

import (
	"context"
	"strconv"

	"connectrpc.com/connect"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// The commitment calls of the fake Server service. A quote answers the offers set in commit.offers, and a create that
// carries a commitment makes an order that reads as commit.steps, one state per read.

// fakeCommitments is what the fake API answers about commitments. The fake Server service holds one, under its mutex.
type fakeCommitments struct {
	// offers are the offers on sale. cannotBuy answers may_purchase false, and covered says the Organization's
	// commitments already cover everything (nothing is uncovered, and there is no preview).
	offers    []*phronv1.ServerCommitmentOffer
	cannotBuy bool
	covered   bool
	// total is the preview's total, in minor units. priceMovesAfterPreview raises it by a cent once a preview was quoted, so
	// the terms a create carries are no longer the current ones.
	total                  int64
	priceMovesAfterPreview bool

	// steps are the states an order reads as, one per GetCommitmentOrder, the last one from then on. Left empty, an order
	// is CHANGING at its first read and COMPLETED at its second. A create answers BUYING. reason and termsChanged are
	// those of an order that reads REFUSED, and of a create that is refused at once (refuseAtCreate).
	steps          []phronv1.CommitmentOrderState
	reason         string
	termsChanged   bool
	refuseAtCreate bool

	quotes []*phronv1.QuoteServerCommitmentRequest
	reads  map[string]int
	orders map[string]*phronv1.CommitmentOrder // by order id
	byKey  map[string]*phronv1.CommitmentOrder // by the create's request id
}

// fakeLiteOffers are a Lite offer of each term and a Standard offer of the 18-month term, as the API names them.
func fakeLiteOffers() []*phronv1.ServerCommitmentOffer {
	return []*phronv1.ServerCommitmentOffer{
		{Key: "server-18m", TermHours: 13140, Version: 2, Summary: "Standard 18 months"},
		{Key: "lite-server-18m", TermHours: 13140, Version: 3, Summary: "Lite 18 months"},
		{Key: "lite-server-3y", TermHours: 26280, Version: 4, Summary: "Lite 3 years"},
	}
}

func fakeLines(size *phronv1.ServerSize) []*phronv1.ServerCommitmentLine {
	return []*phronv1.ServerCommitmentLine{
		{Meter: "phron.server.lite_vcpu_hours", Attributes: map[string]string{"series": "I-SPR"}, UnitsPerHour: strconv.Itoa(int(size.GetVcpus())), Resource: "vcpu"},
		{Meter: "phron.server.lite_disk_gib_hours", UnitsPerHour: strconv.Itoa(int(size.GetDiskGib())), Resource: "disk"},
	}
}

func fakeCoverage(size *phronv1.ServerSize, covered bool) []*phronv1.ServerCommitmentCoverage {
	var out []*phronv1.ServerCommitmentCoverage
	for _, c := range []struct {
		resource string
		units    int32
	}{{"vcpu", size.GetVcpus()}, {"memory", size.GetMemoryGib()}, {"disk", size.GetDiskGib()}} {
		units := strconv.Itoa(int(c.units))
		line := &phronv1.ServerCommitmentCoverage{Resource: c.resource, UnitsPerHour: units, Covered: "0", Uncovered: units}
		if covered {
			line.Covered, line.Uncovered = units, "0"
		}
		out = append(out, line)
	}
	return out
}

func (f *fakeServerService) QuoteServerCommitment(_ context.Context, req *connect.Request[phronv1.QuoteServerCommitmentRequest]) (*connect.Response[phronv1.QuoteServerCommitmentResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	f.commit.quotes = append(f.commit.quotes, m)
	if !m.GetOrderedSale() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errFake)
	}
	res := &phronv1.QuoteServerCommitmentResponse{
		Currency:    "EUR",
		OrderedSale: true,
		MayPurchase: !f.commit.cannotBuy,
		Coverage:    fakeCoverage(m.GetSize(), f.commit.covered),
	}
	if f.commit.cannotBuy {
		return connect.NewResponse(res), nil
	}
	res.Offers = f.commit.offers
	if m.GetOfferKey() == "" || f.commit.covered {
		return connect.NewResponse(res), nil
	}
	for _, o := range f.commit.offers {
		if o.GetKey() == m.GetOfferKey() {
			res.Preview = &phronv1.ServerCommitmentPreview{
				OfferKey:  o.GetKey(),
				TermHours: o.GetTermHours(),
				Lines:     fakeLines(m.GetSize()),
				Total:     &phronv1.CommitmentMoney{MinorUnits: f.commit.total, Currency: "EUR"},
			}
			if f.commit.priceMovesAfterPreview {
				f.commit.total++
			}
		}
	}
	return connect.NewResponse(res), nil
}

func (f *fakeServerService) GetCommitmentOrder(_ context.Context, req *connect.Request[phronv1.GetCommitmentOrderRequest]) (*connect.Response[phronv1.GetCommitmentOrderResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &f.commit
	o, ok := c.orders[req.Msg.GetOrderId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if c.reads == nil {
		c.reads = map[string]int{}
	}
	c.reads[o.Id]++
	steps := c.steps
	if len(steps) == 0 {
		steps = []phronv1.CommitmentOrderState{phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CHANGING, phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED}
	}
	o.State = steps[min(c.reads[o.Id], len(steps))-1]
	if o.State == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED {
		o.Reason, o.TermsChanged = c.reason, c.termsChanged
	}
	return connect.NewResponse(&phronv1.GetCommitmentOrderResponse{Order: o}), nil
}

// termsMatch says whether a create carries what the quote showed: an offer on sale at its version, the preview's total
// and its lines.
func (c *fakeCommitments) termsMatch(choice *phronv1.ServerCommitmentChoice, size *phronv1.ServerSize) bool {
	for _, o := range c.offers {
		if o.GetKey() == choice.GetOfferKey() && o.GetVersion() == choice.GetOfferVersion() {
			return choice.GetExpectedTotal().GetMinorUnits() == c.total && len(choice.GetLines()) == len(fakeLines(size))
		}
	}
	return false
}

// beforeCreate answers a create the API refuses before it builds anything: a Lite Server without a commitment (unless
// the Organization's commitments cover it), a commitment whose terms are no longer the quoted ones, and a create the
// test has set to be refused. It answers nil to let the create go on.
func (c *fakeCommitments) beforeCreate(m *phronv1.CreateServerRequest) (*connect.Response[phronv1.CreateServerResponse], error) {
	choice := m.GetCommitment()
	if choice == nil {
		if m.GetSize().GetTier() == phronv1.ServerTier_SERVER_TIER_LITE && !c.covered {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errFake)
		}
		return nil, nil
	}
	changed := !c.termsMatch(choice, m.GetSize())
	if !changed && !c.refuseAtCreate {
		return nil, nil
	}
	order := &phronv1.CommitmentOrder{
		Kind:         phronv1.CommitmentOrderKind_COMMITMENT_ORDER_KIND_SERVER_CREATE,
		State:        phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED,
		RequestId:    m.GetRequestId(),
		Reason:       c.reason,
		TermsChanged: changed || c.termsChanged,
	}
	if changed && order.Reason == "" {
		order.Reason = "The price changed after it was quoted."
	}
	return connect.NewResponse(&phronv1.CreateServerResponse{CommitmentOrder: order}), nil
}

// orderFor is the order a create that carries a commitment makes for its Server: BUYING, and then as steps say.
func (c *fakeCommitments) orderFor(m *phronv1.CreateServerRequest, s *phronv1.Server) *phronv1.CommitmentOrder {
	if m.GetCommitment() == nil {
		return nil
	}
	if c.orders == nil {
		c.orders, c.byKey = map[string]*phronv1.CommitmentOrder{}, map[string]*phronv1.CommitmentOrder{}
	}
	o := &phronv1.CommitmentOrder{
		Id:        "ord-" + strconv.Itoa(len(c.orders)+1),
		Kind:      phronv1.CommitmentOrderKind_COMMITMENT_ORDER_KIND_SERVER_CREATE,
		State:     phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_BUYING,
		RequestId: m.GetRequestId(),
		ServerId:  s.GetId(),
		Total:     m.GetCommitment().GetExpectedTotal(),
	}
	c.orders[o.Id], c.byKey[m.GetRequestId()] = o, o
	return o
}

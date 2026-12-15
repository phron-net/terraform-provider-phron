package provider

import (
	"context"
	"errors"
	"strconv"

	"connectrpc.com/connect"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// The commitment calls of the fake Server service. A quote answers the offers set in commit.offers, and a create that
// carries a commitment makes an order that reads as commit.steps, one state per read.

// fakeCommitments is what the fake API answers about commitments. The fake Server service holds one, under its mutex.
type fakeCommitments struct {
	// offers are the offers on sale. cannotBuy answers may_purchase false, and covered says the Organization's
	// commitments already cover everything (nothing is uncovered, and there is no preview). noWallet answers a quote as
	// the API does when no Wallet pays for the Workspace yet: with nothing at all, may_purchase false included.
	offers    []*phronv1.ServerCommitmentOffer
	cannotBuy bool
	covered   bool
	noWallet  bool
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

	// coveredResources are the resources ("vcpu", "memory", "disk") whose added units a resize's quote finds covered by
	// commitments already held, as covered does for all of them.
	coveredResources map[string]bool
	// refuseAtResize refuses at once a resize that carries a commitment, as refuseAtCreate does a create.
	// unavailableResizes answers that many ResizeServer calls with Unavailable before anything is recorded.
	refuseAtResize     bool
	unavailableResizes int
	// resizeKeys are the request ids of the commitments the ResizeServer calls carried, in order.
	resizeKeys []string

	quotes []*phronv1.QuoteServerCommitmentRequest
	reads  map[string]int
	orders map[string]*phronv1.CommitmentOrder // by order id
	byKey  map[string]*phronv1.CommitmentOrder // by the create's or the resize's request id
	list   []*phronv1.CommitmentOrder          // every order, oldest first
	// pending is the size the Server takes when the order of a resize is COMPLETED, by order id.
	pending map[string]*phronv1.ServerSize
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

// addedSize is what a resize adds to a Server of the size have: each figure that grows, by how much. A shrink adds nothing.
func addedSize(have, want *phronv1.ServerSize) *phronv1.ServerSize {
	return &phronv1.ServerSize{
		Tier:      want.GetTier(),
		Vcpus:     max(want.GetVcpus()-have.GetVcpus(), 0),
		MemoryGib: max(want.GetMemoryGib()-have.GetMemoryGib(), 0),
		DiskGib:   max(want.GetDiskGib()-have.GetDiskGib(), 0),
	}
}

// coverageOfAdded is the coverage a resize's quote answers: nothing when the resize adds nothing, else each resource with
// what it adds, covered when held commitments cover it.
func (c *fakeCommitments) coverageOfAdded(added *phronv1.ServerSize) []*phronv1.ServerCommitmentCoverage {
	if added.GetVcpus() == 0 && added.GetMemoryGib() == 0 && added.GetDiskGib() == 0 {
		return nil
	}
	var out []*phronv1.ServerCommitmentCoverage
	for _, r := range []struct {
		resource string
		units    int32
	}{{"vcpu", added.GetVcpus()}, {"memory", added.GetMemoryGib()}, {"disk", added.GetDiskGib()}} {
		units := strconv.Itoa(int(r.units))
		line := &phronv1.ServerCommitmentCoverage{Resource: r.resource, UnitsPerHour: units, Covered: "0", Uncovered: units}
		if r.units == 0 || c.covered || c.coveredResources[r.resource] {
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
	if f.commit.noWallet {
		return connect.NewResponse(&phronv1.QuoteServerCommitmentResponse{}), nil
	}
	// A resize (server_id set) is quoted for what it adds to the Server; the Server's Location and Workspace are its own.
	size, coverage := m.GetSize(), fakeCoverage(m.GetSize(), f.commit.covered)
	if m.GetServerId() != "" {
		s, ok := f.servers[m.GetServerId()]
		if !ok {
			return nil, connect.NewError(connect.CodeNotFound, errFake)
		}
		size = addedSize(s.GetSize(), m.GetSize())
		coverage = f.commit.coverageOfAdded(size)
	}
	res := &phronv1.QuoteServerCommitmentResponse{
		Currency:    "EUR",
		OrderedSale: true,
		MayPurchase: !f.commit.cannotBuy,
		Coverage:    coverage,
	}
	if f.commit.cannotBuy {
		return connect.NewResponse(res), nil
	}
	res.Offers = f.commit.offers
	if m.GetOfferKey() == "" || len(uncoveredResources(coverage)) == 0 {
		return connect.NewResponse(res), nil
	}
	for _, o := range f.commit.offers {
		if o.GetKey() == m.GetOfferKey() {
			res.Preview = &phronv1.ServerCommitmentPreview{
				OfferKey:  o.GetKey(),
				TermHours: o.GetTermHours(),
				Lines:     fakeLines(size),
				Total:     &phronv1.CommitmentMoney{MinorUnits: f.commit.total, Currency: "EUR"},
			}
			if f.commit.priceMovesAfterPreview {
				f.commit.total++
			}
		}
	}
	return connect.NewResponse(res), nil
}

// GetCommitmentOrder reads an order by its id, or the newest order of a Server. An order that is final stays as it is.
func (f *fakeServerService) GetCommitmentOrder(_ context.Context, req *connect.Request[phronv1.GetCommitmentOrderRequest]) (*connect.Response[phronv1.GetCommitmentOrderResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &f.commit
	var o *phronv1.CommitmentOrder
	if id := req.Msg.GetServerId(); id != "" {
		for _, l := range c.list {
			if l.GetServerId() == id {
				o = l
			}
		}
		if o == nil {
			return connect.NewResponse(&phronv1.GetCommitmentOrderResponse{}), nil
		}
	} else if o = c.orders[req.Msg.GetOrderId()]; o == nil {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if c.reads == nil {
		c.reads = map[string]int{}
	}
	c.reads[o.Id]++
	if commitmentOrderFinal(o) {
		return connect.NewResponse(&phronv1.GetCommitmentOrderResponse{Order: o}), nil
	}
	steps := c.steps
	if len(steps) == 0 {
		steps = []phronv1.CommitmentOrderState{phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_CHANGING, phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED}
	}
	o.State = steps[min(c.reads[o.Id], len(steps))-1]
	if o.State == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED {
		o.Reason, o.TermsChanged = c.reason, c.termsChanged
	}
	// A resize takes its new size when its order is COMPLETED, and keeps the old one when it is REFUSED.
	if size, ok := c.pending[o.Id]; ok && o.State == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED {
		if s, found := f.servers[o.ServerId]; found {
			s.Size = size
		}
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

// newOrder records an order that reads as steps say, from BUYING.
func (c *fakeCommitments) newOrder(kind phronv1.CommitmentOrderKind, requestID, serverID string, total *phronv1.CommitmentMoney) *phronv1.CommitmentOrder {
	if c.orders == nil {
		c.orders, c.byKey, c.pending = map[string]*phronv1.CommitmentOrder{}, map[string]*phronv1.CommitmentOrder{}, map[string]*phronv1.ServerSize{}
	}
	o := &phronv1.CommitmentOrder{
		Id:        "ord-" + strconv.Itoa(len(c.orders)+1),
		Kind:      kind,
		State:     phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_BUYING,
		RequestId: requestID,
		ServerId:  serverID,
		Total:     total,
	}
	c.orders[o.Id], c.byKey[requestID] = o, o
	c.list = append(c.list, o)
	return o
}

// orderFor is the order a create that carries a commitment makes for its Server: BUYING, and then as steps say.
func (c *fakeCommitments) orderFor(m *phronv1.CreateServerRequest, s *phronv1.Server) *phronv1.CommitmentOrder {
	if m.GetCommitment() == nil {
		return nil
	}
	return c.newOrder(phronv1.CommitmentOrderKind_COMMITMENT_ORDER_KIND_SERVER_CREATE, m.GetRequestId(), s.GetId(), m.GetCommitment().GetExpectedTotal())
}

// onResize answers a ResizeServer the API refuses before it changes anything, or makes the order of a resize that carries a
// commitment. It returns the order (nil for a resize with none) and the error the API answers. A REFUSED order means
// nothing is resized. A pending order's Server takes its new size when the order is COMPLETED.
func (c *fakeCommitments) onResize(m *phronv1.ResizeServerRequest, s *phronv1.Server) (*phronv1.CommitmentOrder, error) {
	if c.unavailableResizes > 0 {
		c.unavailableResizes--
		c.resizeKeys = append(c.resizeKeys, m.GetCommitment().GetRequestId())
		return nil, connect.NewError(connect.CodeUnavailable, errFake)
	}
	added := addedSize(s.GetSize(), m.GetSize())
	choice := m.GetCommitment()
	if choice == nil {
		// A resize that adds Lite usage no commitment covers needs one.
		if s.GetSize().GetTier() == phronv1.ServerTier_SERVER_TIER_LITE && len(uncoveredResources(c.coverageOfAdded(added))) > 0 {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errFake)
		}
		return nil, nil
	}
	c.resizeKeys = append(c.resizeKeys, choice.GetRequestId())
	if choice.GetRequestId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("commitment.request_id: a resize's commitment needs a request id"))
	}
	if o, ok := c.byKey[choice.GetRequestId()]; ok {
		return o, nil
	}
	changed := !c.termsMatch(choice, added)
	if changed || c.refuseAtResize {
		o := &phronv1.CommitmentOrder{
			Kind:         phronv1.CommitmentOrderKind_COMMITMENT_ORDER_KIND_SERVER_RESIZE,
			State:        phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED,
			RequestId:    choice.GetRequestId(),
			Reason:       c.reason,
			TermsChanged: changed || c.termsChanged,
		}
		if changed && o.Reason == "" {
			o.Reason = "The price changed after it was quoted."
		}
		return o, nil
	}
	o := c.newOrder(phronv1.CommitmentOrderKind_COMMITMENT_ORDER_KIND_SERVER_RESIZE, choice.GetRequestId(), s.GetId(), choice.GetExpectedTotal())
	c.pending[o.Id] = m.GetSize()
	return o, nil
}

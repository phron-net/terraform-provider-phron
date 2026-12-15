package provider

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// A Server created with a commitment. The commitment is quoted first and sent with the create exactly as quoted; the
// create and the purchase are then one operation that ends in COMPLETED (the Server exists and the commitment is held)
// or REFUSED (nothing was created and nothing is charged). The commitment is set at creation only.

// commitmentTimeout bounds the wait for a create's commitment order to be final. Variable so the unit tests can shrink it.
var commitmentTimeout = 15 * time.Minute

// hoursPerYear is the API's year of prepaid term: 365 days.
const hoursPerYear = 8760

// commitmentTermHours is the prepaid term of a commitment of that many months, in the hours the API's offers state.
func commitmentTermHours(months int64) int32 { return int32(months * hoursPerYear / 12) }

// commitmentOfferPrefix starts the key of every offer sold with a Server of the tier: Lite has offers of its own.
func commitmentOfferPrefix(tier phronv1.ServerTier) string {
	if tier == phronv1.ServerTier_SERVER_TIER_LITE {
		return "lite-server-"
	}
	return "server-"
}

// pickCommitmentOffer is the offer for the tier whose term is that many months.
func pickCommitmentOffer(offers []*phronv1.ServerCommitmentOffer, tier phronv1.ServerTier, months int64) (*phronv1.ServerCommitmentOffer, error) {
	prefix, hours := commitmentOfferPrefix(tier), commitmentTermHours(months)
	for _, o := range offers {
		if strings.HasPrefix(o.GetKey(), prefix) && o.GetTermHours() == hours {
			return o, nil
		}
	}
	return nil, fmt.Errorf("no commitment of %d months is on sale for this size yet", months)
}

// uncoveredResources are the resources of a quote with something uncovered: units that no commitment the Organization
// holds covers. A figure that cannot be read counts as uncovered.
func uncoveredResources(coverage []*phronv1.ServerCommitmentCoverage) []*phronv1.ServerCommitmentCoverage {
	var out []*phronv1.ServerCommitmentCoverage
	for _, c := range coverage {
		if u, err := strconv.ParseFloat(strings.TrimSpace(c.GetUncovered()), 64); err != nil || u > 0 {
			out = append(out, c)
		}
	}
	return out
}

// commitmentsCover reports whether the Organization's commitments already cover everything the quote asked about: no
// resource has anything uncovered. A quote with no coverage (no Wallet pays yet) covers nothing.
func commitmentsCover(coverage []*phronv1.ServerCommitmentCoverage) bool {
	return len(coverage) > 0 && len(uncoveredResources(coverage)) == 0
}

// errCannotBuyCommitment is the API's own words for a caller whose Role does not allow buying a commitment, as the console
// shows them. It names no Role: the caller is told to ask an Admin of its Organization.
var errCannotBuyCommitment = errors.New("Your role does not allow buying a commitment. Ask an Admin of your Organization.")

// errNoBillingAccount is the API's words for an Organization that no Wallet pays for yet: nothing can be bought for it,
// whatever the caller's Role allows.
var errNoBillingAccount = errors.New("This Organization has no billing account yet.")

func (r *serverResource) quoteCommitmentCall(ctx context.Context, req *phronv1.QuoteServerCommitmentRequest) (*phronv1.QuoteServerCommitmentResponse, error) {
	var out *phronv1.QuoteServerCommitmentResponse
	// A quote writes nothing, so a repeat after an Unavailable is safe.
	err := retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.QuoteServerCommitment(ctx, connect.NewRequest(req))
		if err != nil {
			return err
		}
		out = res.Msg
		return nil
	})
	return out, err
}

// commitmentQuote is what the quotes of a commitment for one size answer: what no commitment covers and, when the caller
// may buy and something is uncovered, the offer of the term and the preview of buying it.
type commitmentQuote struct {
	// nothingToBuy is true when the Organization's commitments cover everything the quote asked about.
	nothingToBuy bool
	// uncovered are the resources with something no commitment covers.
	uncovered   []*phronv1.ServerCommitmentCoverage
	mayPurchase bool
	// noBillingAccount is true when the quote of a new Server has no coverage at all: the API answers so when no Wallet pays
	// for the Workspace yet, and then also says the caller may not buy, which is not about its Role.
	noBillingAccount bool
	// offer is the offer of the term, or offerErr says none is on sale. Both are unset when the caller may not buy or
	// months is 0.
	offer    *phronv1.ServerCommitmentOffer
	offerErr error
	// preview is the preview of buying the offer; nil when the offer cannot be bought for this size right now.
	preview *phronv1.ServerCommitmentPreview
}

// quoteCommitmentTerm asks for the coverage of req and, when something is uncovered and the caller may buy a commitment of
// that many months, for the offer of the term and then the preview of that offer (the preview comes with the offer it is
// of). A quote with no coverage at all means nothing is added by a resize (emptyIsCovered), and covers nothing for a new Server.
func (r *serverResource) quoteCommitmentTerm(ctx context.Context, req *phronv1.QuoteServerCommitmentRequest, months int64, emptyIsCovered bool) (*commitmentQuote, error) {
	res, err := r.quoteCommitmentCall(ctx, req)
	if err != nil {
		return nil, err
	}
	q := &commitmentQuote{uncovered: uncoveredResources(res.GetCoverage()), mayPurchase: res.GetMayPurchase()}
	q.noBillingAccount = !emptyIsCovered && len(res.GetCoverage()) == 0
	q.nothingToBuy = commitmentsCover(res.GetCoverage()) || (emptyIsCovered && len(res.GetCoverage()) == 0)
	if q.nothingToBuy || !q.mayPurchase || months <= 0 {
		return q, nil
	}
	if q.offer, q.offerErr = pickCommitmentOffer(res.GetOffers(), req.GetSize().GetTier(), months); q.offerErr != nil {
		return q, nil
	}
	req.OfferKey = q.offer.GetKey()
	if res, err = r.quoteCommitmentCall(ctx, req); err != nil {
		return nil, err
	}
	q.preview = res.GetPreview()
	return q, nil
}

// choice is the commitment a create or a resize sends: the offer, its version, the preview's total and its lines, unchanged.
func (q *commitmentQuote) choice() *phronv1.ServerCommitmentChoice {
	return &phronv1.ServerCommitmentChoice{
		OfferKey:      q.offer.GetKey(),
		OfferVersion:  q.offer.GetVersion(),
		ExpectedTotal: q.preview.GetTotal(),
		Lines:         q.preview.GetLines(),
	}
}

// quoteCommitment quotes the commitment of m.Commitment months for the Server m describes and returns what the create
// sends. It returns nil when the Organization's commitments already cover the Server, so nothing is bought.
func (r *serverResource) quoteCommitment(ctx context.Context, m *serverModel, size *phronv1.ServerSize) (*phronv1.ServerCommitmentChoice, error) {
	months := m.Commitment.ValueInt64()
	q, err := r.quoteCommitmentTerm(ctx, &phronv1.QuoteServerCommitmentRequest{
		WorkspaceId: m.WorkspaceID.ValueString(),
		Location:    m.Location.ValueString(),
		SeriesCode:  m.SeriesCode.ValueString(),
		Size:        size,
		OrderedSale: true,
	}, months, false)
	if err != nil {
		return nil, err
	}
	switch {
	case q.nothingToBuy:
		return nil, nil
	case q.noBillingAccount:
		return nil, errNoBillingAccount
	case !q.mayPurchase:
		return nil, errCannotBuyCommitment
	case q.offerErr != nil:
		return nil, q.offerErr
	case q.preview == nil:
		return nil, fmt.Errorf("the commitment of %d months cannot be bought for this size right now", months)
	}
	return q.choice(), nil
}

// A Lite Server's resize that adds usage no commitment covers buys a commitment of the Server's term for the added units,
// ordered with the resize like a create's: quoted first and sent as quoted, then one order that ends in COMPLETED (the
// Server has its new size and the commitment is held) or REFUSED (nothing was resized and nothing is charged).

// resizeGrowsLite reports whether plan adds vCPUs, memory or disk to a Lite Server the state holds, by a resize in place:
// the one change that can need a commitment. A shrink, another tier (the Server is replaced), a change of series (a move
// that takes no commitment) and a size still unknown are not.
func resizeGrowsLite(plan, prior *serverModel) bool {
	if plan.Tier.IsUnknown() || plan.VCPUs.IsUnknown() || plan.MemoryGiB.IsUnknown() || plan.DiskGiB.IsUnknown() {
		return false
	}
	if !strings.EqualFold(plan.Tier.ValueString(), "lite") || !strings.EqualFold(prior.Tier.ValueString(), "lite") || seriesTarget(plan, prior) != "" {
		return false
	}
	return plan.VCPUs.ValueInt64() > prior.VCPUs.ValueInt64() ||
		plan.MemoryGiB.ValueInt64() > prior.MemoryGiB.ValueInt64() ||
		plan.DiskGiB.ValueInt64() > prior.DiskGiB.ValueInt64()
}

// seriesTarget is the series the plan moves the Server to, or "" when it stays where it is.
func seriesTarget(plan, prior *serverModel) string {
	if target := plan.SeriesCode.ValueString(); target != "" && target != prior.SeriesCode.ValueString() {
		return target
	}
	return ""
}

// resizeQuoteRequest asks what a resize of the Server to size adds that no commitment covers. The API reads the Server's
// Workspace, Location and current size from the Server.
func resizeQuoteRequest(serverID string, size *phronv1.ServerSize) *phronv1.QuoteServerCommitmentRequest {
	return &phronv1.QuoteServerCommitmentRequest{ServerId: serverID, Size: size, OrderedSale: true}
}

// addedUnits says in words what the quote's uncovered resources are: "2 vCPUs, 16 GiB of memory and 20 GiB of disk".
func addedUnits(uncovered []*phronv1.ServerCommitmentCoverage) string {
	words := make([]string, 0, len(uncovered))
	for _, c := range uncovered {
		units := strings.TrimSpace(c.GetUncovered())
		switch c.GetResource() {
		case "vcpu":
			if units == "1" {
				words = append(words, "1 vCPU")
			} else {
				words = append(words, units+" vCPUs")
			}
		case "memory":
			words = append(words, units+" GiB of memory")
		case "disk":
			words = append(words, units+" GiB of disk")
		default:
			words = append(words, units+" units of "+c.GetResource())
		}
	}
	switch len(words) {
	case 0:
		return "usage"
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// formatMoney renders an amount in minor units with two decimals and its currency, as the rest of the provider's amounts.
func formatMoney(m *phronv1.CommitmentMoney) string {
	units, sign := m.GetMinorUnits(), ""
	if units < 0 {
		units, sign = -units, "-"
	}
	return fmt.Sprintf("%s%d.%02d %s", sign, units/100, units%100, m.GetCurrency())
}

// needsCommitmentError is the error of a resize that adds usage no commitment covers when the configuration names no
// commitment to buy it with.
func needsCommitmentError(uncovered []*phronv1.ServerCommitmentCoverage) (summary, detail string) {
	return "The resize adds usage that no commitment covers",
		fmt.Sprintf("The new size adds %s that the Organization's commitments do not cover. A commitment is needed to buy them, and the configuration sets none. Set commitment to the term the Server was bought with (18 or 36 months), or keep the Server's size.", addedUnits(uncovered))
}

// planLiteResize shows, when the plan is made, what a resize of a Lite Server buys. It quotes the commitment (a quote writes
// nothing). When the new size adds usage no commitment covers and the configuration has no commitment, the plan fails: the
// apply could not buy them. With a commitment, the plan warns what is bought and for how much; with nothing uncovered it says nothing.
// A quote that cannot be made or a purchase that cannot be made now are warnings, since the apply asks again.
func (r *serverResource) planLiteResize(ctx context.Context, diags *diag.Diagnostics, plan, prior *serverModel) {
	if r.clients == nil || plan.Commitment.IsUnknown() || replacesServer(plan, prior) || !resizeGrowsLite(plan, prior) {
		return
	}
	size, err := plan.size()
	if err != nil {
		return
	}
	months := plan.Commitment.ValueInt64()
	q, err := r.quoteCommitmentTerm(ctx, resizeQuoteRequest(prior.ID.ValueString(), size), months, true)
	if err != nil {
		diags.AddAttributeWarning(path.Root("commitment"), "The commitments could not be checked",
			"Whether the new size adds usage that no commitment covers could not be read ("+describe(err)+"). The apply asks again and buys a commitment for the added usage if one is needed.")
		return
	}
	if q.nothingToBuy {
		return
	}
	added := addedUnits(q.uncovered)
	switch {
	case plan.Commitment.IsNull():
		summary, detail := needsCommitmentError(q.uncovered)
		diags.AddAttributeError(path.Root("commitment"), summary, detail)
	case !q.mayPurchase:
		diags.AddAttributeWarning(path.Root("commitment"), "The resize cannot buy its commitment",
			fmt.Sprintf("The new size adds %s that no commitment covers, and applying it buys a commitment of %d months for them. %s", added, months, errCannotBuyCommitment.Error()))
	case q.offerErr != nil:
		diags.AddAttributeWarning(path.Root("commitment"), "The resize cannot buy its commitment",
			fmt.Sprintf("The new size adds %s that no commitment covers, and %s, so the apply would fail.", added, q.offerErr))
	case q.preview == nil:
		diags.AddAttributeWarning(path.Root("commitment"), "The resize cannot buy its commitment",
			fmt.Sprintf("The new size adds %s that no commitment covers, and the commitment of %d months cannot be bought for them right now, so the apply would fail.", added, months))
	default:
		diags.AddAttributeWarning(path.Root("commitment"), "This resize buys a commitment",
			fmt.Sprintf("The new size adds %s that the Organization's commitments do not cover. Applying it buys a commitment of %d months for them, paid up front: %s, tax included. "+
				"The apply asks for the price again and buys at the price quoted then, so the amount can differ when the price changed after this plan. The commitment keeps running when the Server is made smaller or deleted later.",
				added, months, formatMoney(q.preview.GetTotal())))
	}
}

// commitmentForResize quotes the commitment a resize to c.size buys, when the apply is made, and returns what the resize
// sends. It returns nil when the Organization's commitments cover what the resize adds, so the resize buys nothing. The
// state may have moved since the plan, so everything is quoted again; and a Server whose newest order is still being
// carried out buys nothing now, so a repeated apply never buys a second commitment.
func (r *serverResource) commitmentForResize(ctx context.Context, serverID string, c serverChange, diags *diag.Diagnostics) (*phronv1.ServerCommitmentChoice, error) {
	q, err := r.quoteCommitmentTerm(ctx, resizeQuoteRequest(serverID, c.size), c.commitmentMonths, true)
	if err != nil {
		return nil, err
	}
	switch {
	case q.nothingToBuy:
		if c.commitmentMonths > 0 {
			diags.AddWarning("No new commitment was bought", fmt.Sprintf("The commitments the Organization holds already cover what this resize adds, so the commitment of %d months was not bought.", c.commitmentMonths))
		}
		return nil, nil
	case c.commitmentMonths <= 0:
		summary, detail := needsCommitmentError(q.uncovered)
		return nil, errors.New(summary + ". " + detail)
	case !q.mayPurchase:
		return nil, errCannotBuyCommitment
	case q.offerErr != nil:
		return nil, q.offerErr
	case q.preview == nil:
		return nil, fmt.Errorf("the commitment of %d months cannot be bought for this resize right now", c.commitmentMonths)
	}
	res, err := r.clients.Server.GetCommitmentOrder(ctx, connect.NewRequest(&phronv1.GetCommitmentOrderRequest{ServerId: serverID}))
	if err != nil {
		return nil, err
	}
	if open := res.Msg.GetOrder(); open != nil && !commitmentOrderFinal(open) {
		return nil, fmt.Errorf("Server %s has a commitment order that is still being carried out (order %s, %s), so this resize buys nothing now. Wait until the order is completed or refused, then apply again",
			serverID, open.GetId(), enumWord("COMMITMENT_ORDER_STATE_", open.GetState().String()))
	}
	// A resize's key is made by the client for this attempt and sent again unchanged by a repeat of it.
	requestID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	choice := q.choice()
	choice.RequestId = requestID
	return choice, nil
}

func commitmentOrderFinal(o *phronv1.CommitmentOrder) bool {
	return o.GetState() == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED ||
		o.GetState() == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED
}

// waitCommitmentOrder reads the order every poll interval until it is COMPLETED or REFUSED, or commitmentTimeout passes.
// The last answer is returned also when the wait fails.
func (r *serverResource) waitCommitmentOrder(ctx context.Context, order *phronv1.CommitmentOrder) (*phronv1.CommitmentOrder, error) {
	if commitmentOrderFinal(order) {
		return order, nil
	}
	if order.GetId() == "" {
		return order, errors.New("the API gave a commitment order with no id that is not final")
	}
	last, err := awaitState(ctx, "the commitment order to finish", commitmentTimeout,
		func(ctx context.Context) (*phronv1.CommitmentOrder, error) {
			res, err := r.clients.Server.GetCommitmentOrder(ctx, connect.NewRequest(&phronv1.GetCommitmentOrderRequest{OrderId: order.GetId()}))
			if err != nil {
				return nil, err
			}
			if res.Msg.GetOrder() == nil {
				return nil, errNotFound("commitment order " + order.GetId())
			}
			return res.Msg.GetOrder(), nil
		},
		func(o *phronv1.CommitmentOrder) (bool, error) { return commitmentOrderFinal(o), nil })
	if last == nil {
		last = order
	}
	return last, err
}

// commitmentRefusal is the error of a refused order: why, what it means for the Server and what to do when the price or
// the terms changed after they were quoted.
func commitmentRefusal(o *phronv1.CommitmentOrder) error {
	msg := refusalSentence(o, "no Server was created and nothing was charged")
	if o.GetServerId() != "" {
		msg += " Server " + o.GetServerId() + " did not build; it stays listed as failed and is not billed."
	}
	return errors.New(msg)
}

// resizeRefusal is the error of a resize whose order was refused: why, that the Server keeps its size and nothing was
// charged, and what to do when the price or the terms changed after they were quoted.
func resizeRefusal(o *phronv1.CommitmentOrder, serverID string) error {
	return errors.New(refusalSentence(o, "Server "+serverID+" was not resized and nothing was charged"))
}

// refusalSentence says that the commitment was refused, so consequence, which order and why; and, when the price or the
// terms changed after they were quoted, to apply again.
func refusalSentence(o *phronv1.CommitmentOrder, consequence string) string {
	reason := strings.TrimRight(strings.TrimSpace(o.GetReason()), ".")
	if reason == "" {
		reason = "the API gave no reason"
	}
	msg := "the commitment was refused, so " + consequence
	if o.GetId() != "" {
		msg += " (order " + o.GetId() + ")"
	}
	msg += ": " + reason + "."
	if o.GetTermsChanged() {
		msg += " The price or the terms changed after they were quoted: run the apply again so the new terms are quoted."
	}
	return msg
}

// resizePending is the error of a resize whose order is not final when the wait ends. The state holds the Server as the
// API reports it now (an update that fails saves what the API says), and an apply is refused while the order is open
// (commitmentForResize), so the error names the Server and the order and says how to settle the state.
func resizePending(o *phronv1.CommitmentOrder, serverID string, cause error) error {
	const settle = "Phron keeps carrying the order out until it is completed or refused. The state holds the Server as Phron reports it now. " +
		"Refresh it with terraform apply -refresh-only once the order is final: when it was completed the Server has its new size and nothing is left to apply, " +
		"and when it was refused the plan shows the resize again. An apply is refused while the order is open, so no second commitment is bought."
	if cause != nil && !errors.Is(cause, errWaitTimedOut) {
		return fmt.Errorf("reading commitment order %s of Server %s failed, so the resize is not confirmed: %s. %s", o.GetId(), serverID, describe(cause), settle)
	}
	return fmt.Errorf("commitment order %s of Server %s was still %s after %s, so the resize is not confirmed. %s",
		o.GetId(), serverID, enumWord("COMMITMENT_ORDER_STATE_", o.GetState().String()), commitmentTimeout, settle)
}

// settleResizeOrder waits until the order of a resize is final: COMPLETED is success, REFUSED an error that leaves the
// Server as it was, and an order still open when the wait ends an error that says so.
func (r *serverResource) settleResizeOrder(ctx context.Context, serverID string, order *phronv1.CommitmentOrder) error {
	final, err := r.waitCommitmentOrder(ctx, order)
	switch {
	case final.GetState() == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED:
		return resizeRefusal(final, serverID)
	case err != nil || final.GetState() != phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED:
		return resizePending(final, serverID, err)
	}
	return nil
}

// commitmentPending is the error of an order that is not final when the wait ends. The Server is recorded in the state,
// as for any create that does not finish, so the error names it and the order.
func commitmentPending(o *phronv1.CommitmentOrder, serverID string, cause error) error {
	if cause != nil && !errors.Is(cause, errWaitTimedOut) {
		return fmt.Errorf("reading commitment order %s of Server %s failed, so the create is not confirmed (the Server is recorded in the state as tainted; check it before the next apply replaces it): %s", o.GetId(), serverID, describe(cause))
	}
	return fmt.Errorf("commitment order %s of Server %s was still %s after %s, so the create is not confirmed. "+
		"Phron keeps carrying the order out until it is completed or refused. The Server is recorded in the state as tainted, and the next apply would replace it: "+
		"when the Server is running and its commitment is held, run terraform untaint on it to keep it",
		o.GetId(), serverID, enumWord("COMMITMENT_ORDER_STATE_", o.GetState().String()), commitmentTimeout)
}

// settleCommitmentOrder waits until the order of a create is final and returns the Server it made. A refused order leaves
// no Server in m (nothing was created, or a Server that failed to build stays listed outside the state and unbilled), so
// the apply saves none. A wait that ends with the order pending keeps the Server in m, which records it.
func (r *serverResource) settleCommitmentOrder(ctx context.Context, m *serverModel, created *phronv1.Server, order *phronv1.CommitmentOrder) (*phronv1.Server, error) {
	final, err := r.waitCommitmentOrder(ctx, order)
	if final.GetState() == phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_REFUSED {
		m.ID, m.State, m.Power = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
		return nil, commitmentRefusal(final)
	}
	serverID := created.GetId()
	if serverID == "" {
		serverID = final.GetServerId()
	}
	if err != nil || final.GetState() != phronv1.CommitmentOrderState_COMMITMENT_ORDER_STATE_COMPLETED {
		return created, commitmentPending(final, serverID, err)
	}
	if created == nil {
		s, err := getServer(ctx, r.clients, serverID)
		if err != nil {
			return nil, err
		}
		applyServer(ctx, m, s, false)
		created = s
	}
	return created, nil
}

// A change of one of these attributes replaces the Server: they are the attributes of the schema with a RequiresReplace
// plan modifier (a test keeps the two in step). A commitment that differs while the Server is replaced anyway changes
// nothing on an existing Server: the new Server buys its own.
var serverReplaceAttributes = []struct {
	name  string
	value func(*serverModel) attr.Value
	// unlessImported: a state with no value (an imported Server) is not replaced when the configuration gives it one.
	unlessImported bool
}{
	{"name", func(m *serverModel) attr.Value { return m.Name }, false},
	{"operating_system_id", func(m *serverModel) attr.Value { return m.OperatingSystemID }, false},
	{"custom_operating_system_id", func(m *serverModel) attr.Value { return m.CustomOSID }, false},
	{"firmware", func(m *serverModel) attr.Value { return m.Firmware }, false},
	{"tpm", func(m *serverModel) attr.Value { return m.TPM }, false},
	{"ssh_key_ids", func(m *serverModel) attr.Value { return m.SSHKeyIDs }, false},
	{"private_network_ids", func(m *serverModel) attr.Value { return m.PrivateNetworkIDs }, false},
	{"location", func(m *serverModel) attr.Value { return m.Location }, false},
	{"workspace_id", func(m *serverModel) attr.Value { return m.WorkspaceID }, false},
	{"tier", func(m *serverModel) attr.Value { return m.Tier }, false},
	{"user_data", func(m *serverModel) attr.Value { return m.UserData }, true},
	{"restore_from_disk_backup_id", func(m *serverModel) attr.Value { return m.RestoreFromDiskBackupID }, true},
}

// replacesServer reports whether the plan replaces the Server the state holds.
func replacesServer(plan, prior *serverModel) bool {
	for _, a := range serverReplaceAttributes {
		want, have := a.value(plan), a.value(prior)
		if want.Equal(have) || (a.unlessImported && have.IsNull()) {
			continue
		}
		return true
	}
	return false
}

func monthsWord(c types.Int64) string {
	if c.IsNull() {
		return "not set"
	}
	return fmt.Sprintf("%d months", c.ValueInt64())
}

// planCommitmentChange refuses, when the plan is made, a commitment that differs between the configuration and the
// Server the state holds. A commitment is bought when a Server is created and not afterwards, and no change of it replaces
// the Server: a replacement deletes the Server while its commitment keeps running. A plan that replaces the Server for
// another reason carries the commitment to the new Server, which buys it. A Server created without a commitment never gets
// one: adding it is refused like any other change.
func planCommitmentChange(diags *diag.Diagnostics, plan, prior *serverModel) {
	if plan.Commitment.IsUnknown() || plan.Commitment.Equal(prior.Commitment) || replacesServer(plan, prior) {
		return
	}
	restore := "Set commitment back to " + monthsWord(prior.Commitment)
	if prior.Commitment.IsNull() {
		restore = "Remove commitment from the configuration"
	}
	diags.AddAttributeError(path.Root("commitment"), "A commitment is set at creation only",
		fmt.Sprintf("The Server's commitment is %s and the configuration says %s. A commitment is bought with the Server when it is created. It cannot be added, changed or removed on an existing Server, and changing it does not replace the Server, because a commitment keeps running when its Server is deleted. %s.",
			monthsWord(prior.Commitment), monthsWord(plan.Commitment), restore))
}

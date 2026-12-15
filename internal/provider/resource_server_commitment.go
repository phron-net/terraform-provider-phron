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

// commitmentsCover reports whether the Organization's commitments already cover everything the quote asked about: no
// resource has anything uncovered. A quote with no coverage (no Wallet pays yet) covers nothing.
func commitmentsCover(coverage []*phronv1.ServerCommitmentCoverage) bool {
	if len(coverage) == 0 {
		return false
	}
	for _, c := range coverage {
		if u, err := strconv.ParseFloat(strings.TrimSpace(c.GetUncovered()), 64); err != nil || u > 0 {
			return false
		}
	}
	return true
}

var errCannotBuyCommitment = errors.New("Your role does not allow buying a commitment. Buying one needs an API client whose Role manages billing, in an Organization that has a billing account.")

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

// quoteCommitment quotes the commitment of m.Commitment months for the Server m describes and returns what the create
// sends: the offer, its version, the preview's total and its lines, unchanged. It returns nil when the Organization's
// commitments already cover the Server, so nothing is bought.
func (r *serverResource) quoteCommitment(ctx context.Context, m *serverModel, size *phronv1.ServerSize) (*phronv1.ServerCommitmentChoice, error) {
	months := m.Commitment.ValueInt64()
	req := &phronv1.QuoteServerCommitmentRequest{
		WorkspaceId: m.WorkspaceID.ValueString(),
		Location:    m.Location.ValueString(),
		SeriesCode:  m.SeriesCode.ValueString(),
		Size:        size,
		OrderedSale: true,
	}
	res, err := r.quoteCommitmentCall(ctx, req)
	if err != nil {
		return nil, err
	}
	if commitmentsCover(res.GetCoverage()) {
		return nil, nil
	}
	if !res.GetMayPurchase() {
		return nil, errCannotBuyCommitment
	}
	offer, err := pickCommitmentOffer(res.GetOffers(), size.GetTier(), months)
	if err != nil {
		return nil, err
	}
	// The preview comes with the offer it is of.
	req.OfferKey = offer.GetKey()
	res, err = r.quoteCommitmentCall(ctx, req)
	if err != nil {
		return nil, err
	}
	preview := res.GetPreview()
	if preview == nil {
		return nil, fmt.Errorf("the commitment of %d months cannot be bought for this size right now", months)
	}
	return &phronv1.ServerCommitmentChoice{
		OfferKey:      offer.GetKey(),
		OfferVersion:  offer.GetVersion(),
		ExpectedTotal: preview.GetTotal(),
		Lines:         preview.GetLines(),
	}, nil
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
	reason := strings.TrimRight(strings.TrimSpace(o.GetReason()), ".")
	if reason == "" {
		reason = "the API gave no reason"
	}
	msg := "the commitment was refused, so no Server was created and nothing was charged"
	if o.GetId() != "" {
		msg += " (order " + o.GetId() + ")"
	}
	msg += ": " + reason + "."
	if o.GetTermsChanged() {
		msg += " The price or the terms changed after they were quoted: run the apply again so the new terms are quoted."
	}
	if o.GetServerId() != "" {
		msg += " Server " + o.GetServerId() + " did not build; it stays listed as failed and is not billed."
	}
	return errors.New(msg)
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
// another reason carries the commitment to the new Server, which buys it.
//
// An existing Lite Server whose state holds no commitment (imported, or created before a Lite Server needed one) may be
// given the value it was bought with: a Lite Server's configuration must name its commitment, so refusing it would leave
// that Server with no configuration that plans. The value is only recorded; nothing is bought.
func planCommitmentChange(diags *diag.Diagnostics, plan, prior *serverModel) {
	if plan.Commitment.IsUnknown() || plan.Commitment.Equal(prior.Commitment) || replacesServer(plan, prior) {
		return
	}
	if prior.Commitment.IsNull() && strings.EqualFold(plan.Tier.ValueString(), "lite") {
		diags.AddAttributeWarning(path.Root("commitment"), "The commitment is only recorded",
			fmt.Sprintf("The Server exists, so the commitment of %s is recorded in the state and nothing is bought.", monthsWord(plan.Commitment)))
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

package provider

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/diag"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// An in-place change of a Server is planned first, from the plan and the prior state alone (planServerChange), and then
// run (runServerChange). Every value the calls send is taken before any call runs, so the order of the calls is the only
// thing the runner decides.

// serverChange is every call an in-place change makes, in the order they run.
type serverChange struct {
	// attachments are UpdatePrivateNetworkAttachment calls, one per Private Network whose allowed addresses or boot URL
	// change.
	attachments []attachmentChange
	// detachMedia and attachMedia are the installer images to detach, then to attach (detaching first lets a swap of
	// the two slots fit).
	detachMedia, attachMedia []string
	// series, when set, moves the Server to that series (with the configured size) before any resize.
	series string
	// resize, when set, is a ResizeServer after the series change.
	resize *phronv1.ResizeServerRequest
	// size is the configured size, sent with a series change and checked by its quote first.
	size *phronv1.ServerSize
	// wantPrefix is the configured own_prefix; prefixChanged and uplinkChanged say what the resize changes.
	wantPrefix, prefixChanged, uplinkChanged bool
	// wantUplink is the configured uplink tier, for the warning when 10gbps is not set up yet.
	wantUplink string
	// backups, when set, enrols the Server in scheduled disk backups (true) or unenrols it (false).
	backups *bool
	// reverseDNS, when set, is the IPv6 reverse DNS name to set ("" removes it).
	reverseDNS *string
	// growsLite is set when the resize adds vCPUs, memory or disk to a Lite Server: the added usage may need a
	// commitment, bought with the resize for commitmentMonths months (0 when the configuration sets none).
	growsLite        bool
	commitmentMonths int64
}

// attachmentChange is one UpdatePrivateNetworkAttachment. The call replaces the network's allowed addresses whole, so it
// always carries the plan's list; bootURL is set only when the boot URL changes ("" removes it).
type attachmentChange struct {
	network string
	allowed []string
	bootURL *string
}

// planServerChange lists the calls that turn prior into plan. Everything else forces a replacement, so these are the
// only things that can differ between them. A create plans against an empty prior: the attachments and the backups that
// are set after the Server runs.
func planServerChange(ctx context.Context, plan, prior *serverModel) (serverChange, error) {
	var c serverChange
	var err error
	if c.attachments, err = attachmentChanges(ctx, plan, prior); err != nil {
		return c, err
	}
	if prior.ID.IsNull() || prior.ID.IsUnknown() {
		// A create: the Server is made with its installer images, size, series, own_prefix and uplink.
		if plan.ScheduledDiskBackups.ValueBool() {
			enrol := true
			c.backups = &enrol
		}
		if name := reverseDNSOf(plan); name != "" {
			c.reverseDNS = &name
		}
		return c, nil
	}
	want, err := installMediaIDsOf(ctx, plan.InstallMediaIDs)
	if err != nil {
		return c, err
	}
	have, err := installMediaIDsOf(ctx, prior.InstallMediaIDs)
	if err != nil {
		return c, err
	}
	c.detachMedia, c.attachMedia = installMediaChanges(want, have)
	if c.size, err = plan.size(); err != nil {
		return c, err
	}
	c.wantUplink = plan.Uplink.ValueString()
	uplink, err := uplinkToProto(c.wantUplink)
	if err != nil {
		return c, err
	}
	c.wantPrefix = plan.OwnPrefix.ValueBool()
	c.prefixChanged = !plan.OwnPrefix.IsUnknown() && !plan.OwnPrefix.IsNull() && c.wantPrefix != prior.OwnPrefix.ValueBool()
	c.uplinkChanged = c.wantUplink != prior.Uplink.ValueString()
	c.series = seriesTarget(plan, prior)
	// A series change carries the size, so a resize follows it only for the /64 or the uplink, which it does not take.
	if c.prefixChanged || c.uplinkChanged || (c.series == "" && plan.sizeChangedFrom(prior)) {
		c.resize = &phronv1.ResizeServerRequest{ServerId: prior.ID.ValueString(), Size: c.size}
		// Sent only when it changes: unset, the API keeps the Server's tier.
		if c.uplinkChanged {
			c.resize.Uplink = uplink
		}
		// own_prefix = true is always sent explicitly. Absent, the API keeps the Server's /64 only at a size from the
		// series' threshold on and removes it below, which would leave the Server without the /64 the configuration asks
		// for. Sent, a size below the threshold is refused (INVALID_ARGUMENT, sentence about the own IPv6 /64) before
		// anything changes. false is sent only when the Server has a /64 to give up.
		if c.prefixChanged || c.wantPrefix {
			c.resize.OwnPrefix = &c.wantPrefix
		}
		if resizeGrowsLite(plan, prior) {
			c.growsLite, c.commitmentMonths = true, plan.Commitment.ValueInt64()
		}
	}
	if want := plan.ScheduledDiskBackups.ValueBool(); want != prior.ScheduledDiskBackups.ValueBool() {
		c.backups = &want
	}
	if want, had := reverseDNSOf(plan), reverseDNSOf(prior); want != had {
		c.reverseDNS = &want
	}
	return c, nil
}

// reverseDNSOf is the IPv6 reverse DNS name a model asks for, as the API stores it; "" for none.
func reverseDNSOf(m *serverModel) string {
	if m.IPv6ReverseDNS.IsNull() || m.IPv6ReverseDNS.IsUnknown() {
		return ""
	}
	return normalizeReverseDNS(m.IPv6ReverseDNS.ValueString())
}

// attachmentChanges is one call per network whose allowed addresses or boot URL differ between plan and prior, a
// network the plan no longer names included (its addresses are cleared, its boot URL removed). Networks in id order.
func attachmentChanges(ctx context.Context, plan, prior *serverModel) ([]attachmentChange, error) {
	wantAllowed, err := allowedAddressesOf(ctx, plan.PrivateNetworkAllowed)
	if err != nil {
		return nil, err
	}
	hadAllowed, err := allowedAddressesOf(ctx, prior.PrivateNetworkAllowed)
	if err != nil {
		return nil, err
	}
	wantURL, err := bootURLsOf(ctx, plan.PrivateNetworkBootURLs)
	if err != nil {
		return nil, err
	}
	hadURL, err := bootURLsOf(ctx, prior.PrivateNetworkBootURLs)
	if err != nil {
		return nil, err
	}
	var networks []string
	for _, m := range []map[string][]string{wantAllowed, hadAllowed} {
		for n := range m {
			networks = append(networks, n)
		}
	}
	for _, m := range []map[string]string{wantURL, hadURL} {
		for n := range m {
			networks = append(networks, n)
		}
	}
	slices.Sort(networks)
	var out []attachmentChange
	for _, n := range slices.Compact(networks) {
		urlChanged := wantURL[n] != hadURL[n]
		if slices.Equal(wantAllowed[n], hadAllowed[n]) && !urlChanged {
			continue
		}
		c := attachmentChange{network: n, allowed: wantAllowed[n]}
		if urlChanged {
			url := wantURL[n]
			c.bootURL = &url
		}
		out = append(out, c)
	}
	return out, nil
}

// installMediaChanges names the installer images to detach and to attach to turn have into want.
func installMediaChanges(want, have []string) (detach, attach []string) {
	for _, mediaID := range have {
		if !slices.Contains(want, mediaID) {
			detach = append(detach, mediaID)
		}
	}
	for _, mediaID := range want {
		if !slices.Contains(have, mediaID) {
			attach = append(attach, mediaID)
		}
	}
	return detach, attach
}

// runServerChange makes the calls of c for the Server m.ID, copying each answer into m, and ends with a read-back: each
// call answers only part of the Server (an attachment call answers the attachment), and state and power must be known
// after an apply.
func (r *serverResource) runServerChange(ctx context.Context, m *serverModel, c serverChange, diags *diag.Diagnostics) error {
	id := m.ID.ValueString()
	for _, a := range c.attachments {
		err := retryUnavailable(ctx, func() error {
			_, err := r.clients.Server.UpdatePrivateNetworkAttachment(ctx, connect.NewRequest(&phronv1.UpdatePrivateNetworkAttachmentRequest{
				ServerId:         id,
				PrivateNetworkId: a.network,
				AllowedAddresses: a.allowed,
				BootUrl:          a.bootURL,
			}))
			return err
		})
		if err != nil {
			return err
		}
	}
	for _, mediaID := range c.detachMedia {
		res, err := r.clients.Server.DetachInstallMedia(ctx, connect.NewRequest(&phronv1.DetachInstallMediaRequest{ServerId: id, InstallMediaId: mediaID}))
		if err != nil {
			return err
		}
		applyServer(ctx, m, res.Msg.GetServer(), false)
	}
	for _, mediaID := range c.attachMedia {
		res, err := r.clients.Server.AttachInstallMedia(ctx, connect.NewRequest(&phronv1.AttachInstallMediaRequest{ServerId: id, InstallMediaId: mediaID}))
		if err != nil {
			return err
		}
		applyServer(ctx, m, res.Msg.GetServer(), false)
	}
	if c.series != "" {
		if err := r.changeSeries(ctx, m, c); err != nil {
			return err
		}
	}
	if c.resize != nil {
		if err := r.resize(ctx, m, c, diags); err != nil {
			return err
		}
	}
	if c.backups != nil {
		if err := r.setScheduledDiskBackups(ctx, m, *c.backups); err != nil {
			return err
		}
	}
	if c.reverseDNS != nil {
		res, err := r.clients.Server.SetServerIpv6ReverseDns(ctx, connect.NewRequest(&phronv1.SetServerIpv6ReverseDnsRequest{ServerId: id, ReverseDns: *c.reverseDNS}))
		if err != nil {
			return err
		}
		applyServer(ctx, m, res.Msg.GetServer(), false)
	}
	final, err := getServer(ctx, r.clients, id)
	if err != nil {
		return err
	}
	applyServer(ctx, m, final, false)
	return nil
}

// changeSeries moves the Server to c.series with the configured size in the same restart, after a quote has checked the
// series sells that size, and waits until it runs in the new series.
func (r *serverResource) changeSeries(ctx context.Context, m *serverModel, c serverChange) error {
	id := m.ID.ValueString()
	if err := r.checkSeriesChange(ctx, id, c.series, c.size, c.wantPrefix); err != nil {
		return err
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	// The configuration's size is always sent, so the request equals what was quoted and checked; the API's own default
	// (the size the series sells nearest the Server's) would silently differ from it.
	res, err := r.clients.Server.ChangeServerSeries(ctx, connect.NewRequest(&phronv1.ChangeServerSeriesRequest{ServerId: id, SeriesCode: c.series, RequestId: requestID, Size: c.size}))
	if err != nil {
		return err
	}
	applyServer(ctx, m, res.Msg.GetServer(), false)
	final, err := r.waitServer(ctx, id, "the series change to finish", func(s *phronv1.Server) bool {
		return s.GetSeriesCode() == c.series && !s.GetResizing() && serverSettled(s)
	})
	if final != nil {
		applyServer(ctx, m, final, false)
	}
	return err
}

// resize sends c.resize and waits until the Server has taken it, warning when the 10gbps uplink is not set up yet. A
// resize that adds Lite usage no commitment covers buys a commitment with it: the commitment is quoted, sent with the
// resize, and the order that buys it is read until it is COMPLETED (the Server then takes its new size) or REFUSED
// (nothing changes and nothing is charged).
func (r *serverResource) resize(ctx context.Context, m *serverModel, c serverChange, diags *diag.Diagnostics) error {
	id := m.ID.ValueString()
	if c.growsLite {
		choice, err := r.commitmentForResize(ctx, id, c, diags)
		if err != nil {
			return err
		}
		c.resize.Commitment = choice
	}
	var res *phronv1.ResizeServerResponse
	send := func() error {
		out, err := r.clients.Server.ResizeServer(ctx, connect.NewRequest(c.resize))
		if err != nil {
			return err
		}
		res = out.Msg
		return nil
	}
	// With a commitment the request carries its key, so a repeat after an Unavailable answers the same order.
	var err error
	if c.resize.GetCommitment() != nil {
		err = retryUnavailable(ctx, send)
	} else {
		err = send()
	}
	if err != nil {
		return err
	}
	applyServer(ctx, m, res.GetServer(), false)
	if c.resize.GetCommitment() != nil {
		if res.GetCommitmentOrder() == nil {
			return fmt.Errorf("the API answered the resize with no commitment order, so the purchase of the commitment is not confirmed: check the Server %s and its commitments before applying again", id)
		}
		if err := r.settleResizeOrder(ctx, id, res.GetCommitmentOrder()); err != nil {
			return err
		}
	}
	final, err := r.waitServer(ctx, id, "the resize to finish", func(s *phronv1.Server) bool {
		if c.prefixChanged && (s.GetOwnPrefix() != c.wantPrefix || s.GetIpv6Prefix() == "") {
			return false
		}
		return !s.GetResizing() && serverSettled(s)
	})
	if final != nil {
		applyServer(ctx, m, final, false)
	}
	if err == nil && c.uplinkChanged {
		warnUplinkNotSetUp(diags, c.wantUplink, final)
	}
	return err
}

// serverSettled reports whether a Server is running or stopped, the states a change ends in.
func serverSettled(s *phronv1.Server) bool {
	return s.GetState() == phronv1.ServerState_SERVER_STATE_RUNNING || s.GetState() == phronv1.ServerState_SERVER_STATE_STOPPED
}

// checkSeriesChange quotes the series change to target at the configured size and fails, before anything
// changes, when the API's answer is not what the configuration asks for: the series cannot sell the Server, it
// sells the vCPUs with other memory or disk than the configured (another series sells other figures; the error
// names them so the configuration can be set to them), or the change would remove the /64 the configuration
// asks for.
func (r *serverResource) checkSeriesChange(ctx context.Context, id, target string, size *phronv1.ServerSize, wantPrefix bool) error {
	res, err := r.clients.Server.QuoteServerSeriesChange(ctx, connect.NewRequest(&phronv1.QuoteServerSeriesChangeRequest{ServerId: id, Size: size}))
	if err != nil {
		return err
	}
	for _, o := range res.Msg.GetOptions() {
		if o.GetSeries().GetCode() != target {
			continue
		}
		t := o.GetTargetSize()
		if t == nil {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("series: series %s cannot take this Server: %s The Server keeps its series and nothing was changed",
				target, o.GetNoRoomReason()))
		}
		if t.GetTier() != size.GetTier() || t.GetVcpus() != size.GetVcpus() || t.GetMemoryGib() != size.GetMemoryGib() || t.GetDiskGib() != size.GetDiskGib() {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("memory_gib, disk_gib: series %s does not sell this size; the nearest it sells for %d vCPUs is %d GiB memory with at least %d GiB disk. Set memory_gib = %d and disk_gib = %d (a disk never shrinks) to move the Server there; the Server keeps its series and nothing was changed",
				target, size.GetVcpus(), t.GetMemoryGib(), t.GetDiskGib(), t.GetMemoryGib(), t.GetDiskGib()))
		}
		if wantPrefix && o.GetOwnPrefixRemoved() {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("own_prefix: this size is below the threshold of series %s for an own /64, so the series change would remove it; the Server keeps its series and nothing was changed. Set own_prefix = false to give the /64 up, or choose a size from the threshold on",
				target))
		}
	}
	return nil
}

// setScheduledDiskBackups enrols the Server in scheduled disk backups, or unenrols it, and takes the Server the API
// answers with.
func (r *serverResource) setScheduledDiskBackups(ctx context.Context, m *serverModel, enrol bool) error {
	id := m.ID.ValueString()
	if enrol {
		res, err := r.clients.Server.EnrollServerDiskBackups(ctx, connect.NewRequest(&phronv1.EnrollServerDiskBackupsRequest{ServerId: id}))
		if err != nil {
			return err
		}
		applyServer(ctx, m, res.Msg.GetServer(), false)
		return nil
	}
	res, err := r.clients.Server.UnenrollServerDiskBackups(ctx, connect.NewRequest(&phronv1.UnenrollServerDiskBackupsRequest{ServerId: id}))
	if err != nil {
		return err
	}
	applyServer(ctx, m, res.Msg.GetServer(), false)
	return nil
}

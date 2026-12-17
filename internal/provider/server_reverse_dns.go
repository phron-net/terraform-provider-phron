package provider

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A Server's IPv6 reverse DNS name (the PTR of its IPv6 address) is set with SetServerIpv6ReverseDns and read back
// from Server.ipv6_reverse_dns. The API takes a host name without the trailing dot, drops one that is given, ignores
// surrounding spaces and keeps the case as typed; an empty name removes it.

const (
	maxReverseDNSLen   = 253
	maxReverseDNSLabel = 63
)

// normalizeReverseDNS is the name as the API stores it: spaces and one trailing dot removed.
func normalizeReverseDNS(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), ".")
}

// checkReverseDNS applies the API's rule for a name: dot-separated labels of 1 to 63 ASCII letters, digits and
// hyphens, at most 253 characters, not an IP address. The empty name is valid (it removes the name).
func checkReverseDNS(name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	host := normalizeReverseDNS(name)
	if host == "" || len(host) > maxReverseDNSLen {
		return errors.New("must be a host name of at most 253 characters")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return errors.New("must be a host name, not an IP address")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > maxReverseDNSLabel {
			return errors.New("must be dot-separated labels of 1 to 63 characters")
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-') {
				return errors.New("may contain only ASCII letters, digits, hyphens and dots")
			}
		}
	}
	return nil
}

type reverseDNSValidator struct{}

func (reverseDNSValidator) Description(context.Context) string {
	return "a host name of dot-separated labels (1 to 63 ASCII letters, digits and hyphens), at most 253 characters, not an IP address; empty removes the name"
}

func (v reverseDNSValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (reverseDNSValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if err := checkReverseDNS(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid reverse DNS name", "ipv6_reverse_dns "+err.Error()+".")
	}
}

// readReverseDNS is the value to keep in state for the name the API reports. A configured spelling the API stores
// as the same name (a trailing dot, surrounding spaces, "" for no name) is kept, so the plan stays stable; with no
// name set the attribute is null.
func readReverseDNS(have types.String, reported string) types.String {
	if !have.IsNull() && !have.IsUnknown() && normalizeReverseDNS(have.ValueString()) == reported {
		return have
	}
	if reported == "" {
		return types.StringNull()
	}
	return types.StringValue(reported)
}

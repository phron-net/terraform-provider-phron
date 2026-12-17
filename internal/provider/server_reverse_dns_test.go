package provider

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestCheckReverseDNS(t *testing.T) {
	for _, ok := range []string{"", "  ", "mail.example.com", "mail.example.com.", " Mail-1.Example.COM ", "a", strings.Repeat("a", 63) + ".com"} {
		if err := checkReverseDNS(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	long := strings.Repeat(strings.Repeat("a", 61)+".", 4) + "com" // 4*62+3 = 251
	if err := checkReverseDNS(long); err != nil {
		t.Errorf("a name of %d characters refused: %v", len(long), err)
	}
	for _, bad := range []string{
		".", "..", ".example.com", "a..b", "-.", "mail_1.example.com", "mail.exämple.com", "a b.com",
		"192.0.2.1", "2001:db8::1", "[2001:db8::1]", strings.Repeat("a", 64) + ".com", strings.Repeat(strings.Repeat("a", 63)+".", 4) + "a",
	} {
		if err := checkReverseDNS(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestReadReverseDNS(t *testing.T) {
	cases := []struct {
		have     types.String
		reported string
		want     types.String
	}{
		{types.StringNull(), "", types.StringNull()},
		{types.StringValue(""), "", types.StringValue("")},
		{types.StringValue("mail.example.com."), "mail.example.com", types.StringValue("mail.example.com.")},
		{types.StringValue("mail.example.com"), "other.example.com", types.StringValue("other.example.com")},
		{types.StringNull(), "mail.example.com", types.StringValue("mail.example.com")},
		{types.StringValue("mail.example.com"), "", types.StringNull()},
	}
	for _, c := range cases {
		if got := readReverseDNS(c.have, c.reported); !got.Equal(c.want) {
			t.Errorf("readReverseDNS(%v, %q) = %v, want %v", c.have, c.reported, got, c.want)
		}
	}
}

// The name is set after the Server runs, changed and removed in place, and read back; a spelling the API stores as
// the same name changes nothing.
func TestServerIPv6ReverseDNS(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.IPv6ReverseDNS = types.StringValue("mail.example.com.")
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if want := []string{"mail.example.com"}; !reflect.DeepEqual(fake.reverseDNSCalls, want) {
		t.Fatalf("create calls: %v, want %v", fake.reverseDNSCalls, want)
	}
	if got := fake.servers["srv-1"].GetIpv6ReverseDns(); got != "mail.example.com" {
		t.Fatalf("the API holds %q", got)
	}
	if m.IPv6ReverseDNS.ValueString() != "mail.example.com." {
		t.Fatalf("the plan's spelling was lost: %v", m.IPv6ReverseDNS)
	}

	// The same name spelled without the dot: nothing to do.
	same := *m
	same.IPv6ReverseDNS = types.StringValue("mail.example.com")
	if err := r.doUpdate(ctx, &same, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("same name: %v", err)
	}
	if len(fake.reverseDNSCalls) != 1 {
		t.Fatalf("an unchanged name called the API: %v", fake.reverseDNSCalls)
	}

	changed := same
	changed.IPv6ReverseDNS = types.StringValue("smtp.example.com")
	if err := r.doUpdate(ctx, &changed, &same, &diag.Diagnostics{}); err != nil {
		t.Fatalf("change: %v", err)
	}
	if got := fake.servers["srv-1"].GetIpv6ReverseDns(); got != "smtp.example.com" || len(fake.reverseDNSCalls) != 2 {
		t.Fatalf("change: API holds %q after %v", got, fake.reverseDNSCalls)
	}

	// Leaving the attribute out removes the name.
	removed := changed
	removed.IPv6ReverseDNS = types.StringNull()
	if err := r.doUpdate(ctx, &removed, &changed, &diag.Diagnostics{}); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := fake.servers["srv-1"].GetIpv6ReverseDns(); got != "" || fake.reverseDNSCalls[2] != "" {
		t.Fatalf("remove: API holds %q after %v", got, fake.reverseDNSCalls)
	}

	// A refresh reads the name the API holds into a model that has none.
	fake.servers["srv-1"].Ipv6ReverseDns = "other.example.com"
	read := removed
	if _, err := r.doRead(ctx, &read); err != nil {
		t.Fatalf("read: %v", err)
	}
	if read.IPv6ReverseDNS.ValueString() != "other.example.com" {
		t.Fatalf("read: %v", read.IPv6ReverseDNS)
	}
}

// A Server created with no name never calls the API for one.
func TestServerCreateWithoutReverseDNS(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(fake.reverseDNSCalls) != 0 {
		t.Fatalf("calls: %v", fake.reverseDNSCalls)
	}
}

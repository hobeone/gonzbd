package config

import (
	"crypto/tls"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestGeneralConfig_TrustedRanges(t *testing.T) {
	t.Parallel()
	got := GeneralConfig{LocalRanges: []string{"10.0.0.0/8", "192.168.1.5"}}.TrustedRanges()
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.1.5/32")}
	if !slices.Equal(got, want) {
		t.Errorf("TrustedRanges() = %v, want %v", got, want)
	}
	if got := (GeneralConfig{LocalRanges: []string{"10.0.0.0/8", "not-an-ip"}}).TrustedRanges(); got != nil {
		t.Errorf("TrustedRanges() for an unparsable list = %v, want nil (loopback only)", got)
	}
}

func TestParseLocalRanges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      []string
		want    []string // canonical prefix strings
		wantErr bool
	}{
		{name: "empty", in: nil, want: nil},
		{name: "blank entries skipped", in: []string{"", "  "}, want: nil},
		{name: "cidr v4", in: []string{"10.0.0.0/8"}, want: []string{"10.0.0.0/8"}},
		{name: "cidr masked", in: []string{"192.168.1.5/24"}, want: []string{"192.168.1.0/24"}},
		{name: "bare v4 to host prefix", in: []string{"172.18.0.7"}, want: []string{"172.18.0.7/32"}},
		{name: "bare v6 to host prefix", in: []string{"fd00::1"}, want: []string{"fd00::1/128"}},
		{name: "cidr v6", in: []string{"fd00::/8"}, want: []string{"fd00::/8"}},
		{name: "mixed", in: []string{"10.0.0.0/8", "192.168.0.0/16"}, want: []string{"10.0.0.0/8", "192.168.0.0/16"}},
		{name: "invalid cidr", in: []string{"10.0.0.0/99"}, wantErr: true},
		{name: "invalid ip", in: []string{"not-an-ip"}, wantErr: true},
		{name: "garbage among valid", in: []string{"10.0.0.0/8", "bogus"}, wantErr: true},
		// IPv4-mapped CIDRs (::ffff:a.b.c.d/n) must normalize to plain IPv4
		// prefixes, or ipTrusted's family-mismatched Contains() check would
		// make the entry silently never match anything.
		{name: "ipv4-mapped cidr normalizes to plain ipv4", in: []string{"::ffff:192.168.1.0/120"}, want: []string{"192.168.1.0/24"}},
		{name: "ipv4-mapped host prefix normalizes", in: []string{"::ffff:10.1.2.3/128"}, want: []string{"10.1.2.3/32"}},
		{name: "ipv4-mapped prefix narrower than the /96 mapping boundary is rejected", in: []string{"::ffff:192.168.1.0/64"}, wantErr: true},
		{name: "ipv4-mapped prefix at exactly the /96 boundary is accepted", in: []string{"::ffff:0.0.0.0/96"}, want: []string{"0.0.0.0/0"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseLocalRanges(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseLocalRanges(%v): want error, got nil", tc.in)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseLocalRanges(%v): unexpected error: %v", tc.in, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("ParseLocalRanges(%v) = %v; want %v", tc.in, got, tc.want)
			}
			for i, p := range got {
				if p.String() != tc.want[i] {
					t.Errorf("prefix[%d] = %q; want %q", i, p.String(), tc.want[i])
				}
			}
		})
	}
}

func mustRanges(t *testing.T, entries ...string) []netip.Prefix {
	t.Helper()
	p, err := ParseLocalRanges(entries)
	if err != nil {
		t.Fatalf("ParseLocalRanges(%v): %v", entries, err)
	}
	return p
}

func TestIsTrustedRemote(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		remoteAddr    string
		fh            forwardedHeaders
		ranges        []string
		verifyXFF     bool
		forwardHeader TrustedForwardHeader
		want          bool
		// wantReasonContains, if set, asserts the rejection reason mentions
		// this substring — pins *why* a case is rejected, not just that it is.
		wantReasonContains string
	}{
		// Loopback is always trusted, regardless of ranges.
		{name: "loopback v4 default", remoteAddr: "127.0.0.1:5000", want: true},
		{name: "loopback v6 default", remoteAddr: "[::1]:5000", want: true},
		{name: "loopback 4-in-6", remoteAddr: "[::ffff:127.0.0.1]:5000", want: true},

		// Non-loopback is untrusted with the default (empty) ranges.
		{name: "private not trusted by default", remoteAddr: "192.168.1.10:5000", want: false, wantReasonContains: "not loopback"},
		{name: "docker bridge not trusted by default", remoteAddr: "172.18.0.5:5000", want: false},
		{name: "public not trusted by default", remoteAddr: "8.8.8.8:5000", want: false},

		// Explicit local_ranges allowlist the source.
		{name: "private trusted via range", remoteAddr: "192.168.1.10:5000", ranges: []string{"192.168.0.0/16"}, want: true},
		{name: "docker trusted via range", remoteAddr: "172.18.0.5:5000", ranges: []string{"172.18.0.0/16"}, want: true},
		{name: "bare host range match", remoteAddr: "172.18.0.5:5000", ranges: []string{"172.18.0.5"}, want: true},
		{name: "outside range untrusted", remoteAddr: "172.19.0.5:5000", ranges: []string{"172.18.0.0/16"}, want: false},
		{name: "private trusted via ipv4-mapped cidr range", remoteAddr: "192.168.1.10:5000", ranges: []string{"::ffff:192.168.0.0/112"}, want: true},

		// A forwarding header present but unverified fails closed if the peer
		// is a loopback/same-host proxy (issue #94 fix: loopback is implicitly
		// trusted, so an unverified peer proves nothing once a forwarding
		// header shows a proxy is interposed). However, if the peer is a
		// non-loopback trusted IP (explicitly listed in local_ranges), we trust
		// the proxy directly and ignore/short-circuit client hop verification
		// when verifyXFF is off.
		{name: "spoofed xff from untrusted peer still rejected (peer check first)", remoteAddr: "8.8.8.8:5000", fh: forwardedHeaders{XForwardedFor: "127.0.0.1"}, want: false},
		{
			name: "trusted peer + xff present + verify off -> trusted", remoteAddr: "192.168.1.10:5000",
			fh: forwardedHeaders{XForwardedFor: "8.8.8.8"}, ranges: []string{"192.168.0.0/16"},
			want: true,
		},
		{
			name: "trusted peer + forwarded present + verify off -> trusted", remoteAddr: "192.168.1.10:5000",
			fh: forwardedHeaders{Forwarded: "for=8.8.8.8"}, ranges: []string{"192.168.0.0/16"},
			want: true,
		},
		{
			name: "trusted peer + x-real-ip present + verify off -> trusted", remoteAddr: "192.168.1.10:5000",
			fh: forwardedHeaders{XRealIP: "8.8.8.8"}, ranges: []string{"192.168.0.0/16"},
			want: true,
		},
		{
			name: "loopback peer + xff present + verify off -> fails closed", remoteAddr: "127.0.0.1:5000",
			fh: forwardedHeaders{XForwardedFor: "8.8.8.8"}, want: false, wantReasonContains: "verify_xff_header is false",
		},
		{
			name: "loopback peer + forwarded present + verify off -> fails closed", remoteAddr: "127.0.0.1:5000",
			fh: forwardedHeaders{Forwarded: "for=8.8.8.8"}, want: false, wantReasonContains: "verify_xff_header is false",
		},
		{
			name: "loopback peer + x-real-ip present + verify off -> fails closed", remoteAddr: "127.0.0.1:5000",
			fh: forwardedHeaders{XRealIP: "8.8.8.8"}, want: false, wantReasonContains: "verify_xff_header is false",
		},
		{name: "trusted peer + no forwarding header + verify off -> trusted", remoteAddr: "192.168.1.10:5000", ranges: []string{"192.168.0.0/16"}, want: true},

		// verifyXFF: peer must be trusted AND every hop trusted.
		{name: "verify: untrusted peer rejected before xff", remoteAddr: "8.8.8.8:5000", fh: forwardedHeaders{XForwardedFor: "127.0.0.1"}, verifyXFF: true, want: false},
		{name: "verify: trusted peer + trusted hop", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "192.168.1.50"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, want: true},
		{name: "verify: trusted peer + untrusted hop", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "8.8.8.8"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, want: false},
		{name: "verify: multi-hop all trusted", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "192.168.1.50, 192.168.1.51"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, want: true},
		{name: "verify: multi-hop one untrusted", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "192.168.1.50, 8.8.8.8"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, want: false},
		{name: "verify: no forwarding header at all ok", remoteAddr: "127.0.0.1:5000", verifyXFF: true, want: true},
		{name: "verify: unparseable hop rejected", remoteAddr: "127.0.0.1:5000", fh: forwardedHeaders{XForwardedFor: "not-an-ip"}, verifyXFF: true, want: false},

		// Forwarded: (RFC 7239) — only the for= parameter is consulted.
		// All Forwarded: cases below explicitly select ForwardHeaderForwarded
		// — without it, the default XFF selector would find no XFF header
		// and fall back to peer-only trust, making these vacuously pass.
		{name: "verify: forwarded single hop trusted", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{Forwarded: "for=192.168.1.50;proto=https;by=192.168.1.1"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: true},
		{name: "verify: forwarded single hop untrusted", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{Forwarded: "for=8.8.8.8"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: false},
		{name: "verify: forwarded multi-element chain", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{Forwarded: "for=192.168.1.50, for=192.168.1.51"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: true},
		{name: "verify: forwarded quoted ipv6 with port", remoteAddr: "[fd00::2]:5000", fh: forwardedHeaders{Forwarded: `for="[fd00::1]:4711"`}, ranges: []string{"fd00::/8"}, verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: true},
		// Regression guard: a malformed for= value must not be truncated
		// into a valid-looking (and always-trusted) loopback address.
		{name: "verify: forwarded malformed ip:port not coerced into trusted loopback", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{Forwarded: "for=127.0.0.1:garbage"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: false, wantReasonContains: "unparseable hop"},
		// Forwarded is present (a proxy signal exists) but has no for= param
		// to check — this must fail closed, not fall back to peer trust:
		// the header's presence alone means a proxy may be interposed, and
		// silently trusting the peer here would reopen the issue #94 gap
		// for a misconfigured/malformed selected header.
		{
			name: "verify: forwarded present with no for= param fails closed (does not silently trust peer)", remoteAddr: "192.168.1.1:5000",
			fh: forwardedHeaders{Forwarded: "by=192.168.1.1;proto=https"}, ranges: []string{"192.168.0.0/16"},
			verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: false, wantReasonContains: "is absent, empty, or",
		},
		// The selected header (x-real-ip) is entirely absent, but a
		// DIFFERENT header (xff) is present — same fail-closed rule applies,
		// since xff's presence still signals a proxy may be interposed and
		// the operator's chosen header isn't giving us anything to verify.
		{
			name: "verify: selected header absent but a different one present fails closed", remoteAddr: "192.168.1.1:5000",
			fh: forwardedHeaders{XForwardedFor: "192.168.1.50"}, ranges: []string{"192.168.0.0/16"},
			verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: false, wantReasonContains: "is absent, empty, or",
		},

		// X-Real-IP — single address, no chain. Explicitly selects
		// ForwardHeaderXRealIP for the same reason as above.
		{name: "verify: x-real-ip trusted", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XRealIP: "192.168.1.50"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: true},
		{name: "verify: x-real-ip untrusted", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XRealIP: "8.8.8.8"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: false},

		// TrustedForwardHeader selects exactly one header to consult; the
		// other two are ignored for verification purposes even if present.
		// Empty forwardHeader defaults to X-Forwarded-For (back-compat).
		{name: "default selector consults xff, ignores forwarded/x-real-ip content", remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "192.168.1.50", Forwarded: "for=8.8.8.8", XRealIP: "8.8.8.8"}, ranges: []string{"192.168.0.0/16"}, verifyXFF: true, want: true},
		// Regression guard for the reviewed finding on issue #94: when the
		// operator has declared X-Real-IP as the proxy-managed header, an
		// attacker-injected X-Forwarded-For (even one that LOOKS like a
		// trusted chain) must NOT override the real signal. Before adding
		// TrustedForwardHeader, "presence order" picked XFF unconditionally,
		// so a forged XFF could win over a legitimate but untrusted
		// X-Real-IP and bypass verification entirely.
		{
			name:       "x-real-ip selector: forged trusted-looking xff is ignored, real x-real-ip is checked and rejected",
			remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "192.168.1.50", XRealIP: "8.8.8.8"},
			ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: false,
		},
		{
			name:       "x-real-ip selector: trusted x-real-ip accepted regardless of untrusted xff/forwarded present",
			remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "8.8.8.8", Forwarded: "for=8.8.8.8", XRealIP: "192.168.1.50"},
			ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: true,
		},
		{
			name:       "forwarded selector: untrusted forwarded rejected even with trusted-looking xff present",
			remoteAddr: "192.168.1.1:5000", fh: forwardedHeaders{XForwardedFor: "192.168.1.50", Forwarded: "for=8.8.8.8"},
			ranges: []string{"192.168.0.0/16"}, verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: false,
		},

		// Malformed remote addresses.
		{name: "empty remote", remoteAddr: "", want: false},
		{name: "garbage remote", remoteAddr: "garbage", want: false},
		{name: "bare loopback no port", remoteAddr: "127.0.0.1", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ranges := mustRanges(t, tc.ranges...)
			got, reason := isTrustedRemote(tc.remoteAddr, tc.fh, ranges, tc.verifyXFF, tc.forwardHeader)
			if got != tc.want {
				t.Errorf("isTrustedRemote(%q, %+v, ranges=%v, verify=%v) = %v (reason %q); want %v",
					tc.remoteAddr, tc.fh, tc.ranges, tc.verifyXFF, got, reason, tc.want)
			}
			if tc.wantReasonContains != "" && !strings.Contains(reason, tc.wantReasonContains) {
				t.Errorf("reason = %q; want substring %q", reason, tc.wantReasonContains)
			}
			if tc.want && reason != "" {
				t.Errorf("trusted=true but reason = %q; want empty", reason)
			}
		})
	}
}

// TestIsTrustedRequest pins that a forwarding header sent on several lines is
// judged on every line (#1052). The requests come from a loopback peer, as
// through a same-host proxy, so the peer check alone would trust them all.
func TestIsTrustedRequest(t *testing.T) {
	t.Parallel()
	type line struct{ name, value string }
	tests := []struct {
		name          string
		lines         []line
		verifyXFF     bool
		forwardHeader TrustedForwardHeader
		want          bool
		wantReason    string
	}{
		{
			name:      "a client's xff line ahead of the proxy's",
			lines:     []line{{"X-Forwarded-For", "127.0.0.1"}, {"X-Forwarded-For", "203.0.113.9"}},
			verifyXFF: true, want: false, wantReason: "203.0.113.9",
		},
		{
			name:      "the same chain on one line",
			lines:     []line{{"X-Forwarded-For", "127.0.0.1, 203.0.113.9"}},
			verifyXFF: true, want: false, wantReason: "203.0.113.9",
		},
		{
			name:      "an empty xff line ahead of the proxy's",
			lines:     []line{{"X-Forwarded-For", ""}, {"X-Forwarded-For", "203.0.113.9"}},
			verifyXFF: true, want: false, wantReason: "203.0.113.9",
		},
		{
			name:      "two empty xff lines",
			lines:     []line{{"X-Forwarded-For", ""}, {"X-Forwarded-For", ""}},
			verifyXFF: true, want: false, wantReason: "no verifiable client address",
		},
		{
			name:  "an empty xff line ahead of the proxy's, verify off",
			lines: []line{{"X-Forwarded-For", ""}, {"X-Forwarded-For", "203.0.113.9"}},
			want:  false, wantReason: "verify_xff_header is false",
		},
		{
			name:      "a client's forwarded line ahead of the proxy's",
			lines:     []line{{"Forwarded", "for=127.0.0.1"}, {"Forwarded", "for=203.0.113.9"}},
			verifyXFF: true, forwardHeader: ForwardHeaderForwarded, want: false, wantReason: "203.0.113.9",
		},
		{
			name:      "x-real-ip sent twice",
			lines:     []line{{"X-Real-IP", "127.0.0.1"}, {"X-Real-IP", "127.0.0.1"}},
			verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: false, wantReason: "unparseable hop",
		},
		{
			name:      "an empty x-real-ip line ahead of a value",
			lines:     []line{{"X-Real-IP", ""}, {"X-Real-IP", "127.0.0.1"}},
			verifyXFF: true, forwardHeader: ForwardHeaderXRealIP, want: false, wantReason: "unparseable hop",
		},
		{
			name:      "every xff line trusted",
			lines:     []line{{"X-Forwarded-For", "127.0.0.1"}, {"X-Forwarded-For", "127.0.0.1"}},
			verifyXFF: true, want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "127.0.0.1:1"
			for _, l := range tc.lines {
				r.Header.Add(l.name, l.value)
			}
			got, reason := IsTrustedRequest(r, nil, tc.verifyXFF, tc.forwardHeader)
			if got != tc.want {
				t.Errorf("IsTrustedRequest(%v) = %v (reason %q); want %v", r.Header, got, reason, tc.want)
			}
			if !strings.Contains(reason, tc.wantReason) {
				t.Errorf("reason = %q; want substring %q", reason, tc.wantReason)
			}
			if tc.want && reason != "" {
				t.Errorf("trusted=true but reason = %q; want empty", reason)
			}
		})
	}
}

func TestForwardedProtos(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		lines []string
		want  []string
	}{
		{name: "absent", lines: nil, want: nil},
		{name: "proto on the second line", lines: []string{"for=127.0.0.1", "for=127.0.0.1;proto=https"}, want: []string{"https"}},
		{name: "proto in a non-last element", lines: []string{"for=192.0.2.1;proto=https, for=192.0.2.2"}, want: []string{"https"}},
		{name: "upper-case name", lines: []string{"PROTO=https"}, want: []string{"https"}},
		{name: "quoted value", lines: []string{`proto="https"`}, want: []string{"https"}},
		{name: "one per element", lines: []string{"proto=http, proto=https"}, want: []string{"http", "https"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequest("GET", "/", nil)
			for _, l := range tc.lines {
				r.Header.Add("Forwarded", l)
			}
			if got := forwardedProtos(r.Header); !slices.Equal(got, tc.want) {
				t.Errorf("forwardedProtos(%q) = %q; want %q", tc.lines, got, tc.want)
			}
		})
	}
}

func TestRequestScheme(t *testing.T) {
	t.Parallel()
	type line struct{ name, value string }
	priv := mustRanges(t, "192.168.0.0/16")

	tests := []struct {
		name          string
		remoteAddr    string
		isTLS         bool
		lines         []line
		ranges        []netip.Prefix
		verifyXFF     bool
		forwardHeader TrustedForwardHeader
		want          string
	}{
		{
			name:       "direct TLS from untrusted peer",
			remoteAddr: "8.8.8.8:12345",
			isTLS:      true,
			want:       "https",
		},
		{
			name:       "plain HTTP from loopback",
			remoteAddr: "127.0.0.1:12345",
			want:       "http",
		},
		{
			name:       "trusted X-Forwarded-Proto https",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Proto", "https"}},
			want:       "https",
		},
		{
			name:       "trusted X-Forwarded-Proto mixed case",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Proto", "HTTPS"}},
			want:       "https",
		},
		{
			name:       "trusted X-Forwarded-Proto http",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Proto", "http"}},
			want:       "http",
		},
		{
			name:       "trusted X-Forwarded-Proto comma-separated",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Proto", "http, https"}},
			want:       "https",
		},
		{
			name:       "trusted X-Forwarded-Proto repeated lines",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Proto", "http"}, {"X-Forwarded-Proto", "https"}},
			want:       "https",
		},
		{
			name:       "trusted X-Forwarded-Scheme https",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Scheme", "https"}},
			want:       "https",
		},
		{
			name:       "trusted X-Forwarded-Scheme comma-separated",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Scheme", "http, https"}},
			want:       "https",
		},
		{
			name:       "trusted X-Forwarded-Scheme repeated lines",
			remoteAddr: "127.0.0.1:12345",
			lines:      []line{{"X-Forwarded-Scheme", "http"}, {"X-Forwarded-Scheme", "https"}},
			want:       "https",
		},
		{
			name:          "trusted Forwarded proto=https",
			remoteAddr:    "127.0.0.1:12345",
			lines:         []line{{"Forwarded", "for=127.0.0.1;proto=https"}},
			verifyXFF:     true,
			forwardHeader: ForwardHeaderForwarded,
			want:          "https",
		},
		{
			name:          "trusted Forwarded repeated lines",
			remoteAddr:    "127.0.0.1:12345",
			lines:         []line{{"Forwarded", "for=127.0.0.1"}, {"Forwarded", "for=127.0.0.1;proto=https"}},
			verifyXFF:     true,
			forwardHeader: ForwardHeaderForwarded,
			want:          "https",
		},
		{
			name:       "trusted local_range peer with X-Forwarded-Proto",
			remoteAddr: "192.168.1.10:12345",
			lines:      []line{{"X-Forwarded-Proto", "https"}},
			ranges:     priv,
			want:       "https",
		},
		{
			name:       "untrusted peer ignores X-Forwarded-Proto",
			remoteAddr: "8.8.8.8:12345",
			lines:      []line{{"X-Forwarded-Proto", "https"}},
			want:       "http",
		},
		{
			name:       "untrusted peer ignores X-Forwarded-Scheme",
			remoteAddr: "8.8.8.8:12345",
			lines:      []line{{"X-Forwarded-Scheme", "https"}},
			want:       "http",
		},
		{
			name:          "untrusted peer ignores Forwarded",
			remoteAddr:    "8.8.8.8:12345",
			lines:         []line{{"Forwarded", "for=127.0.0.1;proto=https"}},
			verifyXFF:     true,
			forwardHeader: ForwardHeaderForwarded,
			want:          "http",
		},
		{
			name:       "untrusted XFF hop ignores X-Forwarded-Proto",
			remoteAddr: "127.0.0.1:12345",
			lines: []line{
				{"X-Forwarded-For", "127.0.0.1"},
				{"X-Forwarded-For", "203.0.113.9"},
				{"X-Forwarded-Proto", "https"},
			},
			verifyXFF: true,
			want:      "http",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequest("GET", "http://localhost/", nil)
			r.RemoteAddr = tc.remoteAddr
			if tc.isTLS {
				r.TLS = &tls.ConnectionState{}
			}
			for _, l := range tc.lines {
				r.Header.Add(l.name, l.value)
			}
			if got := RequestScheme(r, tc.ranges, tc.verifyXFF, tc.forwardHeader); got != tc.want {
				t.Errorf("RequestScheme() = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestForwardedParams(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		v    string
		key  string
		want []string
	}{
		{name: "empty value", v: "", key: "for", want: nil},
		{name: "one value per element, in order", v: "for=a;proto=http, for=b", key: "for", want: []string{"a", "b"}},
		{name: "elements without the key skipped", v: "by=x, proto=https", key: "proto", want: []string{"https"}},
		{name: "key matched case-insensitively", v: " Proto = https ", key: "proto", want: []string{"https"}},
		{name: "first match of an element only", v: "proto=http;proto=https", key: "proto", want: []string{"http"}},
		{name: "one surrounding quote pair removed", v: `for="[::1]:80"`, key: "for", want: []string{"[::1]:80"}},
		{name: "an unbalanced quote kept", v: `proto="https`, key: "proto", want: []string{`"https`}},
		{name: "a pair with no '=' ignored", v: "proto;proto=https", key: "proto", want: []string{"https"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := forwardedParams(tc.v, tc.key); !slices.Equal(got, tc.want) {
				t.Errorf("forwardedParams(%q, %q) = %q; want %q", tc.v, tc.key, got, tc.want)
			}
		})
	}
}

func TestTrustedForwardHeader_ValidAndNormalized(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		h             TrustedForwardHeader
		wantValid     bool
		wantNormalize TrustedForwardHeader
	}{
		{name: "empty defaults to xff", h: "", wantValid: true, wantNormalize: ForwardHeaderXFF},
		{name: "lowercase xff", h: "x-forwarded-for", wantValid: true, wantNormalize: ForwardHeaderXFF},
		{name: "mixed case xff accepted (header names conventionally mixed-case)", h: "X-Forwarded-For", wantValid: true, wantNormalize: ForwardHeaderXFF},
		{name: "mixed case forwarded accepted", h: "Forwarded", wantValid: true, wantNormalize: ForwardHeaderForwarded},
		{name: "mixed case x-real-ip accepted", h: "X-Real-IP", wantValid: true, wantNormalize: ForwardHeaderXRealIP},
		{name: "unknown value rejected", h: "x-forwarded-host", wantValid: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.h.Valid(); got != tc.wantValid {
				t.Errorf("Valid() = %v; want %v", got, tc.wantValid)
			}
			if tc.wantValid {
				if got := tc.h.normalized(); got != tc.wantNormalize {
					t.Errorf("normalized() = %q; want %q", got, tc.wantNormalize)
				}
			}
		})
	}
}

func TestParseForwardedFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		in       string
		wantHops []string
		wantOK   bool
	}{
		{name: "single unquoted", in: "for=192.0.2.60", wantHops: []string{"192.0.2.60"}, wantOK: true},
		{name: "single with other params", in: "for=192.0.2.60;proto=http;by=203.0.113.43", wantHops: []string{"192.0.2.60"}, wantOK: true},
		{name: "multi element", in: "for=192.0.2.60, for=198.51.100.17", wantHops: []string{"192.0.2.60", "198.51.100.17"}, wantOK: true},
		{name: "first for= of an element only", in: "for=192.0.2.60;for=198.51.100.17", wantHops: []string{"192.0.2.60"}, wantOK: true},
		{name: "quoted ipv6 with port", in: `for="[2001:db8:cafe::17]:4711"`, wantHops: []string{"2001:db8:cafe::17"}, wantOK: true},
		{name: "no for param", in: "by=203.0.113.43;proto=http", wantHops: nil, wantOK: false},
		{name: "empty", in: "", wantHops: nil, wantOK: false},
		// Unbracketed IPv4 with a port must have the port stripped via
		// strict netip.ParseAddrPort, not substring truncation.
		{name: "unbracketed ipv4 with port", in: "for=192.0.2.60:8080", wantHops: []string{"192.0.2.60"}, wantOK: true},
		// Unbracketed bare IPv6 (no port, no brackets) must not be mistaken
		// for "IP:port" — netip.ParseAddr succeeds on it directly, so it's
		// never routed through the ParseAddrPort/bracket-stripping paths.
		{name: "unbracketed bare ipv6 not mistaken for ip:port", in: "for=2001:db8::1", wantHops: []string{"2001:db8::1"}, wantOK: true},
		// Bracketed IPv6 with no port.
		{name: "bracketed ipv6 no port", in: "for=[2001:db8::1]", wantHops: []string{"2001:db8::1"}, wantOK: true},
		// Malformed values must be returned UNCHANGED (not truncated into a
		// valid-looking address) so they fail netip.ParseAddr in the caller
		// — see forwardedAddrOf and the review finding it fixes: truncating
		// "127.0.0.1:garbage" down to "127.0.0.1" would silently accept it
		// as trusted, since loopback is always trusted regardless of ranges.
		{name: "malformed ip:port passed through unchanged", in: "for=127.0.0.1:garbage", wantHops: []string{"127.0.0.1:garbage"}, wantOK: true},
		{name: "malformed bracket junk passed through unchanged", in: "for=127.0.0.1]junk", wantHops: []string{"127.0.0.1]junk"}, wantOK: true},
		{name: "bracket as sole character passed through unchanged", in: `for="]"`, wantHops: []string{"]"}, wantOK: true},
		{name: "colon-prefixed garbage passed through unchanged", in: "for=:8080", wantHops: []string{":8080"}, wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hops, ok := parseForwardedFor(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("parseForwardedFor(%q) ok = %v; want %v", tc.in, ok, tc.wantOK)
			}
			if len(hops) != len(tc.wantHops) {
				t.Fatalf("parseForwardedFor(%q) hops = %v; want %v", tc.in, hops, tc.wantHops)
			}
			for i, h := range hops {
				if h != tc.wantHops[i] {
					t.Errorf("hop[%d] = %q; want %q", i, h, tc.wantHops[i])
				}
			}
		})
	}
}

func TestSplitHostPortTolerant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input    string
		wantHost string
		wantPort string
	}{
		{"localhost:8080", "localhost", "8080"},
		{"[::1]:8080", "::1", "8080"},
		{"127.0.0.1:8080", "127.0.0.1", "8080"},
		{"localhost", "localhost", ""},
		{"[::1]", "::1", ""},
		{"[fe80::1]", "fe80::1", ""},
		{"  [::1]  ", "::1", ""},
		{"  localhost  ", "localhost", ""},
		{"  [::1]:8080  ", "::1", "8080"},
		{"  localhost:8080  ", "localhost", "8080"},
		{"127.0.0.1", "127.0.0.1", ""},
		{"[fe80::1%eth0]:8080", "fe80::1%eth0", "8080"},
		{"[fe80::1%eth0]", "fe80::1%eth0", ""},
		{"", "", ""},
		{"[]", "", ""},
		{" 127.0.0.1 : 8080 ", "127.0.0.1", "8080"},
		{"[ ::1 ]", "::1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			gotHost, gotPort := SplitHostPortTolerant(tc.input)
			if gotHost != tc.wantHost || gotPort != tc.wantPort {
				t.Errorf("SplitHostPortTolerant(%q) = (%q, %q); want (%q, %q)", tc.input, gotHost, gotPort, tc.wantHost, tc.wantPort)
			}
		})
	}
}

func TestParseHostIP_BareBracketedIPv6(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input  string
		wantIP string
		wantOK bool
	}{
		{"[::1]", "::1", true},
		{"[fe80::1]", "fe80::1", true},
		{"[::1]:8080", "::1", true},
		{"127.0.0.1:8080", "127.0.0.1", true},
		{"127.0.0.1", "127.0.0.1", true},
		{"invalid", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			addr, ok := parseHostIP(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("parseHostIP(%q) ok = %v; want %v", tc.input, ok, tc.wantOK)
			}
			if ok && addr.String() != tc.wantIP {
				t.Errorf("parseHostIP(%q) addr = %q; want %q", tc.input, addr.String(), tc.wantIP)
			}
		})
	}
}

func TestForwardedHeadersHops(t *testing.T) {
	t.Parallel()

	fh := forwardedHeaders{
		XForwardedFor: "192.168.1.1, 192.168.1.2",
		Forwarded:     "for=10.0.0.1, for=10.0.0.2",
		XRealIP:       "172.16.0.1",
	}

	// Test X-Forwarded-For selector
	hopsXFF, ok := fh.hops(ForwardHeaderXFF)
	if !ok || len(hopsXFF) != 2 || hopsXFF[0] != "192.168.1.1" || hopsXFF[1] != "192.168.1.2" {
		t.Errorf("hops(ForwardHeaderXFF) = %v, %v; want [192.168.1.1 192.168.1.2], true", hopsXFF, ok)
	}

	// Test Forwarded selector
	hopsFwd, ok := fh.hops(ForwardHeaderForwarded)
	if !ok || len(hopsFwd) != 2 || hopsFwd[0] != "10.0.0.1" || hopsFwd[1] != "10.0.0.2" {
		t.Errorf("hops(ForwardHeaderForwarded) = %v, %v; want [10.0.0.1 10.0.0.2], true", hopsFwd, ok)
	}

	// Test X-Real-IP selector
	hopsReal, ok := fh.hops(ForwardHeaderXRealIP)
	if !ok || len(hopsReal) != 1 || hopsReal[0] != "172.16.0.1" {
		t.Errorf("hops(ForwardHeaderXRealIP) = %v, %v; want [172.16.0.1], true", hopsReal, ok)
	}

	// Test empty header fallback
	fhEmpty := forwardedHeaders{}
	_, okEmpty := fhEmpty.hops(ForwardHeaderXFF)
	if okEmpty {
		t.Errorf("hops on empty headers returned ok=true, want ok=false")
	}
}

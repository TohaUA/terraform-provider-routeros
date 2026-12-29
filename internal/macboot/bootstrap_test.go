// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package macboot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/tlspin"
)

func TestQuoteRouterOSString(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "ether2", want: `"ether2"`},
		{in: "192.168.88.1/24", want: `"192.168.88.1/24"`},
		{in: "vlan-1_a.b:c@d", want: `"vlan-1_a.b:c@d"`},
		{in: `a\b"c$d?e`, want: `"a\5Cb\22c\24d\3Fe"`},
		{in: `x"; /system/reboot; :put "`, want: `"x\22\3B /system/reboot\3B :put \22"`},
		{in: "[:put 1]{}#~", want: `"\5B:put 1\5D\7B\7D\23\7E"`},
		{in: "порт", want: `"\D0\BF\D0\BE\D1\80\D1\82"`},
		{in: "bad\nline", wantErr: true},
		{in: "bad\rline", wantErr: true},
		{in: "bad\ttab", wantErr: true},
		{in: "bad\x00null", wantErr: true},
		{in: "bad\x1b[2Jescape", wantErr: true},
		{in: "bad\x7fdel", wantErr: true},
		{in: "bad\u0085c1", wantErr: true},
		{in: "bad\u009bcsi", wantErr: true},
		{in: string([]byte{0xff, 0xfe}), wantErr: true},
	}
	for _, tc := range tests {
		got, err := QuoteRouterOSString(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("QuoteRouterOSString(%q): expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("QuoteRouterOSString(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("QuoteRouterOSString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func FuzzQuoteRouterOSString(f *testing.F) {
	f.Add("ether2")
	f.Add(`a\b"c$d?e;[x]`)
	f.Add("порт 1")
	f.Add("\u009b\x00")
	f.Fuzz(func(t *testing.T, in string) {
		quoted, err := QuoteRouterOSString(in)
		if err != nil {
			return
		}
		if len(quoted) < 2 || quoted[0] != '"' || quoted[len(quoted)-1] != '"' {
			t.Fatalf("QuoteRouterOSString(%q) = %q is not in quotes", in, quoted)
		}
		body := quoted[1 : len(quoted)-1]
		if strings.ContainsFunc(body, func(r rune) bool { return r < ' ' || r > '~' || strings.ContainsRune(`"$?;[]{}()#`, r) }) {
			t.Fatalf("QuoteRouterOSString(%q) = %q contains a special character", in, quoted)
		}

		var decoded []byte
		for body != "" {
			if body[0] != '\\' {
				decoded, body = append(decoded, body[0]), body[1:]
				continue
			}
			if len(body) < 3 || strings.ToUpper(body[1:3]) != body[1:3] {
				t.Fatalf("QuoteRouterOSString(%q) = %q has a bad escape", in, quoted)
			}
			b, err := hex.DecodeString(body[1:3])
			if err != nil {
				t.Fatalf("QuoteRouterOSString(%q) = %q has a bad escape: %v", in, quoted, err)
			}
			decoded, body = append(decoded, b...), body[3:]
		}
		if string(decoded) != in {
			t.Fatalf("QuoteRouterOSString(%q) = %q, which RouterOS reads as %q", in, quoted, decoded)
		}
	})
}

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.88.1/24": "192.168.88.1/24",
		" 10.0.0.1/8 ":    "10.0.0.1/8",
		"10.0.0.0/31":     "10.0.0.0/31",
		"10.0.0.1/31":     "10.0.0.1/31",
		"10.0.0.255/32":   "10.0.0.255/32",
	} {
		if got, err := ParseAddress(in); err != nil || got.String() != want {
			t.Errorf("ParseAddress(%q) = %v, %v, want %s", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "192.168.88.1", "192.168.88.1/33", "192.168.088.1/24", "fe80::1/64", "::ffff:10.0.0.1/120",
		"10.0.0.0/24", "10.0.0.255/24", "0.0.0.0/0", "10.0.0.1/0", "0.1.2.3/8", "127.0.0.1/8", "224.0.0.1/24", "255.255.255.255/32",
		`10.0.0.1/24"; :put "`,
	} {
		if got, err := ParseAddress(in); err == nil {
			t.Errorf("ParseAddress(%q) = %v, want an error", in, got)
		}
	}
}

func TestCheckCertificateName(t *testing.T) {
	for _, name := range []string{"macboot-tls", "a", "Router_1.example"} {
		if err := CheckCertificateName(name); err != nil {
			t.Errorf("CheckCertificateName(%q) = %v", name, err)
		}
	}
	for _, name := range []string{"", "0", "*1", "a,b", "a b", "-a", `a"`, "a$b", "a\n", "сертифікат"} {
		if err := CheckCertificateName(name); err == nil {
			t.Errorf("CheckCertificateName(%q) accepted the name", name)
		}
	}
}

func TestBuildBootstrapScriptContainsNoSecrets(t *testing.T) {
	secret := "SuperSecretPassword!12345"
	cfg := BootstrapConfig{
		TargetInterface: "ether2",
		Address:         "172.30.99.2/24",
		Username:        "admin",
		Password:        secret,
		CertificateName: "macboot-tls",
		EnableAPISSL:    true,
	}
	script, err := BuildBootstrapScript(cfg, "deadbeef1234")
	if err != nil {
		t.Fatalf("BuildBootstrapScript failed: %v", err)
	}
	if strings.Contains(script, secret) {
		t.Fatalf("bootstrap script leaked password")
	}
	for _, menu := range []string{"/user", "password", "private-key", "secret"} {
		if strings.Contains(script, menu) {
			t.Fatalf("bootstrap script touches %q:\n%s", menu, script)
		}
	}
	if !strings.Contains(script, "www-ssl") || !strings.Contains(script, "api-ssl") {
		t.Fatalf("expected www-ssl and api-ssl configuration in script:\n%s", script)
	}
	commands, _, err := markedCommands(script)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range commands {
		if len(line) >= int(macTelnetTermWidth) {
			t.Fatalf("script line exceeds terminal width %d (%d): %s", macTelnetTermWidth, len(line), line)
		}
	}
}

func TestBuildBootstrapScriptRejects(t *testing.T) {
	valid := BootstrapConfig{TargetInterface: "ether2", Address: "172.30.99.2/24"}
	if _, err := BuildBootstrapScript(valid, "deadbeef1234"); err != nil {
		t.Fatalf("BuildBootstrapScript failed: %v", err)
	}
	for name, change := range map[string]func(*BootstrapConfig){
		"empty interface":   func(c *BootstrapConfig) { c.TargetInterface = " " },
		"control character": func(c *BootstrapConfig) { c.TargetInterface = "ether2\r/system/reboot" },
		"network address":   func(c *BootstrapConfig) { c.Address = "172.30.99.0/24" },
		"certificate name":  func(c *BootstrapConfig) { c.CertificateName = "*1" },
		"line too long":     func(c *BootstrapConfig) { c.TargetInterface = strings.Repeat("x", 150) },
	} {
		cfg := valid
		change(&cfg)
		if script, err := BuildBootstrapScript(cfg, "deadbeef1234"); err == nil {
			t.Errorf("%s: got a script, want an error:\n%s", name, script)
		}
	}
	if _, err := BuildBootstrapScript(valid, ""); err == nil {
		t.Error("an empty nonce was accepted")
	}
}

func TestParseBootstrapOutput(t *testing.T) {
	fp := strings.Repeat("ab", 32)
	raw := "echo :put (\"===MACBOOT-\" . \"BEGIN-n123===\")\r\n" +
		"===MACBOOT-BEGIN-n123===\r\n" +
		"[admin@MikroTik] > :put (\"fingerprint\" . \"=\" . [/certificate/get [/certificate/find name=$mbC] fingerprint])\r\n" +
		"fingerprint=" + strings.ToUpper(fp) + "\r\n" +
		"address=172.30.99.2/24\r\n" +
		"identity=MikroTik\r\n" +
		"version=7.25.2 (stable)\r\n" +
		"===MACBOOT-END-n123===\r\n" +
		"[admin@MikroTik] > "

	res, err := ParseBootstrapOutput(raw, "n123")
	if err != nil {
		t.Fatalf("ParseBootstrapOutput failed: %v", err)
	}
	if res.TLSFingerprint != fp {
		t.Fatalf("TLSFingerprint = %q, want %q", res.TLSFingerprint, fp)
	}
	if res.RouterAddress != "172.30.99.2" || res.Identity != "MikroTik" || res.RouterOSVersion != "7.25.2 (stable)" {
		t.Fatalf("unexpected result: %+v", res)
	}

	badInputs := []string{
		"",
		"===MACBOOT-BEGIN-n123===\nfingerprint=" + fp,
		"===MACBOOT-END-n123===",
		"===MACBOOT-BEGIN-other===\nfingerprint=" + fp + "\naddress=1.2.3.4/24\nidentity=r\nversion=7.25\n===MACBOOT-END-other===",
		"===MACBOOT-BEGIN-n123===\nfingerprint=bad\naddress=1.2.3.4/24\nidentity=r\nversion=7.25\n===MACBOOT-END-n123===",
		"===MACBOOT-BEGIN-n123===\nfingerprint=" + fp + "\naddress=1.2.3.4/24\nidentity=r\n===MACBOOT-END-n123===",
		// The last value must not win: whoever adds a line would choose the fingerprint.
		"===MACBOOT-BEGIN-n123===\nfingerprint=" + fp + "\naddress=1.2.3.4/24\nidentity=r\nversion=7.25\nfingerprint=" + strings.Repeat("cd", 32) + "\n===MACBOOT-END-n123===",
		"===MACBOOT-BEGIN-n123===\nfingerprint=" + fp + "\naddress=1.2.3.4/24\naddress=1.2.3.4/24\nidentity=r\nversion=7.25\n===MACBOOT-END-n123===",
		"===MACBOOT-BEGIN-n123===\n===MACBOOT-BEGIN-n123===\nfingerprint=" + fp + "\naddress=1.2.3.4/24\nidentity=r\nversion=7.25\n===MACBOOT-END-n123===",
		"fingerprint=" + fp + "\naddress=1.2.3.4/24\nidentity=r\nversion=7.25\n===MACBOOT-BEGIN-n123===\n===MACBOOT-END-n123===",
	}
	for i, bad := range badInputs {
		if _, err := ParseBootstrapOutput(bad, "n123"); err == nil {
			t.Fatalf("case %d: expected ParseBootstrapOutput error", i)
		}
	}

	res, err = ParseBootstrapOutput("===MACBOOT-BEGIN-n123===\nfingerprint="+fp+"\naddress=1.2.3.4/24\nidentity=a=\x1b]0;b\x07\nversion=\n===MACBOOT-END-n123===", "n123")
	if err != nil {
		t.Fatalf("ParseBootstrapOutput failed: %v", err)
	}
	if want := "a=\uFFFD]0;b\uFFFD"; res.Identity != want {
		t.Errorf("Identity = %q, want %q", res.Identity, want)
	}
}

func FuzzParseBootstrapOutput(f *testing.F) {
	f.Add("===MACBOOT-BEGIN-abc===\nfingerprint="+strings.Repeat("00", 32)+"\naddress=10.0.0.1/24\nidentity=r\nversion=7.25\n===MACBOOT-END-abc===", "abc")
	f.Fuzz(func(t *testing.T, raw, nonce string) {
		_, _ = ParseBootstrapOutput(raw, nonce)
	})
}

func TestBootstrapRefusesWithoutOptIn(t *testing.T) {
	_, err := Bootstrap(context.Background(), BootstrapConfig{
		Interface:       "eth0",
		MACAddress:      "54:05:AB:01:02:03",
		Address:         "172.30.99.2/24",
		TargetInterface: "ether2",
		Username:        "admin",
		AllowInsecureL2: false,
	})
	if !errors.Is(err, ErrInsecureL2Required) {
		t.Fatalf("expected ErrInsecureL2Required, got %v", err)
	}
}

func TestBootstrapChecksTheConfigurationFirst(t *testing.T) {
	valid := BootstrapConfig{
		Interface: "eth0", MACAddress: "54:05:AB:01:02:03", Address: "172.30.99.2/24", TargetInterface: "ether2", Username: "admin",
		AllowInsecureL2: true,
		openSession: func(context.Context, BootstrapConfig) (bootstrapSession, error) {
			return nil, errors.New("connected")
		},
	}
	if _, err := Bootstrap(context.Background(), valid); err == nil || err.Error() != "connected" {
		t.Fatalf("error = %v, want a valid configuration to connect", err)
	}
	for name, change := range map[string]func(*BootstrapConfig){
		"interface":        func(c *BootstrapConfig) { c.Interface = "" },
		"mac_address":      func(c *BootstrapConfig) { c.MACAddress = "54:05:AB:01:02" },
		"address":          func(c *BootstrapConfig) { c.Address = "172.30.99.255/24" },
		"target_interface": func(c *BootstrapConfig) { c.TargetInterface = "" },
		"username":         func(c *BootstrapConfig) { c.Username = "admin\x00root" },
		"certificate_name": func(c *BootstrapConfig) { c.CertificateName = "a b" },
		// Not the same as no expected fingerprint: that would turn the check off.
		"blank fingerprint": func(c *BootstrapConfig) { c.ExpectedTLSFingerprint = " " },
		"short fingerprint": func(c *BootstrapConfig) { c.ExpectedTLSFingerprint = "abcd" },
	} {
		cfg := valid
		change(&cfg)
		if _, err := Bootstrap(context.Background(), cfg); err == nil || err.Error() == "connected" {
			t.Errorf("%s: error = %v, want one before the connection", name, err)
		}
	}
}

// testBootstrap is a bootstrap of the fake router with the fake REST API behind its new address.
func testBootstrap(t *testing.T, router *fakeMACTelnetServer, rest *fakeREST) BootstrapConfig {
	t.Helper()
	loopIf := loopbackInterfaceName(t)

	return BootstrapConfig{
		Interface:       loopIf,
		MACAddress:      "54-05-ab-01-02-03",
		Address:         "172.30.99.2/24",
		TargetInterface: "ether2",
		Username:        router.username,
		Password:        router.password,
		AllowInsecureL2: true,
		Timeout:         20 * time.Second,
		restAddr:        strings.TrimPrefix(rest.URL, "https://"),
		openSession: func(ctx context.Context, cfg BootstrapConfig) (bootstrapSession, error) {
			return DialMACTelnet(ctx, MACTelnetOptions{
				Interface:      loopIf,
				TargetMAC:      cfg.MACAddress,
				Username:       cfg.Username,
				Password:       cfg.Password,
				Timeout:        cfg.Timeout,
				RemoteAddr:     router.conn.LocalAddr().String(),
				UnsafeRawDebug: cfg.UnsafeRawDebug,
				Logger:         cfg.Logger,
			})
		},
	}
}

func TestBootstrapIdempotentAndVerifiedOverPinnedTLS(t *testing.T) {
	password := "LabSecret!42"
	rest := startFakeREST(t, "admin", password)
	macSrv := startFakeMACTelnetServer(t, "admin", password, strings.ToUpper(rest.fingerprint))
	cfg := testBootstrap(t, macSrv, rest)

	// First run (TOFU, no expected fingerprint).
	res1, err := Bootstrap(context.Background(), cfg)
	if err != nil {
		t.Fatalf("first Bootstrap failed: %v", err)
	}
	if res1.TLSFingerprint != rest.fingerprint {
		t.Fatalf("TLSFingerprint = %q, want %q", res1.TLSFingerprint, rest.fingerprint)
	}
	if res1.RouterAddress != "172.30.99.2" || res1.Identity != "MikroTik" || res1.RouterOSVersion != "7.25.3 (stable)" {
		t.Fatalf("unexpected result: %+v", res1)
	}
	if res1.Warning == "" {
		t.Fatalf("expected TOFU warning when expected_tls_fingerprint is empty")
	}
	// Nothing proves yet that this is the router, so it must not get the password.
	if requests := rest.requests(); len(requests) == 0 || strings.Join(requests, "") != "" {
		t.Fatalf("Authorization headers = %q, want at least one request and no credentials", requests)
	}
	if services := macSrv.state().services; !slices.Equal(services, []string{"www-ssl"}) {
		t.Fatalf("services = %v, want only www-ssl", services)
	}

	// Second run (idempotent + pinned expected_tls_fingerprint).
	cfg.ExpectedTLSFingerprint = "sha256:" + strings.ToUpper(rest.fingerprint)
	cfg.EnableAPISSL = true
	res2, err := Bootstrap(context.Background(), cfg)
	if err != nil {
		t.Fatalf("second Bootstrap failed: %v", err)
	}
	if res2.TLSFingerprint != res1.TLSFingerprint {
		t.Fatalf("certificate rotated unexpectedly on second run")
	}
	if res2.Warning != "" {
		t.Fatalf("expected no TOFU warning when expected_tls_fingerprint is pinned, got %q", res2.Warning)
	}
	state := macSrv.state()
	if state.addrAdds != 1 || state.certAdds != 1 {
		t.Fatalf("two runs added %d addresses and %d certificates, want one of each", state.addrAdds, state.certAdds)
	}
	if !slices.Contains(state.services, "api-ssl") {
		t.Fatalf("services = %v, want api-ssl too", state.services)
	}
	if len(state.vars) != 0 {
		t.Fatalf("the script left variables behind: %v", state.vars)
	}
	if requests := rest.requests(); requests[len(requests)-1] == "" {
		t.Fatalf("the pinned run did not check the login over TLS")
	}

	commands, _ := macSrv.sent()
	if all := strings.Join(commands, "\n"); strings.Contains(all, password) || strings.Contains(all, hex.EncodeToString([]byte(password))) {
		t.Fatalf("a command contains the password:\n%s", all)
	}
}

func TestBootstrapFingerprintMismatchFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		option func(*fakeMACTelnetServer)
		want   string
	}{
		{"other certificate", func(s *fakeMACTelnetServer) { s.certSet, s.certSigned = true, true }, "fingerprint mismatch"},
		{"no certificate", func(*fakeMACTelnetServer) {}, "no signed certificate"},
		{"unsigned certificate", func(s *fakeMACTelnetServer) { s.certSet = true }, "no signed certificate"},
		{"two fingerprints", func(s *fakeMACTelnetServer) {
			s.override = map[string]string{":foreach": "fingerprint=" + strings.Repeat("AA", 32) + "\r\nfingerprint=" + strings.Repeat("BB", 32)}
		}, "more than one fingerprint"},
		{"garbage", func(s *fakeMACTelnetServer) {
			s.override = map[string]string{":foreach": "fingerprint=bad"}
		}, "invalid fingerprint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest := startFakeREST(t, "admin", "")
			router := startFakeMACTelnetServer(t, "admin", "", strings.Repeat("AA", 32), tc.option)
			cfg := testBootstrap(t, router, rest)
			cfg.ExpectedTLSFingerprint = strings.Repeat("BB", 32)

			_, err := Bootstrap(context.Background(), cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Nothing was changed") {
				t.Fatalf("error = %v, want one with %q that says nothing was changed", err, tc.want)
			}
			if _, changes := router.sent(); len(changes) != 0 {
				t.Errorf("the router received changes before the check: %q", changes)
			}
			if len(rest.requests()) != 0 {
				t.Errorf("REST verification must not run after fingerprint mismatch")
			}
		})
	}
}

// The certificate can change between the check and the end of the script.
func TestBootstrapComparesTheFingerprintAgain(t *testing.T) {
	expected := strings.Repeat("bb", 32)
	rest := startFakeREST(t, "admin", "")
	router := startFakeMACTelnetServer(t, "admin", "", expected, func(s *fakeMACTelnetServer) {
		s.certSet, s.certSigned = true, true
		s.override = map[string]string{"[/certificate/get [/certificate/find": "fingerprint=" + rest.fingerprint}
	})
	cfg := testBootstrap(t, router, rest)
	cfg.ExpectedTLSFingerprint = expected

	_, err := Bootstrap(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("expected fingerprint mismatch error, got %v", err)
	}
	if len(rest.requests()) != 0 {
		t.Fatalf("REST verification must not run after fingerprint mismatch")
	}
}

func TestBootstrapRejectsAnotherCertificateOnTheEndpoint(t *testing.T) {
	rest := startFakeREST(t, "admin", "")
	router := startFakeMACTelnetServer(t, "admin", "", strings.Repeat("AA", 32), func(s *fakeMACTelnetServer) { s.certSet, s.certSigned = true, true })
	cfg := testBootstrap(t, router, rest)
	cfg.ExpectedTLSFingerprint = strings.Repeat("aa", 32)

	if _, err := Bootstrap(context.Background(), cfg); !errors.Is(err, tlspin.ErrMismatch) {
		t.Fatalf("error = %v, want tlspin.ErrMismatch", err)
	}
	if requests := rest.requests(); len(requests) != 0 {
		t.Fatalf("the endpoint got %d requests although its certificate is wrong", len(requests))
	}
}

// Whoever answers for the router must not be able to choose the host that gets the check.
func TestBootstrapRejectsAnotherAddress(t *testing.T) {
	rest := startFakeREST(t, "admin", "")
	router := startFakeMACTelnetServer(t, "admin", "", rest.fingerprint, func(s *fakeMACTelnetServer) {
		s.override = map[string]string{`:put ("address"`: "address=203.0.113.5/24"}
	})

	_, err := Bootstrap(context.Background(), testBootstrap(t, router, rest))
	if err == nil || !strings.Contains(err.Error(), "203.0.113.5/24") {
		t.Fatalf("error = %v, want one that names the reported address", err)
	}
	if requests := rest.requests(); len(requests) != 0 {
		t.Errorf("got %d REST requests, want none", len(requests))
	}
}

func TestBootstrapReportsADisabledAddress(t *testing.T) {
	rest := startFakeREST(t, "admin", "")
	router := startFakeMACTelnetServer(t, "admin", "", rest.fingerprint, func(s *fakeMACTelnetServer) { s.addrDisabled = true })
	_, err := Bootstrap(context.Background(), testBootstrap(t, router, rest))
	if err == nil || !strings.Contains(err.Error(), "the address exists but is disabled") {
		t.Fatalf("got error %v, want one about the disabled address", err)
	}
	if _, changes := router.sent(); len(changes) != 0 {
		t.Errorf("the router was changed: %q", changes)
	}
}

func TestBootstrapStopsAtTheFirstFailedCommand(t *testing.T) {
	for name, failOn := range map[string]string{"address": "/ip/address/add", "signing": "/certificate/sign"} {
		t.Run(name, func(t *testing.T) {
			rest := startFakeREST(t, "admin", "")
			router := startFakeMACTelnetServer(t, "admin", "", rest.fingerprint, func(s *fakeMACTelnetServer) { s.failOn = failOn })

			_, err := Bootstrap(context.Background(), testBootstrap(t, router, rest))
			if err == nil || !strings.Contains(err.Error(), "failure: the fake router refuses this") {
				t.Fatalf("error = %v, want the message of the router", err)
			}
			commands, _ := router.sent()
			if !strings.Contains(commands[len(commands)-2], failOn) || commands[len(commands)-1] != cleanupScript {
				t.Errorf("commands = %q, want the failed one and then only the cleanup", commands)
			}
			if state := router.state(); len(state.services) != 0 || len(state.vars) != 0 {
				t.Errorf("services = %v, variables = %v, want none", state.services, state.vars)
			}
		})
	}
}

// neverSigns removes the command that signs, so the certificate stays a template.
type neverSigns struct{ bootstrapSession }

func (s neverSigns) Exec(ctx context.Context, script string) (string, error) {
	return s.bootstrapSession.Exec(ctx, strings.Replace(script, "/certificate/sign $mbC", "", 1))
}

func TestBootstrapReportsAnUnsignedCertificate(t *testing.T) {
	rest := startFakeREST(t, "admin", "")
	router := startFakeMACTelnetServer(t, "admin", "", rest.fingerprint)
	cfg := testBootstrap(t, router, rest)
	open := cfg.openSession
	cfg.openSession = func(ctx context.Context, cfg BootstrapConfig) (bootstrapSession, error) {
		sess, err := open(ctx, cfg)
		return neverSigns{sess}, err
	}

	_, err := Bootstrap(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "certificate was not signed") {
		t.Fatalf("error = %v, want one about the unsigned certificate", err)
	}
	if services := router.state().services; len(services) != 0 {
		t.Errorf("services %v got a certificate that is not signed", services)
	}
}

func TestVerifyBootstrappedREST(t *testing.T) {
	login := &basicAuth{username: "admin"}
	for _, tc := range []struct {
		name        string
		status      int
		header      string
		body        string
		credentials *basicAuth
		wantErr     string
	}{
		{name: "login asked for", status: 401, header: `Basic realm="x"`},
		{name: "other login", status: 401, header: "Bearer", wantErr: "HTTP 401"},
		{name: "REST turned off", status: 403, wantErr: "HTTP 403"},
		{name: "no login needed", status: 200, body: "{}", wantErr: "HTTP 200"},
		{name: "redirect", status: 302, wantErr: "HTTP 302"},
		{name: "logged in", status: 200, body: `{"version":"7.25.3"}`, credentials: login},
		{name: "login refused", status: 401, header: "Basic", credentials: login, wantErr: "HTTP 401"},
		{name: "redirect with a login", status: 302, credentials: login, wantErr: "HTTP 302"},
		{name: "not REST", status: 200, body: "<html>", credentials: login, wantErr: "invalid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, _, ok := r.BasicAuth(); ok != (tc.credentials != nil) {
					t.Errorf("request with credentials = %v", ok)
				}
				w.Header().Set("Location", "/elsewhere")
				if tc.header != "" {
					w.Header().Set("WWW-Authenticate", tc.header)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			sum := sha256.Sum256(srv.Certificate().Raw)

			err := verifyBootstrappedREST(context.Background(), strings.TrimPrefix(srv.URL, "https://"), hex.EncodeToString(sum[:]), tc.credentials)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// refusingListener closes its first connections, like a service that is still starting.
type refusingListener struct {
	net.Listener
	refuse int
}

func (l *refusingListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil || l.refuse == 0 {
			return conn, err
		}
		l.refuse--
		_ = conn.Close()
	}
}

func TestVerifyBootstrappedRESTWaitsForTheService(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "Basic")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	srv.Listener = &refusingListener{Listener: srv.Listener, refuse: 12}
	srv.StartTLS()
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := verifyBootstrappedREST(ctx, srv.Listener.Addr().String(), hex.EncodeToString(sum[:]), nil); err != nil {
		t.Errorf("error = %v, want the check to wait until the service answers", err)
	}
}

func TestVerifyBootstrappedRESTStopsAtTheTimeLimit(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// The reason helps more than "deadline exceeded".
	if err := verifyBootstrappedREST(ctx, address, strings.Repeat("aa", 32), nil); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("error = %v, want the refused connection", err)
	}
}

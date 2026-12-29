// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package macboot

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/tlspin"
)

const (
	// NonceEnvelopeBeginPrefix marks the start of structured bootstrap output.
	NonceEnvelopeBeginPrefix = "===MACBOOT-BEGIN-"
	// NonceEnvelopeEndPrefix marks the end of structured bootstrap output.
	NonceEnvelopeEndPrefix = "===MACBOOT-END-"
	// DefaultCertificateName is the default RouterOS certificate name created by bootstrap.
	DefaultCertificateName = "macboot-tls"
	// DefaultBootstrapTimeout covers the login, up to ten seconds of waiting for the certificate, and the HTTPS check.
	DefaultBootstrapTimeout = 60 * time.Second

	// cleanupScript clears the variables of the bootstrap script. They would stay in the router until its next restart.
	cleanupScript = ":set mbA; :set mbC; :set mbI"
)

// ErrInsecureL2Required is returned when a caller attempts MAC-Telnet bootstrap
// without explicitly opting in via AllowInsecureL2.
var ErrInsecureL2Required = errors.New("refusing layer-2 MAC-Telnet bootstrap: allow_insecure_l2 must be explicitly set to true")

var certificateNameRegexp = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)

// BootstrapConfig configures a layer-2 MAC-Telnet bootstrap run.
type BootstrapConfig struct {
	Interface              string
	MACAddress             string
	Address                string
	TargetInterface        string
	Username               string
	Password               string
	AllowInsecureL2        bool
	ExpectedTLSFingerprint string
	CertificateName        string
	EnableAPISSL           bool
	Timeout                time.Duration
	StrictPin              bool
	UnsafeRawDebug         bool
	Logger                 func(format string, args ...any)

	// Test hooks (unexported so external callers use real MAC-Telnet + HTTPS REST).
	openSession func(ctx context.Context, cfg BootstrapConfig) (bootstrapSession, error)
	restAddr    string // host:port override for TLS REST verification tests
}

type bootstrapSession interface {
	Exec(ctx context.Context, script string) (string, error)
	Close() error
}

// BootstrapResult contains the verified outputs of a layer-2 bootstrap.
type BootstrapResult struct {
	TLSFingerprint  string `json:"tls_fingerprint"`
	Address         string `json:"address"`
	RouterAddress   string `json:"router_address"`
	Identity        string `json:"identity"`
	RouterOSVersion string `json:"routeros_version"`
	Warning         string `json:"warning,omitempty"`
}

// QuoteRouterOSString returns s as a double-quoted RouterOS string. Everything except letters, digits and a few harmless
// characters becomes a \XX escape, so no value can end the string or start a variable or command.
// See https://manual.mikrotik.com/docs/developer-guides/scripting/
func QuoteRouterOSString(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", errors.New("string is not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("control character 0x%02x is not allowed in RouterOS string", r)
		}
	}

	var b strings.Builder
	b.WriteByte('"')
	for i := range len(s) {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte(" -_./:@", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\%02X`, c)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// ParseAddress accepts an IPv4 address with a prefix length that a router interface can have.
func ParseAddress(s string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || !prefix.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("address %q must be an IPv4 address with a prefix length, for example 192.168.88.1/24", s)
	}

	ip, bits := prefix.Addr().As4(), prefix.Bits()
	if bits == 0 || ip[0] == 0 || ip[0] == 127 || ip[0] >= 224 {
		return netip.Prefix{}, fmt.Errorf("address %q is not a unicast address for an interface", s)
	}
	if bits < 31 {
		hostMask := uint32(1)<<(32-bits) - 1
		host := binary.BigEndian.Uint32(ip[:]) & hostMask
		if host == 0 || host == hostMask {
			return netip.Prefix{}, fmt.Errorf("address %q is the network or broadcast address of its subnet", s)
		}
	}

	return prefix, nil
}

// CheckCertificateName rejects names that RouterOS commands could read as an item number, an internal ID or a list.
func CheckCertificateName(name string) error {
	if !certificateNameRegexp.MatchString(name) {
		return fmt.Errorf("certificate name %q must start with a letter and contain only letters, digits, '-', '_' and '.'", name)
	}
	return nil
}

// parseEnvelope returns the values between the markers with this nonce. The echo of the commands, which is between the
// markers too, never has one of the keys in front of a "=".
func parseEnvelope(raw, nonce string) (map[string]string, error) {
	if nonce == "" || strings.ContainsAny(nonce, " \t\r\n") {
		return nil, errors.New("invalid bootstrap nonce")
	}

	beginMarker := NonceEnvelopeBeginPrefix + nonce + "==="
	endMarker := NonceEnvelopeEndPrefix + nonce + "==="
	values := make(map[string]string)
	foundBegin := false

	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	for line := range strings.SplitSeq(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case beginMarker:
			if foundBegin {
				return nil, errors.New("duplicate bootstrap begin marker")
			}
			foundBegin = true
			continue
		case endMarker:
			if !foundBegin {
				return nil, errors.New("bootstrap end marker appeared without matching begin marker")
			}
			return values, nil
		}
		if !foundBegin {
			continue
		}

		key, value, _ := strings.Cut(trimmed, "=")
		switch key {
		case "fingerprint", "address", "identity", "version":
			if _, ok := values[key]; ok {
				return nil, fmt.Errorf("bootstrap output has more than one %s", key)
			}
			values[key] = strings.TrimSpace(value)
		}
	}

	if !foundBegin {
		return nil, errors.New("missing bootstrap begin marker")
	}
	return nil, errors.New("missing bootstrap end marker")
}

// ParseBootstrapOutput parses key=value bootstrap metadata strictly bounded by
// matching nonce begin/end markers.
func ParseBootstrapOutput(raw string, nonce string) (BootstrapResult, error) {
	values, err := parseEnvelope(raw, nonce)
	if err != nil {
		return BootstrapResult{}, err
	}
	for _, key := range []string{"fingerprint", "address", "identity", "version"} {
		if _, ok := values[key]; !ok {
			return BootstrapResult{}, fmt.Errorf("bootstrap output missing %s", key)
		}
	}

	fingerprint, err := tlspin.Normalize(values["fingerprint"])
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("bootstrap output invalid fingerprint: %w", err)
	}
	address, err := ParseAddress(values["address"])
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("bootstrap output invalid: %w", err)
	}

	return BootstrapResult{
		TLSFingerprint:  fingerprint,
		Address:         address.String(),
		RouterAddress:   address.Addr().String(),
		Identity:        printableText(values["identity"]),
		RouterOSVersion: printableText(values["version"]),
	}, nil
}

// envelopeLines are the commands that print the markers. They split the markers, so that their echo does not match.
func envelopeLines(nonce string) (begin, end string, err error) {
	if nonce == "" || strings.ContainsAny(nonce, " \t\r\n") {
		return "", "", errors.New("nonce must be non-empty and contain no whitespace")
	}
	qNonce, err := QuoteRouterOSString(nonce)
	if err != nil {
		return "", "", fmt.Errorf("nonce: %w", err)
	}
	return `:put ("===MACBOOT-" . "BEGIN-" . ` + qNonce + ` . "===")`, `:put ("===MACBOOT-" . "END-" . ` + qNonce + ` . "===")`, nil
}

// buildFingerprintScript constructs a script that prints the fingerprint of an existing certificate. It does not touch
// the configuration of the router.
func buildFingerprintScript(certName, nonce string) (string, error) {
	begin, end, err := envelopeLines(nonce)
	if err != nil {
		return "", err
	}
	qCert, err := QuoteRouterOSString(certName)
	if err != nil {
		return "", fmt.Errorf("certificate_name: %w", err)
	}

	return checkedScript([]string{
		":global mbC " + qCert,
		begin,
		`:foreach i in=[/certificate/find name=$mbC] do={:put ("fingerprint" . "=" . [/certificate/get $i fingerprint])}`,
		end,
		":set mbC",
	})
}

// BuildBootstrapScript constructs an idempotent RouterOS CLI script to assign
// an IPv4 address, create/sign a TLS server certificate if absent, enable
// www-ssl (and optionally api-ssl), and print structured metadata wrapped in
// nonce markers. The script never includes any password or secret.
func BuildBootstrapScript(cfg BootstrapConfig, nonce string) (string, error) {
	if strings.TrimSpace(cfg.TargetInterface) == "" {
		return "", errors.New("target_interface must not be empty")
	}
	address, err := ParseAddress(cfg.Address)
	if err != nil {
		return "", err
	}
	certName := cfg.CertificateName
	if certName == "" {
		certName = DefaultCertificateName
	}
	if err := CheckCertificateName(certName); err != nil {
		return "", err
	}
	begin, end, err := envelopeLines(nonce)
	if err != nil {
		return "", err
	}

	qIface, err := QuoteRouterOSString(strings.TrimSpace(cfg.TargetInterface))
	if err != nil {
		return "", fmt.Errorf("target_interface: %w", err)
	}
	qAddr, err := QuoteRouterOSString(address.String())
	if err != nil {
		return "", fmt.Errorf("address: %w", err)
	}
	qCert, err := QuoteRouterOSString(certName)
	if err != nil {
		return "", fmt.Errorf("certificate_name: %w", err)
	}

	const unsigned = `[:len [/certificate/find where name=$mbC and fingerprint~"."]]=0`
	lines := []string{
		":global mbI " + qIface,
		":global mbA " + qAddr,
		":global mbC " + qCert,
		`:if ([:len [/ip/address/find address=$mbA interface=$mbI disabled=yes]]>0) do={:error "the address exists but is disabled"}`,
		`:if ([:len [/ip/address/find address=$mbA interface=$mbI]]=0) do={/ip/address/add address=$mbA interface=$mbI}`,
		// The same parameters as in .github/scripts/setup_routeros.go, which www-ssl is known to accept.
		`:if ([:len [/certificate/find name=$mbC]]=0) do={/certificate/add name=$mbC common-name=$mbC key-size=prime256v1}`,
		`:if (` + unsigned + `) do={/certificate/sign $mbC}`,
		`:for i from=1 to=20 do={:if (` + unsigned + `) do={:delay 500ms}}`,
		`:if (` + unsigned + `) do={:error "certificate was not signed"}`,
	}
	// The menu also lists open connections under the name of their service.
	services := []string{"www-ssl"}
	if cfg.EnableAPISSL {
		services = append(services, "api-ssl")
	}
	for _, service := range services {
		lines = append(lines, `/ip/service/set [/ip/service/find name="`+service+`" dynamic=no] certificate=$mbC disabled=no`)
	}
	lines = append(lines,
		begin,
		`:put ("fingerprint" . "=" . [/certificate/get [/certificate/find name=$mbC] fingerprint])`,
		`:put ("address" . "=" . [/ip/address/get ([/ip/address/find address=$mbA interface=$mbI]->0) address])`,
		`:put ("identity" . "=" . [/system/identity/get name])`,
		`:put ("version" . "=" . [/system/resource/get version])`,
		end,
	)

	return checkedScript(lines)
}

// checkedScript fails before the router is contacted if Exec would refuse a line.
func checkedScript(lines []string) (string, error) {
	script := strings.Join(lines, "\n")
	if _, _, err := markedCommands(script); err != nil {
		return "", err
	}
	return script, nil
}

// Bootstrap executes a layer-2 MAC-Telnet bootstrap against a RouterOS device
// and verifies the resulting HTTPS REST endpoint over pinned TLS.
func Bootstrap(ctx context.Context, cfg BootstrapConfig) (BootstrapResult, error) {
	if !cfg.AllowInsecureL2 {
		return BootstrapResult{}, ErrInsecureL2Required
	}
	if strings.TrimSpace(cfg.Interface) == "" {
		return BootstrapResult{}, errors.New("interface must not be empty")
	}
	mac, err := NormalizeMAC(cfg.MACAddress)
	if err != nil {
		return BootstrapResult{}, err
	}
	cfg.MACAddress = mac

	if strings.TrimSpace(cfg.Username) == "" || strings.ContainsFunc(cfg.Username, unicode.IsControl) {
		return BootstrapResult{}, errors.New("username must not be empty or contain control characters")
	}
	if cfg.CertificateName == "" {
		cfg.CertificateName = DefaultCertificateName
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultBootstrapTimeout
	}
	address, err := ParseAddress(cfg.Address)
	if err != nil {
		return BootstrapResult{}, err
	}

	pinned := cfg.ExpectedTLSFingerprint != ""
	if pinned {
		cfg.ExpectedTLSFingerprint, err = tlspin.Normalize(cfg.ExpectedTLSFingerprint)
		if err != nil {
			return BootstrapResult{}, fmt.Errorf("invalid expected_tls_fingerprint: %w", err)
		}
	}

	bootCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	res, err := configureRouter(bootCtx, cfg)
	if err != nil {
		return BootstrapResult{}, err
	}
	if res.Address != address.String() {
		return BootstrapResult{}, fmt.Errorf("the router reported the address %s, expected %s", res.Address, address)
	}

	// Without a fingerprint from another source, the certificate can be that of an impostor. The password must not go there.
	var credentials *basicAuth
	if pinned {
		credentials = &basicAuth{username: cfg.Username, password: cfg.Password}
	}
	targetAddr := cfg.restAddr
	if targetAddr == "" {
		targetAddr = net.JoinHostPort(address.Addr().String(), "443")
	}
	if err := verifyBootstrappedREST(bootCtx, targetAddr, res.TLSFingerprint, credentials); err != nil {
		return BootstrapResult{}, fmt.Errorf("the router was configured, but the check of its HTTPS REST endpoint failed: %w", err)
	}

	if !pinned {
		res.Warning = UnverifiedFingerprintWarning
	}

	return res, nil
}

// UnverifiedFingerprintWarning goes to users who gave no expected fingerprint.
const UnverifiedFingerprintWarning = "No expected TLS fingerprint was given, so nothing proves that the returned fingerprint belongs to this router. " +
	"First compare it with the one the router shows over another channel, for example \"/certificate/print detail\" on the serial console. " +
	"Rotate the router admin password only after that: before the comparison, the new password could go to an impostor."

func configureRouter(ctx context.Context, cfg BootstrapConfig) (BootstrapResult, error) {
	nonce, err := randomHexNonce(16)
	if err != nil {
		return BootstrapResult{}, err
	}
	script, err := BuildBootstrapScript(cfg, nonce)
	if err != nil {
		return BootstrapResult{}, err
	}

	open := cfg.openSession
	if open == nil {
		open = openMACTelnetSession
	}
	sess, err := open(ctx, cfg)
	if err != nil {
		return BootstrapResult{}, err
	}
	defer func() { _ = sess.Close() }()

	if cfg.ExpectedTLSFingerprint != "" {
		if err := checkExistingCertificate(ctx, sess, cfg); err != nil {
			return BootstrapResult{}, fmt.Errorf("%w. Nothing was changed on the router", err)
		}
	}

	rawOut, err := sess.Exec(ctx, script)
	_, _ = sess.Exec(ctx, cleanupScript)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("the bootstrap script stopped, and the router can be partly configured. It is safe to run it again: %w", err)
	}
	res, err := ParseBootstrapOutput(rawOut, nonce)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("parse bootstrap output: %w (output=%s)", err, sanitizePromptTail(rawOut))
	}
	if cfg.ExpectedTLSFingerprint != "" {
		if err := compareFingerprint(res.TLSFingerprint, cfg.ExpectedTLSFingerprint); err != nil {
			return BootstrapResult{}, err
		}
	}

	return res, nil
}

// checkExistingCertificate runs before the first change, so that a wrong router stays as it was.
func checkExistingCertificate(ctx context.Context, sess bootstrapSession, cfg BootstrapConfig) error {
	nonce, err := randomHexNonce(16)
	if err != nil {
		return err
	}
	script, err := buildFingerprintScript(cfg.CertificateName, nonce)
	if err != nil {
		return err
	}
	rawOut, err := sess.Exec(ctx, script)
	if err != nil {
		return fmt.Errorf("read the certificate fingerprint: %w", err)
	}
	values, err := parseEnvelope(rawOut, nonce)
	if err != nil {
		return fmt.Errorf("read the certificate fingerprint: %w (output=%s)", err, sanitizePromptTail(rawOut))
	}
	if values["fingerprint"] == "" {
		return fmt.Errorf("expected_tls_fingerprint is set, but the router has no signed certificate named %q", cfg.CertificateName)
	}
	got, err := tlspin.Normalize(values["fingerprint"])
	if err != nil {
		return fmt.Errorf("the router returned an invalid fingerprint: %w", err)
	}

	return compareFingerprint(got, cfg.ExpectedTLSFingerprint)
}

func compareFingerprint(got, expected string) error {
	if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		return fmt.Errorf("bootstrap TLS fingerprint mismatch: router presented %s, expected %s", got, expected)
	}
	return nil
}

func openMACTelnetSession(ctx context.Context, cfg BootstrapConfig) (bootstrapSession, error) {
	return DialMACTelnet(ctx, MACTelnetOptions{
		Interface:      cfg.Interface,
		TargetMAC:      cfg.MACAddress,
		Username:       cfg.Username,
		Password:       cfg.Password,
		Timeout:        cfg.Timeout,
		StrictPin:      cfg.StrictPin,
		UnsafeRawDebug: cfg.UnsafeRawDebug,
		Logger:         cfg.Logger,
	})
}

func randomHexNonce(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	return hex.EncodeToString(b), nil
}

type basicAuth struct {
	username, password string
}

// verifyBootstrappedREST waits until the REST API answers behind the certificate with this fingerprint. The time limit is
// that of the context. Without credentials, the answer to expect is the documented 401 with "WWW-Authenticate: Basic".
func verifyBootstrappedREST(ctx context.Context, hostPort, fingerprint string, credentials *basicAuth) error {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify:    true, // VerifyPeerCertificate checks the leaf certificate instead.
			VerifyPeerCertificate: tlspin.VerifyPeerCertificate(fingerprint),
		},
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport:     transport,
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	const path = "/rest/system/resource"
	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+hostPort+path, nil)
		if err != nil {
			return err
		}
		if credentials != nil {
			req.SetBasicAuth(credentials.username, credentials.password)
		}
		req.Header.Set("Accept", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, tlspin.ErrMismatch) {
				return err
			}
			// The service needs time to start. At the end of the time limit, the error before it says more.
			if lastErr == nil || ctx.Err() == nil {
				lastErr = err
			}
			select {
			case <-ctx.Done():
				return lastErr
			case <-time.After(300 * time.Millisecond):
			}
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()

		if credentials == nil {
			scheme, _, _ := strings.Cut(resp.Header.Get("WWW-Authenticate"), " ")
			if resp.StatusCode != http.StatusUnauthorized || !strings.EqualFold(scheme, "Basic") {
				return fmt.Errorf("%s returned HTTP %d to a request without credentials, expected 401 with Basic authentication", path, resp.StatusCode)
			}
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("read %s response: %w", path, readErr)
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s returned HTTP %d", path, resp.StatusCode)
		}
		var parsed map[string]any
		if err := json.Unmarshal(body, &parsed); err != nil {
			return fmt.Errorf("invalid JSON from %s: %w", path, err)
		}
		return nil
	}
}

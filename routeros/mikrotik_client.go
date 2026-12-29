package routeros

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-routeros/routeros/v3"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

type Client interface {
	GetExtraParams() *ExtraParams
	GetTransport() TransportType
	SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error
}

type crudMethod int

const (
	crudUnknown crudMethod = iota
	crudCreate
	crudRead
	crudUpdate
	crudDelete
	crudPost
	crudImport
	crudSign
	crudSignViaScep
	crudRemove
	crudRevoke
	crudMove
	crudStart
	crudStop
	crudGenerateKey
	crudExecute // execute the exact console path; do not append a CRUD command
)

type ExtraParams struct {
	SuppressSysODelWarn bool
	ActiveService       string
	ActivePort          int
	ActiveHost          string
	ClientSourceIP      string
}

// Provider configuration happens many times in one process: the acceptance
// suite configures once per test case, and a long-lived worker reconfigures on
// every run. Two defects met here.
//
// Every configuration used to dial a fresh API session and build a fresh
// http.Transport, and nothing released either -- the only Close in the provider
// was on a response body. One timed-out acceptance run against 7.24 was holding
// 1,109 open API sessions when it died.
//
// And the API client ran go-routeros in asynchronous mode, which registers a
// reply's tag only after the request has gone out. A reply that arrives inside
// that window is discarded and its caller waits for ever
// (go-routeros/routeros#33), while cancelling a request instead tears down the
// reader every other request on the session depends on (#34). The goroutine
// dumps of three wedged runs each show one request blocked on a reply that had
// already been thrown away, with its socket idle.
//
// Sessions are therefore pooled per credential set, run synchronously, lent to
// one request at a time, and bounded by a deadline on the socket. A synchronous
// session has no tag table to race, exclusive use means nothing interleaves on
// it, and a request that overruns costs its own session and nobody else's.
var (
	connectionMu    sync.Mutex
	apiPools        = map[string]*apiPool{}
	restConnections = map[string]*http.Client{}
)

const (
	// apiPoolSize bounds the sessions opened to one router for one credential
	// set. Requests beyond it wait for a session to come back.
	apiPoolSize = 4

	// apiIdleProbeAfter is how long a session may sit idle before it is checked
	// on its way out of the pool. The router may have restarted in the meantime,
	// and a request should not be the thing that finds out.
	apiIdleProbeAfter = 30 * time.Second
)

func boolKey(v bool) string {
	if v {
		return "1"
	}

	return "0"
}

// connectionKey identifies a credential set. Every part is terminated so
// adjacent fields cannot shift into one another, and the result is hashed so the
// registry's keys never spell out a password if they are ever logged or printed.
// The hash does not keep the password out of memory: a pool's dialer holds it to
// log in again, just as ApiClient and RestClient hold it for their lifetime.
func connectionKey(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}

	return hex.EncodeToString(h.Sum(nil))
}

// apiSession is one logged-in API session, lent to a single request at a time.
type apiSession struct {
	conn       net.Conn
	client     *routeros.Client
	lastUsed   time.Time
	generation int
}

// run sends one command and reads its reply, bounded by a deadline on the
// socket, so a reply that never comes is an error rather than a hang. The
// deadline is set afresh on every run, so one left over from an earlier request
// never applies to the next.
func (s *apiSession) run(sentence []string, timeout time.Duration) (*routeros.Reply, error) {
	if err := s.conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}

	return s.client.RunArgs(sentence)
}

// runContext is run for a command with its own limit: the deadline of ctx applies when it has one, and cancelling ctx
// interrupts the read. It reports whether the session can be lent again.
func (s *apiSession) runContext(ctx context.Context, sentence []string, timeout time.Duration) (*routeros.Reply, bool, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(timeout)
	}
	if err := s.conn.SetDeadline(deadline); err != nil {
		return nil, false, err
	}
	stop := interruptOnDone(ctx, s.conn)

	reply, err := s.client.RunArgs(sentence)
	usable := stop() && sessionUsable(err)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%w: %w", ctx.Err(), err)
	}

	return reply, usable, err
}

// interruptOnDone makes every read and write on conn fail once ctx is done. The returned function ends that and reports
// whether conn was left alone. Set the deadline of conn before calling it, or that deadline undoes the interruption.
func interruptOnDone(ctx context.Context, conn net.Conn) (stop func() bool) {
	return context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
}

func (s *apiSession) close() error {
	return s.client.Close()
}

// sessionUsable reports whether a session can serve another request after the
// one that returned err. A !trap is RouterOS declining the command: the reply
// still ends in !done and the session stays in step. Anything else -- a
// timeout, a dropped socket, !fatal, a reply word the client does not know --
// leaves the session's place in the byte stream unknown, and the next request
// would read someone else's answer.
func sessionUsable(err error) bool {
	if err == nil {
		return true
	}

	var deviceErr *routeros.DeviceError

	return errors.As(err, &deviceErr) && deviceErr.Sentence != nil && deviceErr.Sentence.Word == "!trap"
}

type apiDialer func(ctx context.Context, timeout time.Duration) (*apiSession, error)

// apiDial returns a dialer that opens and logs in one synchronous session. It
// builds the session on a connection this code owns, rather than going through
// routeros.Dial, so that a deadline can be put on the socket itself.
func apiDial(address, username, password string, useTLS bool, tlsConf *tls.Config) apiDialer {
	return func(ctx context.Context, timeout time.Duration) (*apiSession, error) {
		dialer := &net.Dialer{Timeout: timeout}

		var conn net.Conn
		var err error

		if useTLS {
			conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConf}).DialContext(ctx, "tcp", address)
		} else {
			conn, err = dialer.DialContext(ctx, "tcp", address)
		}
		if err != nil {
			return nil, fmt.Errorf("could not connect to router os: %w", err)
		}

		client, err := routeros.NewClient(conn)
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("could not connect to router os: %w", err)
		}

		if err = conn.SetDeadline(time.Now().Add(timeout)); err == nil {
			stop := interruptOnDone(ctx, conn)
			err = client.Login(username, password)
			if !stop() && err == nil {
				err = ctx.Err()
			}
		}
		if err != nil {
			_ = client.Close()
			return nil, err
		}

		return &apiSession{conn: conn, client: client, lastUsed: time.Now()}, nil
	}
}

// apiPool lends sessions for one credential set. Dialling and probing happen
// outside its lock, so an unreachable router slows the callers waiting on it and
// nobody else.
type apiPool struct {
	dial    apiDialer
	timeout time.Duration
	size    int

	mu   sync.Mutex
	cond *sync.Cond
	idle []*apiSession
	open int
	// generation goes up when the router is known to have ended its sessions, see expire.
	generation int
}

func newAPIPool(dial apiDialer, timeout time.Duration, size int) *apiPool {
	p := &apiPool{dial: dial, timeout: timeout, size: size}
	p.cond = sync.NewCond(&p.mu)

	return p
}

// apiPoolFor returns the pool for a credential set, creating it on first use.
// Nothing here touches the network, so holding the global lock costs nothing.
func apiPoolFor(key string, dial apiDialer, timeout time.Duration) *apiPool {
	connectionMu.Lock()
	defer connectionMu.Unlock()

	if p, ok := apiPools[key]; ok {
		return p
	}

	p := newAPIPool(dial, timeout, apiPoolSize)
	apiPools[key] = p

	return p
}

// acquire lends a session: an idle one where it can, a new one while the pool
// is under its size, and otherwise the next one to come back.
func (p *apiPool) acquire() (*apiSession, error) {
	return p.acquireContext(context.Background())
}

func (p *apiPool) acquireContext(ctx context.Context) (*apiSession, error) {
	stop := context.AfterFunc(ctx, func() {
		p.mu.Lock()
		p.cond.Broadcast()
		p.mu.Unlock()
	})
	defer stop()

	p.mu.Lock()

	for {
		if err := ctx.Err(); err != nil {
			// This caller may have taken the wake-up meant for another one.
			p.cond.Signal()
			p.mu.Unlock()

			return nil, err
		}

		if n := len(p.idle); n > 0 {
			s := p.idle[n-1]
			p.idle = p.idle[:n-1]
			p.mu.Unlock()

			if time.Since(s.lastUsed) < apiIdleProbeAfter || p.alive(ctx, s) {
				return s, nil
			}

			p.discard(s)
			p.mu.Lock()

			continue
		}

		if p.open < p.size {
			p.open++
			generation := p.generation
			p.mu.Unlock()

			s, err := p.dial(ctx, p.timeout)
			if err != nil {
				p.mu.Lock()
				p.open--
				p.cond.Signal()
				p.mu.Unlock()

				return nil, err
			}
			s.generation = generation

			return s, nil
		}

		p.cond.Wait()
	}
}

// release takes a session back after a request. A session the request left
// unusable is closed instead of being returned.
func (p *apiPool) release(s *apiSession, usable bool) {
	if !usable {
		p.discard(s)
		return
	}

	s.lastUsed = time.Now()

	p.mu.Lock()
	if s.generation != p.generation {
		p.mu.Unlock()
		p.discard(s)

		return
	}
	p.idle = append(p.idle, s)
	p.cond.Signal()
	p.mu.Unlock()
}

func (p *apiPool) discard(s *apiSession) {
	_ = s.close()

	p.mu.Lock()
	p.open--
	p.cond.Signal()
	p.mu.Unlock()
}

// expire closes the idle sessions and has the lent ones closed when they come back. A restart of the router ends all of
// them, and one that was used within apiIdleProbeAfter would be lent out without a check.
func (p *apiPool) expire() {
	p.mu.Lock()
	idle := p.idle
	p.idle = nil
	p.generation++
	p.mu.Unlock()

	for _, s := range idle {
		p.discard(s)
	}
}

// alive checks an idle session with a cheap command before it is lent out.
func (p *apiPool) alive(ctx context.Context, s *apiSession) bool {
	ctx, cancel := context.WithTimeout(ctx, min(p.timeout, 5*time.Second))
	defer cancel()

	_, usable, _ := s.runContext(ctx, []string{"/system/identity/print"}, p.timeout)

	return usable
}

// restClient returns the HTTP client for the given credentials, reused for the
// same reason as the API sessions: a new http.Transport per configuration is a
// new idle connection pool per configuration, and nothing closes them.
func restClient(key string, timeout time.Duration, tlsConf *tls.Config) *http.Client {
	connectionMu.Lock()
	defer connectionMu.Unlock()

	if client, ok := restConnections[key]; ok {
		return client
	}

	client := &http.Client{
		// ... By default, CreateContext has a 20 minute timeout ...
		// but MT REST API timeout is in 60 seconds for any operation.
		// Make the timeout smaller so that the lifetime of the context is less than the lifetime of the session.
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: tlsConf,
			// http.DefaultTransport sets this, allows us to use proxies as set in env vars.
			Proxy: http.ProxyFromEnvironment,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return fmt.Errorf("HTTP redirects are not supported by the RouterOS REST client")
		},
	}
	restConnections[key] = client

	return client
}

// connectionSettings are the provider settings a connection depends on. To d.Get an unknown value looks like a missing
// one: the router's certificate would not be checked against the pin, for example.
var connectionSettings = []string{
	"ca_certificate", "hosturl", "insecure", "password", "rest_timeout", "tls_fingerprint", "username",
}

// unknownConnectionSettings returns the connection settings whose value Terraform does not know yet. The configuration is
// null only if NewClient is called without Terraform.
func unknownConnectionSettings(config cty.Value) []string {
	var unknown []string

	if !config.IsNull() {
		for _, name := range connectionSettings {
			if !config.GetAttr(name).IsKnown() {
				unknown = append(unknown, name)
			}
		}
	}

	return unknown
}

func NewClient(ctx context.Context, d *schema.ResourceData) (interface{}, diag.Diagnostics) {
	if unknown := unknownConnectionSettings(d.GetRawConfig()); len(unknown) > 0 {
		return nil, diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  "Provider settings are not known yet: " + strings.Join(unknown, ", "),
			Detail: "The provider connects to the router only when all its connection settings are known. " +
				"These values come from something that Terraform has not created or changed yet. " +
				"Apply that part first, for example with terraform apply -target=ADDRESS, and then run Terraform again. " +
				"You can also move it to a separate root module and apply that one first.",
		}}
	}

	tlsConf := tls.Config{
		InsecureSkipVerify: d.Get("insecure").(bool),
	}

	caCertificate := d.Get("ca_certificate").(string)
	tlsFingerprintRaw := d.Get("tls_fingerprint").(string)
	if tlsConf.InsecureSkipVerify && caCertificate != "" {
		return nil, diag.Errorf("You have selected mutually exclusive options: " +
			"ca_certificate and insecure connection. Please check the ENV variables and TF files.")
	}
	if tlsFingerprintRaw != "" && tlsConf.InsecureSkipVerify {
		return nil, diag.Errorf("You have selected mutually exclusive options: " +
			"tls_fingerprint and insecure connection. Please check the ENV variables and TF files.")
	}
	if tlsFingerprintRaw != "" && caCertificate != "" {
		return nil, diag.Errorf("You have selected mutually exclusive options: " +
			"tls_fingerprint and ca_certificate. Please check the ENV variables and TF files.")
	}

	// Keyed by content rather than by path, so a CA bundle replaced in place gets
	// sessions built on the new trust roots instead of reusing ones built on the old.
	caFingerprint := ""

	if tlsFingerprintRaw != "" {
		expectedFP, err := normalizeTLSFingerprint(tlsFingerprintRaw)
		if err != nil {
			return nil, diag.Errorf("invalid tls_fingerprint: %v", err)
		}
		caFingerprint = "fp:" + expectedFP
		// Custom VerifyPeerCertificate performs leaf SHA-256 fingerprint pinning without CA validation.
		tlsConf.InsecureSkipVerify = true
		tlsConf.VerifyPeerCertificate = verifyPeerCertificateFingerprint(expectedFP)
	}

	if caCertificate != "" {
		if _, err := os.Stat(caCertificate); err != nil {
			ColorizedDebug(ctx, "Failed to read CA file '"+caCertificate+"', error: "+err.Error())
			return nil, diag.FromErr(err)
		}

		certPool := x509.NewCertPool()
		file, err := os.ReadFile(caCertificate)
		if err != nil {
			ColorizedDebug(ctx, "Failed to read CA file '"+caCertificate+"', error: "+err.Error())
			return nil, diag.Errorf("Failed to read CA file '%s', %v", caCertificate, err)
		}
		if !certPool.AppendCertsFromPEM(file) {
			ColorizedDebug(ctx, "CA file '"+caCertificate+"' contains no valid PEM certificates")
			return nil, diag.Errorf("CA file '%s' contains no valid PEM certificates", caCertificate)
		}
		sum := sha256.Sum256(file)
		caFingerprint = hex.EncodeToString(sum[:])
		tlsConf.RootCAs = certPool
	}

	routerUrl, err := url.Parse(d.Get("hosturl").(string))
	if err != nil || routerUrl.Host == "" {
		routerUrl, err = url.Parse("https://" + d.Get("hosturl").(string))
	}
	if err != nil {
		return nil, diag.Diagnostics{
			{
				Severity: diag.Error,
				Summary:  err.Error(),
				Detail:   "Error while parsing the router URL: '" + d.Get("hosturl").(string) + "'",
			},
		}
	}
	routerUrl.Path = strings.TrimSuffix(routerUrl.Path, "/")

	var useTLS = true
	var transport = TransportREST
	var diags diag.Diagnostics

	activeService, activePort, activeHost, endpointErr := resolveConnectionEndpoint(routerUrl)
	if endpointErr != nil {
		return nil, diag.FromErr(endpointErr)
	}

	// Parse URL.
	switch routerUrl.Scheme {
	case "http":
		if tlsFingerprintRaw != "" {
			return nil, diag.Errorf("tls_fingerprint cannot be used with plaintext scheme %q; use https:// or apis://", routerUrl.Scheme)
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Plaintext HTTP transport configured",
			Detail:   "Using http:// sends MikroTik credentials and configuration data unencrypted. Prefer https://.",
		})
	case "https":
	case "apis":
		routerUrl.Scheme = ""
		if routerUrl.Port() == "" {
			routerUrl.Host += ":8729"
		}
		transport = TransportAPI
	case "api":
		if tlsFingerprintRaw != "" {
			return nil, diag.Errorf("tls_fingerprint cannot be used with plaintext scheme %q; use https:// or apis://", routerUrl.Scheme)
		}
		routerUrl.Scheme = ""
		if routerUrl.Port() == "" {
			routerUrl.Host += ":8728"
		}
		useTLS = false
		transport = TransportAPI
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Plaintext API transport configured",
			Detail:   "Using api:// sends MikroTik credentials and configuration data unencrypted. Prefer apis://.",
		})
	default:
		return nil, diag.Errorf("unsupported scheme %q in hosturl", routerUrl.Scheme)
	}

	extraParams := &ExtraParams{
		SuppressSysODelWarn: d.Get("suppress_syso_del_warn").(bool),
		ActiveService:       activeService,
		ActivePort:          activePort,
		ActiveHost:          activeHost,
	}

	requestTimeout := time.Duration(d.Get("rest_timeout").(int)) * time.Second

	if transport == TransportAPI {
		api := &ApiClient{
			ctx:       ctx,
			HostURL:   routerUrl.Host,
			Username:  d.Get("username").(string),
			Password:  d.Get("password").(string),
			Transport: TransportAPI,
			extra:     extraParams,
		}

		api.pool = apiPoolFor(
			connectionKey(api.HostURL, api.Username, api.Password, caFingerprint, "api",
				boolKey(useTLS), boolKey(tlsConf.InsecureSkipVerify), requestTimeout.String()),
			apiDial(api.HostURL, api.Username, api.Password, useTLS, &tlsConf),
			requestTimeout,
		)

		// Fail at configuration, as dialling eagerly always did, rather than on
		// the first resource. An idle session is handed back without dialling.
		session, err := api.pool.acquire()
		if err != nil {
			return nil, append(diags, diag.FromErr(err)...)
		}
		api.pool.release(session, true)

		build, ros, versionDiags := readRouterOSBuild(api)
		if versionDiags.HasError() {
			return nil, append(diags, versionDiags...)
		}
		diags = append(diags, versionDiags...)
		if minDiags := validateMinRouterOSVersion(ros); minDiags.HasError() {
			return nil, append(diags, minDiags...)
		}
		api.Build, api.Version = build, ros
		ColorizedMessage(ctx, INFO, "RouterOS: "+ros)

		return api, diags
	}

	rest := &RestClient{
		ctx:       ctx,
		HostURL:   routerUrl.String(),
		Username:  d.Get("username").(string),
		Password:  d.Get("password").(string),
		Transport: TransportREST,
		extra:     extraParams,
	}

	rest.Client = restClient(
		connectionKey(rest.HostURL, rest.Username, rest.Password, caFingerprint, "rest",
			boolKey(tlsConf.InsecureSkipVerify), requestTimeout.String()),
		requestTimeout, &tlsConf,
	)

	build, ros, versionDiags := readRouterOSBuild(rest)
	if versionDiags.HasError() {
		return nil, append(diags, versionDiags...)
	}
	diags = append(diags, versionDiags...)
	if minDiags := validateMinRouterOSVersion(ros); minDiags.HasError() {
		return nil, append(diags, minDiags...)
	}
	rest.Build, rest.Version = build, ros
	ColorizedMessage(ctx, INFO, "RouterOS: "+ros)

	return rest, diags
}

// resolveConnectionEndpoint maps a parsed RouterOS host URL (before scheme/host
// normalization for API transport) to the corresponding /ip/service name,
// effective TCP port, and hostname/IP.
func resolveConnectionEndpoint(routerUrl *url.URL) (service string, port int, host string, err error) {
	if routerUrl == nil {
		return "", 0, "", errors.New("nil router URL")
	}

	host = routerUrl.Hostname()
	switch routerUrl.Scheme {
	case "http":
		service = "www"
		port = 80
	case "https":
		service = "www-ssl"
		port = 443
	case "apis":
		service = "api-ssl"
		port = 8729
	case "api":
		service = "api"
		port = 8728
	default:
		return "", 0, "", fmt.Errorf("unsupported scheme %q in hosturl", routerUrl.Scheme)
	}

	if p := routerUrl.Port(); p != "" {
		parsed, err := strconv.Atoi(p)
		if err != nil || parsed < 1 || parsed > 65535 {
			return "", 0, "", fmt.Errorf("invalid port %q in hosturl", p)
		}
		port = parsed
	}

	return service, port, host, nil
}

func normalizeTLSFingerprint(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if len(clean) >= len("sha256:") && strings.EqualFold(clean[:len("sha256:")], "sha256:") {
		clean = clean[len("sha256:"):]
	}
	clean = strings.ReplaceAll(clean, ":", "")
	clean = strings.ReplaceAll(clean, " ", "")
	clean = strings.ToLower(clean)
	if len(clean) != 64 {
		return "", fmt.Errorf("expected 64 hex characters (SHA-256), got length %d", len(clean))
	}
	if _, err := hex.DecodeString(clean); err != nil {
		return "", fmt.Errorf("must be hex-encoded SHA-256: %w", err)
	}
	return clean, nil
}

func verifyPeerCertificateFingerprint(expectedHex string) func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("tls_fingerprint verification failed: server presented no certificate")
		}
		sum := sha256.Sum256(rawCerts[0])
		got := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(got), []byte(expectedHex)) != 1 {
			return fmt.Errorf("tls_fingerprint verification failed: server certificate SHA-256 %s does not match expected %s", got, expectedHex)
		}
		return nil
	}
}

type URL struct {
	Path  string   // URL path without '/rest'.
	Query []string // Query values.
}

// GetApiCmd Returns the set of commands for the API client.
func (u *URL) GetApiCmd() []string {
	res := []string{u.Path}
	//if len(u.Query) > 0 && u.Query[len(u.Query) - 1] != "?#|" {
	//	u.Query = append(u.Query, "?#|")
	//}
	return append(res, u.Query...)
}

func escapeRestQueryPart(s string) string {
	// Encode spaces as %20 rather than '+' so both application/x-www-form-urlencoded
	// decoders (such as Go's url.ParseQuery) and strict RFC 3986 percent-only servers
	// decode spaces identically, matching the previous space replacement.
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// escapeRestPathSegment escapes a single RouterOS REST path segment while
// preserving literal '*' characters. RouterOS .id handles start with '*'
// (e.g. "*39") and RouterOS REST rejects "%2A39" with 400
// "missing or invalid resource identifier"; '*' is a valid RFC 3986 path
// sub-delimiter while '#', '?', '%', '/', spaces, etc. remain percent-encoded.
func escapeRestPathSegment(s string) string {
	return strings.ReplaceAll(url.PathEscape(s), "%2A", "*")
}

// GetRestURL Returns the URL for the client
func (u *URL) GetRestURL() string {
	if len(u.Query) == 0 {
		return u.Path
	}

	escaped := make([]string, 0, len(u.Query))
	for i, entry := range u.Query {
		if i == 0 {
			// ReadItems prefixes the first query entry with "?" (e.g. "?.id=*39").
			entry = strings.TrimPrefix(entry, "?")
		}
		if k, v, ok := strings.Cut(entry, "="); ok {
			val := escapeRestQueryPart(v)
			if k == ".proplist" {
				val = strings.ReplaceAll(val, "%2C", ",")
			}
			escaped = append(escaped, escapeRestQueryPart(k)+"="+val)
		} else if entry != "" {
			escaped = append(escaped, escapeRestQueryPart(entry))
		}
	}
	if len(escaped) == 0 {
		return u.Path
	}
	return u.Path + "?" + strings.Join(escaped, "&")
}

// EscapeChars peterGo https://groups.google.com/g/golang-nuts/c/NiQiAahnl5E/m/U60Sm1of-_YJ
func EscapeChars(data []byte) []byte {
	var u = []byte(`\u0000`)
	//var u = []byte(`U+0000`)
	var res = make([]byte, 0, len(data))

	for i, ch := range data {
		if ch < 0x20 {
			res = append(res, u...)
			hex.Encode(res[len(res)-2:], data[i:i+1])
			continue
		}
		res = append(res, ch)
	}
	return res
}

// Obtain a version of RouterOS to automatically customize resource schemas.
const minSupportedRouterOSVersion = "7.25"

func validateMinRouterOSVersion(detected string) diag.Diagnostics {
	current, err := parseRouterOSVersion(detected)
	if err != nil {
		return diag.FromErr(err)
	}
	minimum, _ := parseRouterOSVersion(minSupportedRouterOSVersion)
	if current < minimum {
		return diag.Errorf("RouterOS version %s is not supported; minimum required version is %s", detected, minSupportedRouterOSVersion)
	}
	return nil
}

// GetRouterOSVersion returns the numeric version used for version comparisons.
func GetRouterOSVersion(m interface{}) (string, diag.Diagnostics) {
	_, version, diags := readRouterOSBuild(m)
	return version, diags
}

var numericRouterOSVersion = regexp.MustCompile(`^(\d+\.){1,2}\d+`)

// Keep the full build for diagnostics and release checks. Both stable and
// preview releases can have the same numeric version.
func readRouterOSBuild(m interface{}) (raw, numeric string, diags diag.Diagnostics) {
	res, err := ReadItems(nil, "/system/resource", m.(Client))
	if err != nil {
		return "", "", diag.FromErr(err)
	}
	if len(*res) > 0 {
		raw = strings.TrimSpace((*res)[0]["version"])
	}
	numeric = numericRouterOSVersion.FindString(raw)
	if numeric == "" {
		return "", "", diag.Errorf("RouterOS version not found")
	}
	return raw, numeric, nil
}

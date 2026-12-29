// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package macboot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakePrompt = "[admin@MikroTik] > "

// fakeLoginPrompt waits for one of its keys. Without keys, any key continues.
type fakeLoginPrompt struct{ text, keys string }

var (
	fakeLicensePrompt  = fakeLoginPrompt{"\r\nDo you want to see the software license? [Y/n]: ", "n"}
	fakePasswordPrompt = fakeLoginPrompt{"\r\nChange your password\r\nnew password> ", "\x03"}
	// From the first login to a router with RouterOS 7.10.1: https://blog.stoege.net/tags/system/
	fakeDefaultConfigPrompt = fakeLoginPrompt{"\r\nThe following default configuration has been installed on your router:\r\n" +
		"Welcome to RouterOS!\r\n" +
		"To remove this default configuration type \"r\" or hit any other key to continue.\r\n", ""}
)

// fakeMACTelnetServer is a RouterOS terminal behind MAC-Telnet. It draws the prompt twice, as CHR 7.25.2 does.
type fakeMACTelnetServer struct {
	conn       *net.UDPConn
	mac        [6]byte
	username   string
	password   string
	salt       [16]byte
	serverPriv [32]byte
	certFP     string

	// Options, set before the server starts.
	loginPrompts      []fakeLoginPrompt // shown before the first command prompt
	duplicateDataOnce bool
	forgeData         bool              // forged packets come before every data packet
	addrDisabled      bool              // the address exists but is disabled
	failOn            string            // a command with this text fails
	override          map[string]string // replaces the output of a command with this text

	mu        sync.Mutex
	commands  []string
	proof     []byte
	loginKeys []byte // the answers to the login prompts
	fakeState
}

type fakeState struct {
	addrSet    bool
	certSet    bool
	certSigned bool
	addrAdds   int
	certAdds   int
	services   []string
	vars       map[string]string
}

func startFakeMACTelnetServer(t *testing.T, user, pass, certFP string, options ...func(*fakeMACTelnetServer)) *fakeMACTelnetServer {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen fake mac-telnet udp: %v", err)
	}
	var salt [16]byte
	copy(salt[:], []byte("0123456789abcdef"))
	var srvPriv [32]byte
	srvPriv[31] = 0x55

	s := &fakeMACTelnetServer{
		conn:       conn,
		mac:        [6]byte{0x54, 0x05, 0xab, 0x01, 0x02, 0x03},
		username:   user,
		password:   pass,
		salt:       salt,
		serverPriv: srvPriv,
		certFP:     certFP,
		fakeState:  fakeState{vars: map[string]string{}},
	}
	for _, option := range options {
		option(s)
	}
	go s.serve()
	t.Cleanup(func() { _ = conn.Close() })
	return s
}

// state returns a copy of the router's configuration.
func (s *fakeMACTelnetServer) state() fakeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.fakeState
	state.services, state.vars = slices.Clone(s.services), maps.Clone(s.vars)
	return state
}

var fakeChangeRegexp = regexp.MustCompile(`/(add|set|sign|remove|enable|disable)\b`)

// sent returns the commands of all sessions, and those of them that change the configuration.
func (s *fakeMACTelnetServer) sent() (commands, changes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cmd := range s.commands {
		if fakeChangeRegexp.MatchString(cmd) {
			changes = append(changes, cmd)
		}
	}
	return slices.Clone(s.commands), changes
}

func (s *fakeMACTelnetServer) serve() {
	var (
		rxCounter uint32
		txCounter uint32
		clientPub [32]byte
		clientPar byte
		authed    bool
		prompts   []fakeLoginPrompt // not answered yet
		lineBuf   bytes.Buffer
	)

	buf := make([]byte, 4096)
	for {
		n, raddr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		pkt, err := DecodeMACTelnetPacket(buf[:n], false, 0)
		if err != nil {
			continue
		}

		sendToClient := func(ptype uint8, counter uint32, payload []byte) {
			frame := EncodeMACTelnetPacket(false, ptype, s.mac, pkt.SrcMAC, pkt.SesKey, macTelnetClientType, counter, payload)
			_, _ = s.conn.WriteToUDP(frame, raddr)
		}
		sendData := func(payload []byte) {
			if s.forgeData {
				forged := bytes.Repeat([]byte("forged"), len(payload)/6+1)
				for _, f := range []struct {
					mac     [6]byte
					sesKey  uint16
					counter uint32
				}{
					{[6]byte{0x54, 0x05, 0xab, 0x09, 0x09, 0x09}, pkt.SesKey, txCounter}, // another host
					{s.mac, pkt.SesKey + 1, txCounter},                                   // another session
					{s.mac, pkt.SesKey, txCounter + 1},                                   // a gap: data before it is missing
				} {
					frame := EncodeMACTelnetPacket(false, macTelnetPTypeData, f.mac, pkt.SrcMAC, f.sesKey, macTelnetClientType, f.counter, forged)
					_, _ = s.conn.WriteToUDP(frame, raddr)
				}
			}
			sendToClient(macTelnetPTypeData, txCounter, payload)
			txCounter += uint32(len(payload))
		}

		switch pkt.PType {
		case macTelnetPTypeStartSession:
			rxCounter = 0
			txCounter = 0
			authed = false
			lineBuf.Reset()
			sendToClient(macTelnetPTypeAck, 0, nil)
		case macTelnetPTypeEndSession:
			rxCounter = 0
			txCounter = 0
			authed = false
			lineBuf.Reset()
			continue
		case macTelnetPTypePing:
			sendToClient(macTelnetPTypePong, pkt.Counter, pkt.Payload)
		case macTelnetPTypeData:
			if pkt.Counter != rxCounter {
				sendToClient(macTelnetPTypeAck, rxCounter, nil)
				continue
			}
			rxCounter += uint32(len(pkt.Payload))
			sendToClient(macTelnetPTypeAck, rxCounter, nil)

			ctrls, plain, err := ParseDataPayload(pkt.Payload)
			if err != nil {
				continue
			}
			for _, cp := range ctrls {
				switch cp.Type {
				case macTelnetCPEncryptionKey:
					nul := bytes.IndexByte(cp.Data, 0)
					if nul >= 0 && len(cp.Data) == nul+1+33 {
						copy(clientPub[:], cp.Data[nul+1:nul+33])
						clientPar = cp.Data[nul+33]
						srvPub, srvPar, _, err := ServerChallengeAndVerify(s.username, s.password, s.serverPriv, s.salt, clientPub, clientPar, [32]byte{})
						if err == nil {
							var resp [49]byte
							copy(resp[0:32], srvPub[:])
							resp[32] = srvPar
							copy(resp[33:49], s.salt[:])
							sendData(EncodeControlPacket(macTelnetCPEncryptionKey, resp[:]))
						}
					}
				case macTelnetCPPassword:
					if len(cp.Data) == 32 {
						var confirm [32]byte
						copy(confirm[:], cp.Data)
						s.mu.Lock()
						s.proof = confirm[:]
						s.mu.Unlock()
						_, _, ok, err := ServerChallengeAndVerify(s.username, s.password, s.serverPriv, s.salt, clientPub, clientPar, confirm)
						if err == nil && ok {
							var out bytes.Buffer
							out.Write(EncodeControlPacket(macTelnetCPEndAuth, nil))
							out.WriteString("\r\nMikroTik v7.25.3\r\n")
							prompts = s.loginPrompts
							if authed = len(prompts) == 0; authed {
								out.WriteString(fakePrompt)
							} else {
								out.WriteString(prompts[0].text)
							}
							sendData(out.Bytes())
						} else {
							sendData([]byte("\r\nLogin failed, incorrect username or password\r\n"))
						}
					}
				}
			}
			if len(prompts) > 0 && len(plain) > 0 {
				s.mu.Lock()
				s.loginKeys = append(s.loginKeys, plain...)
				s.mu.Unlock()
				if keys := prompts[0].keys; keys != "" && !bytes.ContainsAny(plain, keys) {
					continue
				}
				prompts = prompts[1:]
				if authed = len(prompts) == 0; authed {
					sendData([]byte("\r\n" + fakePrompt))
				} else {
					sendData([]byte(prompts[0].text))
				}
				continue
			}
			if authed && len(plain) > 0 {
				lineBuf.Write(plain)
				for {
					b := lineBuf.Bytes()
					idx := bytes.IndexByte(b, '\r')
					if idx < 0 {
						break
					}
					cmd := strings.TrimSpace(string(b[:idx]))
					rest := append([]byte(nil), b[idx+1:]...)
					lineBuf.Reset()
					lineBuf.Write(rest)

					output := s.runLine(cmd)
					if s.duplicateDataOnce {
						echo := []byte(cmd + "\r\n")
						sendData(echo)
						sendToClient(macTelnetPTypeData, txCounter-uint32(len(echo)), echo)
						sendData([]byte(output + fakePrompt))
						continue
					}
					sendData([]byte(cmd + "\r\x1b[K" + fakePrompt + cmd + "\r\n\r\n"))
					sendData([]byte(output + "\r\n\r\n\r\n[admin@MikroTik] >" + strings.Repeat(" ", 66)))
					time.Sleep(30 * time.Millisecond)
					sendData([]byte("\r" + fakePrompt))
				}
			}
		}
	}
}

var (
	fakeMarkedLineRegexp = regexp.MustCompile(`^(.*); :put \("mb" \. "(ok-[0-9a-f]+-\d+)"\)$`)
	fakeEnvelopeRegexp   = regexp.MustCompile(`^:put \("===MACBOOT-" \. "(BEGIN|END)-" \. "([^"]*)" \. "==="\)$`)
	fakeServiceRegexp    = regexp.MustCompile(`^/ip/service/set \[/ip/service/find name="([a-z-]+)" dynamic=no\] certificate=\$mbC disabled=no$`)
)

// runLine returns the output of a line. As in RouterOS, the marker is missing after a command that failed.
func (s *fakeMACTelnetServer) runLine(line string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	marked := fakeMarkedLineRegexp.FindStringSubmatch(line)
	if marked == nil {
		s.commands = append(s.commands, line)
		return ""
	}
	cmd := marked[1]
	s.commands = append(s.commands, cmd)

	if s.failOn != "" && strings.Contains(cmd, s.failOn) {
		return "failure: the fake router refuses this\r\n"
	}
	output, ok := s.execute(cmd)
	for text, replacement := range s.override {
		if strings.Contains(cmd, text) {
			output = replacement
		}
	}
	if output != "" {
		output += "\r\n"
	}
	if !ok {
		return output
	}
	return output + "mb" + marked[2] + "\r\n"
}

func (s *fakeMACTelnetServer) execute(cmd string) (output string, ok bool) {
	if m := fakeEnvelopeRegexp.FindStringSubmatch(cmd); m != nil {
		return "===MACBOOT-" + m[1] + "-" + m[2] + "===", true
	}
	if m := fakeServiceRegexp.FindStringSubmatch(cmd); m != nil {
		s.services = append(s.services, m[1])
		return "", s.certSigned
	}

	switch {
	case strings.HasPrefix(cmd, ":global "):
		name, value, _ := strings.Cut(strings.TrimPrefix(cmd, ":global "), " ")
		s.vars[name] = strings.Trim(value, `"`)
	case strings.HasPrefix(cmd, ":set "):
		for name := range strings.SplitSeq(cmd, ";") {
			delete(s.vars, strings.TrimPrefix(strings.TrimSpace(name), ":set "))
		}
	case strings.Contains(cmd, "interface=$mbI disabled=yes]]>0"):
		if s.addrDisabled {
			return "the address exists but is disabled", false
		}
	case strings.Contains(cmd, "/ip/address/add"):
		// Only the condition in the command prevents a second address.
		if !s.addrSet || !strings.HasPrefix(cmd, ":if ([:len [/ip/address/find address=$mbA interface=$mbI]]=0) do={") {
			s.addrSet = true
			s.addrAdds++
		}
	case strings.Contains(cmd, "/certificate/add"):
		if !s.certSet || !strings.HasPrefix(cmd, ":if ([:len [/certificate/find name=$mbC]]=0) do={") {
			s.certSet = true
			s.certAdds++
		}
	case strings.Contains(cmd, "/certificate/sign"):
		// An unsigned template has no fingerprint property to read with get.
		if s.certSet && strings.Contains(cmd, `/certificate/find where name=$mbC and fingerprint~"."`) {
			s.certSigned = true
		}
	case strings.Contains(cmd, `:error "certificate was not signed"`):
		if !s.certSigned {
			return "certificate was not signed", false
		}
	case strings.HasPrefix(cmd, ":foreach i in=[/certificate/find name=$mbC]"):
		if s.certSet {
			return s.fingerprintLine(), true
		}
	case strings.HasPrefix(cmd, `:put ("fingerprint"`):
		return s.fingerprintLine(), true
	case strings.HasPrefix(cmd, `:put ("address"`):
		return "address=" + s.vars["mbA"], true
	case strings.HasPrefix(cmd, `:put ("identity"`):
		return "identity=MikroTik", true
	case strings.HasPrefix(cmd, `:put ("version"`):
		return "version=7.25.3 (stable)", true
	case strings.HasPrefix(cmd, `:put "`):
		return strings.Trim(strings.TrimPrefix(cmd, ":put "), `"`), true
	}
	return "", true
}

func (s *fakeMACTelnetServer) fingerprintLine() string {
	if !s.certSigned {
		return "fingerprint="
	}
	return "fingerprint=" + s.certFP
}

func loopbackInterfaceName(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "darwin" {
		return "lo0"
	}
	return "lo"
}

// fakeREST answers like the REST API of a router and records the Authorization header of every request.
type fakeREST struct {
	*httptest.Server
	fingerprint string

	mu            sync.Mutex
	authorization []string
}

func startFakeREST(t *testing.T, username, password string) *fakeREST {
	t.Helper()
	s := &fakeREST{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.authorization = append(s.authorization, r.Header.Get("Authorization"))
		s.mu.Unlock()

		u, p, ok := r.BasicAuth()
		if !ok || u != username || p != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="fake"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/rest/system/resource" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"version": "7.25.3 (stable)",
		})
	}))
	t.Cleanup(s.Close)
	sum := sha256.Sum256(s.Certificate().Raw)
	s.fingerprint = hex.EncodeToString(sum[:])
	return s
}

func (s *fakeREST) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.authorization)
}

// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package macboot

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func testDial(t *testing.T, router *fakeMACTelnetServer) *MACTelnetSession {
	t.Helper()
	sess, err := DialMACTelnet(context.Background(), MACTelnetOptions{
		Interface:  loopbackInterfaceName(t),
		TargetMAC:  "54:05:AB:01:02:03",
		Username:   router.username,
		Password:   router.password,
		Timeout:    5 * time.Second,
		RemoteAddr: router.conn.LocalAddr().String(),
	})
	if err != nil {
		t.Fatalf("DialMACTelnet failed: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func TestDebugRedaction(t *testing.T) {
	password := "UltraSecretPass999"
	macSrv := startFakeMACTelnetServer(t, "admin", password, strings.Repeat("AB", 32))

	dial := func(unsafe bool) string {
		var mu sync.Mutex
		var logs []string
		sess, err := DialMACTelnet(context.Background(), MACTelnetOptions{
			Interface:      loopbackInterfaceName(t),
			TargetMAC:      "54:05:AB:01:02:03",
			Username:       "admin",
			Password:       password,
			Timeout:        5 * time.Second,
			RemoteAddr:     macSrv.conn.LocalAddr().String(),
			UnsafeRawDebug: unsafe,
			Logger: func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()
				logs = append(logs, fmt.Sprintf(format, args...))
			},
		})
		if err != nil {
			t.Fatalf("DialMACTelnet (raw debug %v) failed: %v", unsafe, err)
		}
		_ = sess.Close()
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(logs, "\n")
	}

	safe := dial(false)
	if strings.Contains(safe, password) {
		t.Fatalf("password leaked into safe logs: %s", safe)
	}
	if strings.Contains(safe, "raw tx") || strings.Contains(safe, "raw rx") {
		t.Fatalf("raw hex packet dumps emitted when UnsafeRawDebug is false: %s", safe)
	}

	raw := dial(true)
	if !strings.Contains(raw, "raw tx") {
		t.Fatalf("expected raw tx hex dumps when UnsafeRawDebug is true, got: %s", raw)
	}
	// The user name is in the same exchange. It shows that the search below looks at the right packets.
	if !strings.Contains(raw, hex.EncodeToString([]byte("admin"))) {
		t.Fatalf("the raw log has no login packets: %s", raw)
	}
	macSrv.mu.Lock()
	proof := hex.EncodeToString(macSrv.proof)
	macSrv.mu.Unlock()
	if len(proof) != 64 {
		t.Fatalf("the fake router got the login proof %q", proof)
	}
	for name, secret := range map[string]string{
		"password": password, "password in hex": hex.EncodeToString([]byte(password)), "login proof": proof,
	} {
		if strings.Contains(raw, secret) {
			t.Errorf("%s leaked into raw logs: %s", name, raw)
		}
	}
}

func TestMACTelnetFirstLoginPrompts(t *testing.T) {
	for name, prompts := range map[string][]fakeLoginPrompt{
		"no default configuration":    {fakeLicensePrompt, fakePasswordPrompt},
		"default configuration first": {fakeDefaultConfigPrompt, fakeLicensePrompt, fakePasswordPrompt},
		"default configuration last":  {fakeLicensePrompt, fakePasswordPrompt, fakeDefaultConfigPrompt},
	} {
		t.Run(name, func(t *testing.T) {
			router := startFakeMACTelnetServer(t, "admin", "", "", func(s *fakeMACTelnetServer) { s.loginPrompts = prompts })
			_ = testDial(t, router).Close()

			router.mu.Lock()
			defer router.mu.Unlock()
			// This key removes the default configuration of the router.
			if bytes.ContainsAny(router.loginKeys, "rR") {
				t.Errorf("answers to the login prompts = %q, want none with the key r", router.loginKeys)
			}
		})
	}
}

func TestMACTelnetRejectsAWrongPassword(t *testing.T) {
	router := startFakeMACTelnetServer(t, "admin", "right", "")
	_, err := DialMACTelnet(context.Background(), MACTelnetOptions{
		Interface: loopbackInterfaceName(t), TargetMAC: "54:05:AB:01:02:03", Username: "admin", Password: "wrong-one",
		Timeout: 5 * time.Second, RemoteAddr: router.conn.LocalAddr().String(),
	})
	if err == nil || !strings.Contains(err.Error(), "login rejected by router") || strings.Contains(err.Error(), "wrong-one") {
		t.Fatalf("error = %v, want a rejected login without the password", err)
	}
}

func TestMACTelnetIgnoresDuplicateRetransmittedData(t *testing.T) {
	macSrv := startFakeMACTelnetServer(t, "admin", "", strings.Repeat("AB", 32), func(s *fakeMACTelnetServer) { s.duplicateDataOnce = true })
	sess := testDial(t, macSrv)

	const cmd = `:set mbA; :set mbC; :set mbI; :set mbN`
	out, err := sess.Exec(context.Background(), cmd)
	if err != nil {
		t.Fatalf("Exec with duplicate retransmitted data failed: %v (output=%q)", err, out)
	}
	if count := strings.Count(out, cmd); count != 1 {
		t.Fatalf("expected command once in output, got %d occurrences: %q", count, out)
	}
	if !strings.HasSuffix(out, "[admin@MikroTik] > ") {
		t.Fatalf("expected output to end with RouterOS prompt, got %q", out)
	}
}

// RouterOS draws its prompt again after the next command was sent. No output may get lost.
// lossyProxy forwards packets between a client and the fake router. It loses and repeats some of them. The fake router does
// not send its data again, so of its packets only the acknowledgements get lost.
func lossyProxy(t *testing.T, router *fakeMACTelnetServer) string {
	t.Helper()
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.DialUDP("udp4", nil, router.conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = client.Close(), server.Close() })

	clientAddr := make(chan *net.UDPAddr, 1)
	go func() {
		buf := make([]byte, 9000)
		for i := 0; ; i++ {
			n, addr, err := client.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if i == 0 {
				clientAddr <- addr
			}
			if i%5 == 0 {
				continue
			}
			for range 1 + i%2 {
				_, _ = server.Write(buf[:n])
			}
		}
	}()
	go func() {
		addr := <-clientAddr
		buf := make([]byte, 9000)
		for i := 0; ; i++ {
			n, err := server.Read(buf)
			if err != nil {
				return
			}
			if buf[1] == macTelnetPTypeAck && i%5 == 0 {
				continue
			}
			for range 1 + i%2 {
				_, _ = client.WriteToUDP(buf[:n], addr)
			}
		}
	}()

	return client.LocalAddr().String()
}

func TestMACTelnetSurvivesPacketLoss(t *testing.T) {
	router := startFakeMACTelnetServer(t, "admin", "secret", strings.Repeat("ab", 32))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sess, err := DialMACTelnet(ctx, MACTelnetOptions{
		Interface: loopbackInterfaceName(t), TargetMAC: "54:05:AB:01:02:03", Username: "admin", Password: "secret",
		Timeout: 30 * time.Second, RemoteAddr: lossyProxy(t, router),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()

	want := []string{`:put "one"`, `:put "two"`, `:put "three"`}
	out, err := sess.Exec(ctx, strings.Join(want, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"one", "two", "three"} {
		if !strings.Contains(out, word) {
			t.Errorf("the output has no %q: %q", word, out)
		}
	}
	if got, _ := router.sent(); !slices.Equal(got, want) {
		t.Errorf("the router ran %q, want each command once: %q", got, want)
	}
}

func TestMACTelnetIgnoresForgedPackets(t *testing.T) {
	router := startFakeMACTelnetServer(t, "admin", "secret", strings.Repeat("ab", 32), func(s *fakeMACTelnetServer) { s.forgeData = true })
	out, err := testDial(t, router).Exec(context.Background(), `:put "one"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "one") || strings.Contains(out, "forged") {
		t.Errorf("want only the output of the router, got %q", out)
	}
}

func TestExecKeepsTheOutputOfEveryCommand(t *testing.T) {
	sess := testDial(t, startFakeMACTelnetServer(t, "admin", "", ""))

	var script, want []string
	for i := range 10 {
		want = append(want, fmt.Sprintf("out-%d-end", i))
		script = append(script, fmt.Sprintf(":put %q", want[i]))
	}
	out, err := sess.Exec(context.Background(), strings.Join(script, "\n"))
	if err != nil {
		t.Fatalf("Exec failed: %v (output=%q)", err, out)
	}
	var got []string
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "out-") {
			got = append(got, line)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("output lines = %q, want %q", got, want)
	}
}

func TestExecRefusesALongLineBeforeItSendsAnything(t *testing.T) {
	router := startFakeMACTelnetServer(t, "admin", "", "")
	sess := testDial(t, router)
	if _, err := sess.Exec(context.Background(), ":put 1\n:put "+strings.Repeat("x", 150)); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("error = %v, want one about the long line", err)
	}
	if commands, _ := router.sent(); len(commands) != 0 {
		t.Errorf("the router received %q", commands)
	}
}

func TestExecLimitsTheOutput(t *testing.T) {
	sess := testDial(t, startFakeMACTelnetServer(t, "admin", "", ""))
	sess.mu.Lock()
	counter := sess.rxCounter
	sess.mu.Unlock()
	sess.handleDataPacket(MACTelnetPacket{Counter: counter, Payload: bytes.Repeat([]byte("x"), macTelnetMaxOutput)})

	if _, err := sess.Exec(context.Background(), ":put 1"); err == nil || !strings.Contains(err.Error(), "more than 1048576 bytes") {
		t.Fatalf("error = %v, want one about the size of the output", err)
	}
}

func TestShellPassesRawBytes(t *testing.T) {
	sess := testDial(t, startFakeMACTelnetServer(t, "admin", "", ""))
	stdin, typed := io.Pipe()
	stdout := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- sess.Shell(context.Background(), stdin, stdout) }()

	if _, err := typed.Write([]byte("/quit\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(stdout.String(), "\r\x1b[K[admin@MikroTik] > /quit\r\n") {
		if time.Now().After(deadline) {
			t.Fatalf("shell output = %q, want the bytes of the router unchanged", stdout.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.HasPrefix(stdout.String(), "\r\nMikroTik v7.25.3") {
		t.Errorf("shell output = %q, want it to start with the banner", stdout.String())
	}
	_ = typed.Close()
	if err := <-done; err != nil {
		t.Errorf("Shell() = %v", err)
	}
}

// In raw mode Ctrl-C is only a byte for the router, so the user could not leave a shell that waits for ever.
func TestShellEndsWhenTheRouterIsGone(t *testing.T) {
	router := startFakeMACTelnetServer(t, "admin", "", "")
	sess := testDial(t, router)
	sess.timeout = 500 * time.Millisecond
	_ = router.conn.Close()

	stdin, typed := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- sess.Shell(context.Background(), stdin, io.Discard) }()
	if _, err := typed.Write([]byte{0x03}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shell() = %v, want an error about the missing answer", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the shell still waits for a router that is gone")
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func FuzzDecodeMACTelnetPacket(f *testing.F) {
	mac := [6]byte{0x54, 0x05, 0xab, 0x01, 0x02, 0x03}
	f.Add(EncodeMACTelnetPacket(false, macTelnetPTypeData, mac, mac, 7, macTelnetClientType, 1,
		append(EncodeControlPacket(macTelnetCPEncryptionKey, make([]byte, 49)), "text"...)), true)
	f.Add(EncodeMACTelnetPacket(true, macTelnetPTypeData, mac, mac, 7, macTelnetClientType, 0,
		[]byte{0x56, 0x34, 0x12, 0xff, 9, 0xff, 0xff, 0xff, 0xff}), false)
	f.Add([]byte{1}, true)
	f.Fuzz(func(t *testing.T, data []byte, fromServer bool) {
		pkt, err := DecodeMACTelnetPacket(data, fromServer, 7)
		if err != nil {
			return
		}
		if len(pkt.Payload) != len(data)-macTelnetHeaderLen {
			t.Fatalf("payload has %d bytes of a packet with %d", len(pkt.Payload), len(data))
		}
		controls, plain, err := ParseDataPayload(pkt.Payload)
		if err != nil {
			return
		}
		size := len(plain)
		for _, c := range controls {
			size += 9 + len(c.Data)
		}
		if size != len(pkt.Payload) {
			t.Fatalf("control blocks and text have %d bytes, the payload has %d", size, len(pkt.Payload))
		}
	})
}

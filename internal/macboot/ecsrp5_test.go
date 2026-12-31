// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package macboot

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"slices"
	"testing"
)

func TestWei25519BasePointAndOrder(t *testing.T) {
	g := BasePoint()
	if g.IsInfinity() || !g.IsOnCurve() {
		t.Fatalf("base point G must be finite and on Wei25519")
	}

	u, parity, err := ToMontgomery(g)
	if err != nil {
		t.Fatalf("ToMontgomery(G) failed: %v", err)
	}
	var wantU [32]byte
	wantU[31] = 9
	if u != wantU || parity != 0 {
		t.Fatalf("ToMontgomery(G) = (%x, %d), want (9, 0)", u, parity)
	}

	inf := ScalarMult(weiR, g)
	if !inf.IsInfinity() {
		t.Fatalf("r * G must equal point at infinity")
	}

	sum := PointAdd(g, PointNeg(g))
	if !sum.IsInfinity() {
		t.Fatalf("G + (-G) must equal point at infinity")
	}

	twoG := PointAdd(g, g)
	twoG2 := ScalarMult(big.NewInt(2), g)
	if !twoG.IsOnCurve() || twoG.X.Cmp(twoG2.X) != 0 || twoG.Y.Cmp(twoG2.Y) != 0 {
		t.Fatalf("PointAdd(G, G) != ScalarMult(2, G)")
	}
}

// The key pairs of RFC 7748 section 6.1. The RFC writes them in little-endian byte order and clamps the private keys.
func TestGenPublicKeyRFC7748(t *testing.T) {
	for _, tc := range []struct{ name, private, public string }{
		{"Alice", "77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a",
			"8520f0098930a754748b7ddcb43ef75a0dbf3a0d26381af4eba4a98eaa9b4e6a"},
		{"Bob", "5dab087e624a8a4b79e17f8b83800ee66f3bb1292618b6fd1c2f8b27ff88e0eb",
			"de9edb7d7b7dc1b4d35b61c2ece435373f8343c85b78674dadfc7e146f882b4f"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := hex.DecodeString(tc.private)
			if err != nil {
				t.Fatal(err)
			}
			raw[0] &= 248
			raw[31] = raw[31]&127 | 64
			slices.Reverse(raw)

			pub, _, err := GenPublicKey([32]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			slices.Reverse(pub[:])
			if got := hex.EncodeToString(pub[:]); got != tc.public {
				t.Errorf("public key = %s, want %s", got, tc.public)
			}
		})
	}
}

func TestLiftXAndToMontgomeryRoundtrip(t *testing.T) {
	g := BasePoint()
	for _, k := range []int64{1, 2, 3, 7, 42, 1337, 999999} {
		pt := ScalarMult(big.NewInt(k), g)
		if !pt.IsOnCurve() {
			t.Fatalf("%d*G not on curve", k)
		}
		x, parity, err := ToMontgomery(pt)
		if err != nil {
			t.Fatalf("ToMontgomery(%d*G): %v", k, err)
		}
		lifted, err := LiftX(x[:], parity)
		if err != nil {
			t.Fatalf("LiftX(%d*G): %v", k, err)
		}
		if lifted.X.Cmp(pt.X) != 0 || lifted.Y.Cmp(pt.Y) != 0 {
			t.Fatalf("roundtrip mismatch for %d*G", k)
		}
	}

	// Montgomery u=0 has y=0 (2-torsion point), so odd parity must be rejected.
	if _, err := LiftX(make([]byte, 32), 0); err != nil {
		t.Fatalf("expected u=0 parity=0 to lift, got %v", err)
	}
	if _, err := LiftX(make([]byte, 32), 1); err == nil {
		t.Fatalf("expected u=0 parity=1 to fail")
	}
}

func TestRedP1Deterministic(t *testing.T) {
	pt1, err := RedP1([]byte("mikrotik-ecsrp5-test"), 1)
	if err != nil {
		t.Fatalf("RedP1 failed: %v", err)
	}
	if pt1.IsInfinity() || !pt1.IsOnCurve() {
		t.Fatalf("RedP1 returned invalid point")
	}
	if pt1.Y.Bit(0) != 1 {
		t.Fatalf("RedP1 parity = %d, want 1", pt1.Y.Bit(0))
	}

	pt2, err := RedP1([]byte("mikrotik-ecsrp5-test"), 1)
	if err != nil {
		t.Fatalf("RedP1 second call failed: %v", err)
	}
	if pt1.X.Cmp(pt2.X) != 0 || pt1.Y.Cmp(pt2.Y) != 0 {
		t.Fatalf("RedP1 is not deterministic")
	}
}

func TestECSRP5RoundtripAndKATs(t *testing.T) {
	var salt [16]byte
	for i := range salt {
		salt[i] = byte(0x10 + i)
	}
	var clientPriv [32]byte
	clientPriv[31] = 0x2a
	clientPriv[0] = 0x05

	var serverPriv [32]byte
	serverPriv[31] = 0x3b
	serverPriv[0] = 0x07

	// The answers come from a separate Python script that computes the exchange on the Montgomery curve itself. They are
	// not from the capture of a login to a router.
	const wantClientPub = "2768fb5423fd9d3254b45d9975f64c50863c7688ed09e26c89380be806dbe5cf"
	type answers struct {
		validator, serverPub string
		serverParity         byte
		confirmation         string
	}

	cases := []struct {
		name     string
		user     string
		password string
		want     *answers
	}{
		{name: "empty password admin", user: "admin", password: "", want: &answers{
			validator:    "1c9f4d348f5d9ab8614f69f83bf19f0bcff970a59d4d3e5d4b8189feb095a20c",
			serverPub:    "258298d43f764f573c6295eda8c21842fa0e389e91481f9db24aa5edd6960f12",
			serverParity: 0,
			confirmation: "915cbd3bf33b269d671a3af51550ec3d79b44a9a50c3fdbb6ebe0e6e079458b0",
		}},
		{name: "strong password", user: "admin", password: "Correct-Horse-Battery-Staple!99", want: &answers{
			validator:    "58b3720fdc41353791df0c8cbda6117907c6daf254b07ba2705c6f66f3c95de1",
			serverPub:    "589efad61d72babc540442fb2279be11de9f835d5234a885618f69836b8f03e1",
			serverParity: 1,
			confirmation: "bb0fcb4a02b4f821bdcba3fb2d438bad0bb91a7faea3f1c76b74b752ace6f0d2",
		}},
		{name: "colon in password", user: "ops", password: "a:b:c"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clientPub, clientParity, err := GenPublicKey(clientPriv)
			if err != nil {
				t.Fatalf("GenPublicKey(client): %v", err)
			}
			if got := hex.EncodeToString(clientPub[:]); got != wantClientPub || clientParity != 1 {
				t.Fatalf("client public key = %s, parity %d, want %s, parity 1", got, clientParity, wantClientPub)
			}

			// Step 1: server produces challenge (serverPub, serverParity) using same formula.
			vPriv, err := PasswordValidatorPriv(tc.user, tc.password, salt[:])
			if err != nil {
				t.Fatalf("PasswordValidatorPriv: %v", err)
			}
			vPub, _, err := GenPublicKey(vPriv)
			if err != nil {
				t.Fatalf("GenPublicKey(v): %v", err)
			}
			vMask, err := RedP1(vPub[:], 1)
			if err != nil {
				t.Fatalf("RedP1: %v", err)
			}
			srvK := new(big.Int).SetBytes(serverPriv[:])
			bPt := PointAdd(ScalarMult(srvK, BasePoint()), PointNeg(vMask))
			serverPub, serverParity, err := ToMontgomery(bPt)
			if err != nil {
				t.Fatalf("ToMontgomery(B): %v", err)
			}

			// Step 2: client computes confirmation code.
			confirm, err := ClientConfirmation(tc.user, tc.password, clientPriv, clientPub, serverPub, serverParity, salt)
			if err != nil {
				t.Fatalf("ClientConfirmation: %v", err)
			}
			if tc.want != nil {
				got := answers{hex.EncodeToString(vPriv[:]), hex.EncodeToString(serverPub[:]), serverParity, hex.EncodeToString(confirm[:])}
				if got != *tc.want {
					t.Fatalf("exchange = %+v, want %+v", got, *tc.want)
				}
			}

			// Step 3: server verifies matching password succeeds.
			srvPub2, srvParity2, ok, err := ServerChallengeAndVerify(tc.user, tc.password, serverPriv, salt, clientPub, clientParity, confirm)
			if err != nil {
				t.Fatalf("ServerChallengeAndVerify: %v", err)
			}
			if !ok {
				t.Fatalf("expected valid EC-SRP5 confirmation to verify")
			}
			if !bytes.Equal(srvPub2[:], serverPub[:]) || srvParity2 != serverParity {
				t.Fatalf("server public challenge mismatch")
			}

			// Step 4: wrong password must fail verification.
			_, _, badOK, err := ServerChallengeAndVerify(tc.user, tc.password+"wrong", serverPriv, salt, clientPub, clientParity, confirm)
			if err != nil {
				t.Fatalf("ServerChallengeAndVerify wrong pass err: %v", err)
			}
			if badOK {
				t.Fatalf("expected wrong password to fail EC-SRP5 verification")
			}
		})
	}
}

// RouterOS hashes two numbers without their leading zero bytes. The answers come from a separate Python script that computes
// the server side on the Montgomery curve itself.
func TestECSRP5ShortHashInput(t *testing.T) {
	for _, tc := range []struct {
		name, user, password, salt, clientPriv, serverPriv string
		serverPub                                          string
		serverParity                                       byte
		confirmation                                       string
	}{
		{
			name: "hash of the validator", user: "ops", password: "",
			salt:         "07af251904d2b75a9f520b431c10f125",
			clientPriv:   "087b422c9dab81ec00721275ca914f1d32cfbcbac5c0964513453b9bb5c0e621",
			serverPriv:   "01bcd0a6aa5a5a3a3f4892e31b7630590ec9024c34c3d2aa72954ef2c3d435bf",
			serverPub:    "0a78fca442eef2899e0ba71142e58fa27369b3fb5ec5252ae86d4c81c638a6d6",
			serverParity: 1,
			confirmation: "bed002e62d43c7eba22c8c29dbfc42058062c06cce326b56ddc03e545c48805f",
		},
		{
			name: "shared point", user: "admin", password: "S3cret-Test",
			salt:         "dbc1a549276cfed0681a125910a7493c",
			clientPriv:   "07b08335629155cc2247c22a237295bb7b0d8b067e71df6aafdc1ba8c6395315",
			serverPriv:   "0731f04148380ea42ffade431d789299f1971ad4aca884de35a331169eddf588",
			serverPub:    "3b6ad9c9c6c58157dc0dde47e06ca1a5042f897cdca6543398fe1860ea240ee2",
			serverParity: 1,
			confirmation: "8e4a58b291129c48b56677ce48fd395a6829d42535e076e25d0512c50328dd06",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decode := func(s string) []byte {
				raw, err := hex.DecodeString(s)
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			salt := [16]byte(decode(tc.salt))
			clientPriv := [32]byte(decode(tc.clientPriv))
			serverPub := [32]byte(decode(tc.serverPub))

			clientPub, clientParity, err := GenPublicKey(clientPriv)
			if err != nil {
				t.Fatal(err)
			}
			confirm, err := ClientConfirmation(tc.user, tc.password, clientPriv, clientPub, serverPub, tc.serverParity, salt)
			if err != nil {
				t.Fatal(err)
			}
			if got := hex.EncodeToString(confirm[:]); got != tc.confirmation {
				t.Errorf("confirmation = %s, want %s", got, tc.confirmation)
			}

			gotPub, gotParity, ok, err := ServerChallengeAndVerify(tc.user, tc.password, [32]byte(decode(tc.serverPriv)), salt,
				clientPub, clientParity, [32]byte(decode(tc.confirmation)))
			if err != nil {
				t.Fatal(err)
			}
			if gotPub != serverPub || gotParity != tc.serverParity {
				t.Errorf("server public key = %x, parity %d, want %s, parity %d", gotPub, gotParity, tc.serverPub, tc.serverParity)
			}
			if !ok {
				t.Error("the server refused the right confirmation")
			}
		})
	}
}

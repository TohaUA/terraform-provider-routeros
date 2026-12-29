package tlspin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	want := strings.Repeat("ab", 32)
	for _, in := range []string{
		want,
		strings.ToUpper(want),
		" sha256:" + want + " ",
		"SHA256:" + strings.TrimSuffix(strings.Repeat("AB:", 32), ":"),
		strings.Repeat("ab ", 32),
	} {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "sha256:", want[:62], want + "ab", strings.Repeat("zz", 32), "sha1:" + want} {
		if got, err := Normalize(in); err == nil {
			t.Errorf("Normalize(%q) = %q, want an error", in, got)
		}
	}
}

func TestVerifyPeerCertificate(t *testing.T) {
	leaf, other := []byte("leaf"), []byte("other")
	sum := sha256.Sum256(leaf)
	verify := VerifyPeerCertificate(hex.EncodeToString(sum[:]))

	if err := verify([][]byte{leaf, other}, nil); err != nil {
		t.Errorf("the pinned leaf was rejected: %v", err)
	}
	for name, chain := range map[string][][]byte{"no certificate": nil, "another leaf": {other}, "pinned one not first": {other, leaf}} {
		if err := verify(chain, nil); !errors.Is(err, ErrMismatch) {
			t.Errorf("%s: error = %v, want ErrMismatch", name, err)
		}
	}
	if err := VerifyPeerCertificate("")([][]byte{leaf}, nil); !errors.Is(err, ErrMismatch) {
		t.Errorf("an empty pin accepted a certificate: %v", err)
	}
}

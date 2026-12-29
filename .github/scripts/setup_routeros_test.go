package main

import (
	"testing"

	"github.com/go-routeros/routeros/v3"
	"github.com/go-routeros/routeros/v3/proto"
)

func TestVerifyRouterOSBuild(t *testing.T) {
	for _, tc := range []struct {
		name, raw, expected string
		wantErr             bool
	}{
		{"stable", "7.25.3 (stable)", "7.25.3", false},
		{"stable without channel", "7.25.3", "7.25.3", false},
		{"empty", "", "7.25.3", true},
		{"whitespace", "  ", "7.25.3", true},
		{"older patch", "7.25.2", "7.25.3", true},
		{"longer patch", "7.25.30", "7.25.3", true},
		{"release candidate", "7.25.3rc1", "7.25.3", true},
		{"exact preview", "7.26rc4 (testing)", "7.26rc4", false},
		{"preview for stable", "7.26rc4 (testing)", "7.26", true},
		{"different preview", "7.26rc4 (testing)", "7.26rc3", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyRouterOSBuild(tc.raw, tc.expected); (err != nil) != tc.wantErr {
				t.Fatalf("verifyRouterOSBuild(%q, %q) = %v, wantErr %v", tc.raw, tc.expected, err, tc.wantErr)
			}
		})
	}
}

func TestSetupRejectsWrongBuildBeforeFixtures(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []*proto.Sentence
	}{
		{"no records", nil},
		{"wrong build", []*proto.Sentence{{Map: map[string]string{"version": "7.25.2 (stable)"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			run := func(args []string) (*routeros.Reply, error) {
				if args[0] != "/system/resource/print" {
					t.Fatalf("unexpected command on unverified router: %v", args)
				}
				reads++
				return &routeros.Reply{Re: tc.rows}, nil
			}
			if err := setupRouterOS(run, "7.25.3"); err == nil || reads != 1 {
				t.Fatalf("expected setup to fail after one version read, got %d reads and error %v", reads, err)
			}
		})
	}
}

func TestSetupAllowsMatchingAndUnpinnedBuilds(t *testing.T) {
	for _, tc := range []struct {
		name, expected string
	}{
		{"matrix", "7.25.3"},
		{"local", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verified, fixture := false, false
			run := func(args []string) (*routeros.Reply, error) {
				switch args[0] {
				case "/system/resource/print":
					verified = true
					return &routeros.Reply{Re: []*proto.Sentence{{Map: map[string]string{"version": "7.25.3 (stable)"}}}}, nil
				case "/certificate/add":
					if tc.expected != "" && !verified {
						t.Fatal("fixture creation before version read")
					}
					fixture = true
				}
				return &routeros.Reply{}, nil
			}
			if err := setupRouterOS(run, tc.expected); err != nil || !fixture {
				t.Fatalf("fixture creation = %v, error = %v", fixture, err)
			}
		})
	}
}

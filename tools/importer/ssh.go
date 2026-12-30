package main

import (
	"bytes"
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type HostKeyOptions struct {
	KnownHostsPath        string
	HostKeyFingerprint    string
	InsecureIgnoreHostKey bool
}

func defaultKnownHostsPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".ssh", "known_hosts")
}

func BuildHostKeyCallback(opts HostKeyOptions, stderr io.Writer) (ssh.HostKeyCallback, error) {
	fingerprint := strings.TrimSpace(opts.HostKeyFingerprint)

	if opts.InsecureIgnoreHostKey && fingerprint != "" {
		return nil, fmt.Errorf("-insecure-ignore-host-key and -host-key-fingerprint are mutually exclusive")
	}

	if opts.InsecureIgnoreHostKey {
		if stderr != nil {
			fmt.Fprintln(stderr, "WARNING: SSH host key verification disabled (-insecure-ignore-host-key); connection is vulnerable to MITM attacks.")
		}
		return ssh.InsecureIgnoreHostKey(), nil
	}

	if fingerprint != "" {
		if !strings.HasPrefix(fingerprint, "SHA256:") {
			return nil, fmt.Errorf("invalid -host-key-fingerprint %q: must start with \"SHA256:\"", opts.HostKeyFingerprint)
		}
		normalized := "SHA256:" + strings.TrimRight(strings.TrimPrefix(fingerprint, "SHA256:"), "=")
		if len(normalized) <= len("SHA256:") {
			return nil, fmt.Errorf("invalid -host-key-fingerprint %q: empty SHA256 digest", opts.HostKeyFingerprint)
		}
		return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			actual := ssh.FingerprintSHA256(key)
			if subtle.ConstantTimeCompare([]byte(actual), []byte(normalized)) != 1 {
				return fmt.Errorf("SSH host key fingerprint mismatch for %s (%s): got %s, want %s", hostname, remote, actual, normalized)
			}
			return nil
		}, nil
	}

	knownHostsPath := strings.TrimSpace(opts.KnownHostsPath)
	if knownHostsPath == "" {
		return nil, fmt.Errorf("no known_hosts path available: specify -known-hosts, -host-key-fingerprint, or -insecure-ignore-host-key")
	}

	cb, err := knownhosts.New(knownHostsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load known_hosts file %q: %w (provide a valid -known-hosts file, pin -host-key-fingerprint, or pass -insecure-ignore-host-key)", knownHostsPath, err)
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if err := cb(hostname, remote, key); err != nil {
			return fmt.Errorf("SSH host key verification failed for %s using -known-hosts %q (add the host key, pin -host-key-fingerprint, or pass -insecure-ignore-host-key): %w", hostname, knownHostsPath, err)
		}
		return nil
	}, nil
}

func normalizeSSHAddr(host string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	trimmed := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	return net.JoinHostPort(trimmed, "22")
}

type SshConnection struct {
	client *ssh.Client
}

func NewSsh(host, username, password string, hostKeyCallback ssh.HostKeyCallback) (*SshConnection, error) {
	if hostKeyCallback == nil {
		return nil, fmt.Errorf("SSH host key callback must not be nil")
	}

	addr := normalizeSSHAddr(host)
	config := &ssh.ClientConfig{
		User: username,
		Auth: []ssh.AuthMethod{
			ssh.Password(password),
		},
		HostKeyCallback: hostKeyCallback,
		Timeout:         10 * time.Second,
	}
	client, err := ssh.Dial("tcp", addr, config)
	if err != nil {
		return nil, fmt.Errorf("failed to dial %s: %w", addr, err)
	}

	return &SshConnection{
		client: client,
	}, nil
}

func (c *SshConnection) Close() error {
	return c.client.Close()
}

func (c *SshConnection) Run(cmd string) (string, error) {
	session, err := c.client.NewSession()
	if err != nil {
		return "", fmt.Errorf("failed to create session, %v", err)
	}
	defer session.Close()

	var b bytes.Buffer
	session.Stdout = &b
	if err := session.Run(cmd); err != nil {
		return "", fmt.Errorf("failed to run, %v", err.Error())
	}
	return b.String(), nil
}

func GetMikrotikConfig(conn *SshConnection) (string, error) {
	return conn.Run("/export terse")
}

type commandRunner interface {
	Run(cmd string) (string, error)
}

// GetResourceId returns the ID of the only entry that has requiredFields. If several entries have them, it adds "dynamic=no"
// and the extraFields one by one until one entry is left. It returns "?" if there is no such entry.
func GetResourceId(conn commandRunner, path string, requiredFields, extraFields []string) string {
	filter := strings.Join(requiredFields, " ")

	// A value can be a secret, so the log only has the names.
	var fields []string
	for _, field := range requiredFields {
		name, _, _ := strings.Cut(field, "=")
		fields = append(fields, name)
	}
	names := strings.Join(fields, ", ")

	log.Debugf("Searching id in %v by: %v", path, names)
	if id := findID(conn, path, filter); id != "" {
		log.Infof("Found id %v in %v by: %v", id, path, names)
		return id
	}

	count, err := countEntries(conn, path, filter)
	if err != nil {
		log.Errorf("Error searching in %v: %v", path, err)
		return "?"
	}
	if count == 0 {
		log.Warnf("Id not found in %v by: %v", path, names)
		return "?"
	}

	for _, field := range append([]string{"dynamic=no"}, extraFields...) {
		if count == 1 {
			break
		}
		// The menu may not have the property, or a search may need another form of the value than the export has.
		narrowed := filter + " " + field
		n, err := countEntries(conn, path, narrowed)
		name, _, _ := strings.Cut(field, "=")
		log.Debugf("Searching id in %v also by %v: %v entries, error: %v", path, name, n, err)
		if err != nil || n == 0 {
			continue
		}
		filter, count = narrowed, n
	}

	if count > 1 {
		log.Warnf("%v entries in %v have the same exported fields", count, path)
		return "?"
	}

	id := findID(conn, path, filter)
	if id == "" {
		log.Warnf("Id not found in %v", path)
		return "?"
	}
	log.Info("Found id ", id, " in ", path)
	return id
}

// findID returns "" if filter does not match exactly one entry, because "get" accepts only one.
func findID(conn commandRunner, path, filter string) string {
	res, err := conn.Run(fmt.Sprintf(":put [%v get [ find %v ]]", path, filter))
	if err != nil {
		log.Debug("Error running command: ", err)
		return ""
	}
	if ss := reId.FindStringSubmatch(res); len(ss) == 2 {
		return ss[1]
	}
	return ""
}

func countEntries(conn commandRunner, path, filter string) (int, error) {
	res, err := conn.Run(fmt.Sprintf(":put [:len [%v find %v]]", path, filter))
	if err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(res))
	if err != nil {
		// The reply can quote the command, so it is not part of the error.
		return 0, fmt.Errorf("the router did not return a number")
	}
	return count, nil
}

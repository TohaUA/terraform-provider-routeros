package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/go-routeros/routeros/v3"
)

var (
	commands = []string{
		"/certificate/add name=ssl common-name=router key-size=prime256v1",
		"/certificate/sign .id=ssl",
		"/ip/service/set .id=www-ssl disabled=no certificate=ssl",
		"/ip/service/set .id=api-ssl disabled=no certificate=ssl",
		"/interface/bridge/add name=bridge",
		"/ip/pool/add name=dhcp ranges=192.168.88.100-192.168.88.200",
		"/interface/wireguard/add name=wg1",
		"/interface/list/add name=list",
		"/interface/print",
		// Recorded in the job log as part of each run's evidence.
		"/system/package/print",
	}
)

func main() {
	username := os.Getenv("ROS_USERNAME")
	password := os.Getenv("ROS_PASSWORD")
	host := os.Getenv("ROS_IP_ADDRESS")

	if username == "" {
		username = "admin"
	}

	if host == "" {
		if l := len(os.Args); l > 0 {
			host = os.Args[l-1]
		} else {
			log.Fatal("The IP address of the router must be set")
		}
	}

	var err error
	var client *routeros.Client
	for i := 0; i < 12; i++ {
		log.Printf("Connection attempt #%v... ", i)
		client, err = connect(host+":8728", username, password, 10*time.Second)
		if err == nil {
			break
		}
		log.Println(err)
		time.Sleep(5 * time.Second)
	}
	if err != nil {
		log.Fatal("Host is not available")
	}
	defer client.Close()

	if err := setupRouterOS(client.RunArgs, os.Getenv("ROS_VERSION")); err != nil {
		log.Fatal(err)
	}
}

func verifyRouterOSBuild(raw, expected string) error {
	fields := strings.Fields(raw)
	if len(fields) == 0 || fields[0] != expected {
		return fmt.Errorf("expected RouterOS %q, device reported %q", expected, raw)
	}
	return nil
}

func setupRouterOS(run func([]string) (*routeros.Reply, error), expected string) error {
	// Local setup without a matrix can omit ROS_VERSION.
	if expected != "" {
		resource, err := run([]string{"/system/resource/print"})
		if err != nil {
			return fmt.Errorf("reading RouterOS build: %w", err)
		}
		if len(resource.Re) != 1 {
			return fmt.Errorf("expected one /system/resource record, got %d", len(resource.Re))
		}
		raw := resource.Re[0].Map["version"]
		log.Printf("RouterOS reported version %q", raw)
		if err := verifyRouterOSBuild(raw, expected); err != nil {
			return err
		}
	}

	// This script prepares disposable CHR test VMs. Release serial0 so the
	// serial-port acceptance case can update it without manual preparation.
	consoles, err := run([]string{"/system/console/print", "?port=serial0"})
	if err != nil {
		return err
	}
	for _, console := range consoles.Re {
		if console.Map["disabled"] == "true" {
			continue
		}
		if _, err := run([]string{"/system/console/disable", "=.id=" + console.Map[".id"]}); err != nil {
			return err
		}
	}

	for _, command := range commands {
		cmd := strings.Split(command, " ")

		for i, c := range cmd {
			if strings.ContainsRune(c, '=') && len(c) > 0 && c[0] != '=' {
				cmd[i] = "=" + c
			}
		}

		log.Println(cmd)

		res, err := run(cmd)
		if err != nil {
			return err
		}

		log.Println(res)
	}
	return nil
}

// connect dials and logs in within timeout. A booting router accepts the
// connection and then stalls, so the limit has to cover the login too. It is
// lifted afterwards: commands such as certificate signing take longer.
func connect(address, username, password string, timeout time.Duration) (*routeros.Client, error) {
	conn, err := net.DialTimeout("tcp", address, timeout)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		conn.Close()
		return nil, err
	}
	client, err := routeros.NewClient(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err := client.Login(username, password); err != nil {
		client.Close()
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

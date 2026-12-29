// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

// Command l2spike prints the state of the test router that matters for the layer-2 bootstrap. With the argument "snapshot"
// it prints only the rows and properties that a repeated bootstrap must not change.
package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-routeros/routeros/v3"
)

func main() {
	host := os.Getenv("ROS_IP_ADDRESS")
	if host == "" {
		host = "127.0.0.1"
	}
	user := os.Getenv("ROS_USERNAME")
	if user == "" {
		user = "admin"
	}
	pass := os.Getenv("ROS_PASSWORD")

	var client *routeros.Client
	var err error
	for i := 0; i < 60; i++ {
		if i > 0 && i%6 == 0 {
			log.Printf("waiting for RouterOS API at %s:8728 (attempt %d/60): %v", host, i+1, err)
		}
		client, err = routeros.DialTimeout(host+":8728", user, pass, 10*time.Second)
		if err == nil {
			break
		}
		time.Sleep(5 * time.Second)
	}
	if err != nil {
		log.Fatalf("API dial failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	if len(os.Args) > 1 && os.Args[1] == "snapshot" {
		for _, q := range []struct{ path, properties string }{
			{"/ip/address/print", ".id,address,interface,disabled"},
			{"/certificate/print", ".id,name,fingerprint"},
			{"/ip/service/print", ".id,name,certificate,disabled,dynamic"},
		} {
			res, err := client.Run(q.path, "=.proplist="+q.properties)
			if err != nil {
				log.Fatalf("%s: %v", q.path, err)
			}
			for _, re := range res.Re {
				// Every open connection to a service is a dynamic row.
				if re.Map["dynamic"] != "true" {
					fmt.Println(q.path, re.Map)
				}
			}
		}
		return
	}

	phase := strings.Join(os.Args[1:], " ")
	for _, path := range []string{
		"/system/resource/print",
		"/interface/print",
		"/ip/address/print",
		"/ipv6/address/print",
		"/tool/mac-server/print",
		"/tool/mac-server/mac-winbox/print",
		"/ip/neighbor/discovery-settings/print",
		"/ip/service/print",
		"/certificate/print",
		"/system/script/environment/print",
	} {
		fmt.Printf("=== SPIKE (%s): %s ===\n", phase, path)
		res, err := client.Run(path)
		if err != nil {
			fmt.Printf("  error: %v\n", err)
			continue
		}
		for _, re := range res.Re {
			fmt.Printf("  %v\n", re.Map)
		}
	}
}

//go:build !linux && !darwin

// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package macboot

import (
	"context"
	"net"
)

// Nothing to set: bindSocketToInterface refuses to open the socket on these systems.
func setCommonUDPSocketOptions(uintptr) error { return nil }

func bindSocketToInterface(_ uintptr, _ string, _ int) error {
	return errInterfacePinUnsupported
}

func openUnprivilegedFallback(_ context.Context, _ *net.Interface, _ net.IP, _ int) (boundPacketConn, error) {
	return nil, errInterfacePinUnsupported
}

//go:build linux

package agent

import controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"

func scanPlatformListeningSockets(managed map[hostSocketKey]bool) ([]*controlv1.HostListeningSocket, error) {
	return scanHostListeningSocketsFromFiles(
		"/proc/net/tcp",
		"/proc/net/tcp6",
		"/proc/net/udp",
		"/proc/net/udp6",
		managed,
	)
}

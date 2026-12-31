//go:build !linux && !windows

package agent

import (
	"errors"

	controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"
)

func scanPlatformListeningSockets(_ map[hostSocketKey]bool) ([]*controlv1.HostListeningSocket, error) {
	return nil, errors.New("host port scanning is only supported on Linux and Windows")
}

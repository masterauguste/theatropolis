package agent

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"

	controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"
	"github.com/masterauguste/theatropolis/internal/singbox"
)

type hostSocketKey struct {
	network string
	address string
	port    uint16
}

type activeConfigPathProvider interface {
	ActiveConfigPath() string
}

func scanHostListeningSockets(activeConfigPath string) ([]*controlv1.HostListeningSocket, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("host port scanning is only supported on Linux")
	}
	managed := managedHostSockets(activeConfigPath)
	return scanHostListeningSocketsFromFiles(
		"/proc/net/tcp",
		"/proc/net/tcp6",
		"/proc/net/udp",
		"/proc/net/udp6",
		managed,
	)
}

func scanHostListeningSocketsFromFiles(
	tcpPath, tcp6Path, udpPath, udp6Path string,
	managed map[hostSocketKey]bool,
) ([]*controlv1.HostListeningSocket, error) {
	seen := make(map[hostSocketKey]struct{})
	type source struct {
		path    string
		network string
		ipv6    bool
		isUDP   bool
	}
	sources := []source{
		{path: tcpPath, network: "tcp", ipv6: false, isUDP: false},
		{path: tcp6Path, network: "tcp", ipv6: true, isUDP: false},
		{path: udpPath, network: "udp", ipv6: false, isUDP: true},
		{path: udp6Path, network: "udp", ipv6: true, isUDP: true},
	}
	readable := 0
	var lastErr error
	for _, src := range sources {
		if src.path == "" {
			continue
		}
		f, err := os.Open(src.path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				lastErr = err
			}
			continue
		}
		readable++
		parseProcNetSockets(f, src.network, src.ipv6, src.isUDP, seen)
		_ = f.Close()
	}
	if readable == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("unable to read /proc/net socket tables")
	}

	keys := make([]hostSocketKey, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].port != keys[j].port {
			return keys[i].port < keys[j].port
		}
		if keys[i].network != keys[j].network {
			return keys[i].network < keys[j].network
		}
		return keys[i].address < keys[j].address
	})
	if len(keys) > 4096 {
		keys = keys[:4096]
	}
	result := make([]*controlv1.HostListeningSocket, 0, len(keys))
	for _, k := range keys {
		result = append(result, &controlv1.HostListeningSocket{
			Network: k.network,
			Address: k.address,
			Port:    uint32(k.port),
			Managed: managed[k],
		})
	}
	return result, nil
}

func parseProcNetSockets(r io.Reader, network string, ipv6, isUDP bool, out map[hostSocketKey]struct{}) {
	scanner := bufio.NewScanner(r)
	// Skip header line.
	if !scanner.Scan() {
		return
	}
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		localField := fields[1]
		remoteField := fields[2]
		stateField := fields[3]
		if !isUDP {
			// 0A = TCP_LISTEN
			if !strings.EqualFold(stateField, "0A") {
				continue
			}
		} else {
			// 07 = TCP_CLOSE (Linux state for bound listening UDP sockets);
			// require remote port 0000 to skip connected client UDP sockets.
			if !strings.EqualFold(stateField, "07") {
				continue
			}
			_, remPort, ok := splitHexAddrPort(remoteField)
			if !ok || remPort != 0 {
				continue
			}
		}
		ipHex, port, ok := splitHexAddrPort(localField)
		if !ok || port == 0 {
			continue
		}
		addr, ok := parseProcNetIP(ipHex, ipv6)
		if !ok {
			continue
		}
		out[hostSocketKey{network: network, address: addr.Unmap().String(), port: port}] = struct{}{}
	}
}

func splitHexAddrPort(field string) (string, uint16, bool) {
	colon := strings.LastIndexByte(field, ':')
	if colon <= 0 || colon >= len(field)-1 {
		return "", 0, false
	}
	port, err := strconv.ParseUint(field[colon+1:], 16, 16)
	if err != nil {
		return "", 0, false
	}
	return field[:colon], uint16(port), true
}

func parseProcNetIP(hexStr string, ipv6 bool) (netip.Addr, bool) {
	if !ipv6 {
		if len(hexStr) != 8 {
			return netip.Addr{}, false
		}
		word, err := strconv.ParseUint(hexStr, 16, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(word))
		return netip.AddrFrom4(b), true
	}
	if len(hexStr) != 32 {
		return netip.Addr{}, false
	}
	var b [16]byte
	for i := 0; i < 4; i++ {
		word, err := strconv.ParseUint(hexStr[i*8:(i+1)*8], 16, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		binary.NativeEndian.PutUint32(b[i*4:(i+1)*4], uint32(word))
	}
	return netip.AddrFrom16(b), true
}

func managedHostSockets(activeConfigPath string) map[hostSocketKey]bool {
	managed := map[hostSocketKey]bool{
		{network: "tcp", address: "::", port: singbox.PeerLatencyListenPort}:       true,
		{network: "tcp", address: "0.0.0.0", port: singbox.PeerLatencyListenPort}:  true,
		{network: "tcp", address: "127.0.0.1", port: singbox.ManagedUserAPIListenPort}: true,
		{network: "tcp", address: "127.0.0.1", port: 19091}:                        true,
	}
	if activeConfigPath == "" {
		return managed
	}
	raw, err := os.ReadFile(activeConfigPath)
	if err != nil {
		return managed
	}
	var doc struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
		Endpoints []struct {
			Type       string `json:"type"`
			ListenPort int    `json:"listen_port"`
		} `json:"endpoints"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return managed
	}
	mark := func(network, listen string, port int) {
		if port <= 0 || port > 65535 {
			return
		}
		p := uint16(port)
		listen = strings.TrimSpace(listen)
		if listen == "" || listen == "::" {
			managed[hostSocketKey{network: network, address: "::", port: p}] = true
			managed[hostSocketKey{network: network, address: "0.0.0.0", port: p}] = true
			return
		}
		if addr, err := netip.ParseAddr(listen); err == nil {
			managed[hostSocketKey{network: network, address: addr.Unmap().String(), port: p}] = true
		}
	}
	for _, inb := range doc.Inbounds {
		switch strings.ToLower(strings.TrimSpace(inb.Type)) {
		case "shadowsocks":
			mark("tcp", inb.Listen, inb.ListenPort)
			mark("udp", inb.Listen, inb.ListenPort)
		case "hysteria2":
			mark("udp", inb.Listen, inb.ListenPort)
		default:
			mark("tcp", inb.Listen, inb.ListenPort)
		}
	}
	for _, ep := range doc.Endpoints {
		if strings.ToLower(strings.TrimSpace(ep.Type)) == "wireguard" {
			mark("udp", "::", ep.ListenPort)
		}
	}
	return managed
}

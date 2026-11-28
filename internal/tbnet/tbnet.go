// Package tbnet finds the Thunderbolt network link (thunderbolt-net) to the
// other computer and makes sure it has an IPv4 address.
package tbnet

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Link is a Thunderbolt network interface with a usable IPv4 address.
type Link struct {
	Name    string
	Index   int
	IP      net.IP
	added   bool // the address was added by us and is removed by Close
	prefLen int
}

// SysRoot is the sysfs root (overridable in tests).
var SysRoot = "/sys"

// Find returns the names of network interfaces that belong to the
// Thunderbolt bus (thunderbolt-net), sorted.
func Find() []string {
	entries, _ := os.ReadDir(filepath.Join(SysRoot, "class/net"))
	var out []string
	for _, e := range entries {
		name := e.Name()
		sub, err := filepath.EvalSymlinks(filepath.Join(SysRoot, "class/net", name, "device/subsystem"))
		if (err == nil && filepath.Base(sub) == "thunderbolt") || strings.HasPrefix(name, "thunderbolt") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func ipv4Of(ifi *net.Interface) net.IP {
	addrs, _ := ifi.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip4 := n.IP.To4(); ip4 != nil {
				return ip4
			}
		}
	}
	return nil
}

// addressTimeout is how long Wait leaves address configuration to the
// system (NetworkManager, systemd-networkd) before assigning a link-local
// address itself.
const addressTimeout = 10 * time.Second

// Wait waits until a Thunderbolt network interface exists, brings it up and
// returns it with an IPv4 address, assigning a link-local one if the
// system does not configure the interface.
func Wait(ctx context.Context, logf func(string, ...any)) (*Link, error) {
	waitingLogged := false
	var seen time.Time
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if names := Find(); len(names) > 0 {
			ifi, err := net.InterfaceByName(names[0])
			if err == nil {
				if seen.IsZero() {
					seen = time.Now()
				}
				if ifi.Flags&net.FlagUp == 0 {
					if err := linkUp(ifi.Index); err != nil {
						return nil, fmt.Errorf("bringing up %s: %w", ifi.Name, err)
					}
				}
				if ip := ipv4Of(ifi); ip != nil {
					return &Link{Name: ifi.Name, Index: ifi.Index, IP: ip}, nil
				}
				if time.Since(seen) > addressTimeout {
					ip := linkLocalFor(ifi, peerAddrs(ifi.Name))
					if err := addAddr(ifi.Index, ip, 16); err != nil {
						return nil, fmt.Errorf("assigning %s to %s: %w", ip, ifi.Name, err)
					}
					logf("assigned link-local address %s to %s", ip, ifi.Name)
					return &Link{Name: ifi.Name, Index: ifi.Index, IP: ip, added: true, prefLen: 16}, nil
				}
			}
		} else if !waitingLogged {
			logf("waiting for a Thunderbolt network link (connect the other computer with a Thunderbolt cable; Ctrl+C aborts)")
			waitingLogged = true
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}

// Listen listens for TCP connections on the link's address only, so other
// networks cannot reach the service.
func (l *Link) Listen(port int) (net.Listener, error) {
	return net.Listen("tcp4", net.JoinHostPort(l.IP.String(), fmt.Sprint(port)))
}

// Close removes an address that Wait assigned.
func (l *Link) Close() error {
	if !l.added {
		return nil
	}
	l.added = false
	return delAddr(l.Index, l.IP, l.prefLen)
}

// linkLocalFor derives a stable 169.254.x.y address (RFC 3927 range
// 169.254.1.0 - 169.254.254.255) from the interface's hardware address,
// avoiding addresses already used by the peer.
func linkLocalFor(ifi *net.Interface, avoid []net.IP) net.IP {
	h := fnv.New32a()
	h.Write(ifi.HardwareAddr)
	h.Write([]byte(ifi.Name))
	v := h.Sum32()
	for i := uint32(0); ; i++ {
		x := v + i*7919
		ip := net.IPv4(169, 254, byte(1+x%254), byte(x>>8)).To4()
		used := false
		for _, a := range avoid {
			if a.Equal(ip) {
				used = true
				break
			}
		}
		if !used {
			return ip
		}
	}
}

// peerAddrs returns the IPv4 neighbours known on the interface.
func peerAddrs(dev string) []net.IP {
	f, err := os.Open("/proc/net/arp")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []net.IP
	sc := bufio.NewScanner(f)
	sc.Scan() // header
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 6 && fields[5] == dev {
			if ip := net.ParseIP(fields[0]); ip != nil {
				out = append(out, ip)
			}
		}
	}
	return out
}

var errNoIPv4 = errors.New("not an IPv4 address")

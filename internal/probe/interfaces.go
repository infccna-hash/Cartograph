package probe

import (
	"fmt"
	"net"
	"os"
	"strings"
)

// Interface is everything v0.1 reports about one network interface.
//
// NETWORKING NOTE: an "interface" is the point where the OS connects to a
// network. It can be physical (eth0, enp0s3, wlan0) or virtual (lo, docker0,
// tap0 for GNS3, veth* for containers). Each interface has:
//   - a name and an index (the kernel's number for it)
//   - a MAC address (Layer 2) if it is Ethernet-like
//   - zero or more IP addresses (Layer 3)
//   - a state: is it switched on, and is the cable/link actually working?
type Interface struct {
	Name  string `json:"name"`
	Index int    `json:"index"`

	// AdminState: did someone turn the interface ON? ("ip link set eth0 up")
	// Comes from the IFF_UP flag. Like "no shutdown" on a Cisco interface.
	AdminState Fact `json:"admin_state"`

	// OperState: is the link actually WORKING right now? A port can be
	// admin-up but oper-down when the cable is unplugged.
	// Cisco equivalent: "line protocol is up/down" in "show interfaces".
	OperState Fact `json:"oper_state"`

	// MAC: the Layer-2 hardware address, 6 bytes, e.g. "08:00:27:4e:66:a1".
	// ARP maps an IPv4 address (L3) to this MAC (L2) on the local segment.
	MAC Fact `json:"mac"`

	// MTU: Maximum Transmission Unit, the largest frame payload in bytes.
	// Ethernet default is 1500.
	MTU Fact `json:"mtu"`

	// IPv4: list of IPv4 addresses with prefix length (CIDR).
	IPv4 Fact `json:"ipv4"`
}

// IPv4Addr describes one IPv4 address on an interface.
//
// NETWORKING NOTE: "192.168.1.10/24" means:
//   - address        192.168.1.10
//   - prefix length  24  -> the first 24 bits are the NETWORK part
//   - netmask        255.255.255.0 (24 ones followed by 8 zeros)
//   - network        192.168.1.0  (address AND netmask)
//   - broadcast      192.168.1.255 (network with all host bits set to 1)
//
// Hosts in the same network talk directly (using ARP to find MACs).
// Anything outside it is sent to the default gateway.
type IPv4Addr struct {
	CIDR         string `json:"cidr"`
	Address      string `json:"address"`
	PrefixLength int    `json:"prefix_length"`
	Netmask      string `json:"netmask"`
	Network      string `json:"network"`
	Broadcast    string `json:"broadcast"`
}

const srcNetInterfaces = "go:net.Interfaces"

// CollectInterfaces lists all interfaces the kernel knows about.
//
// It returns an error only if the very first call fails (then we have no
// interfaces at all). Problems with a single interface never stop the
// others: they become "unknown" facts instead.
func CollectInterfaces() ([]Interface, error) {
	// net.Interfaces asks the kernel (via netlink on Linux) for the list.
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("net.Interfaces: %w", err)
	}

	result := make([]Interface, 0, len(ifaces))
	for _, ifc := range ifaces {
		result = append(result, describe(ifc))
	}
	return result, nil
}

// describe turns one net.Interface into our Interface struct.
func describe(ifc net.Interface) Interface {
	out := Interface{Name: ifc.Name, Index: ifc.Index}

	// --- Admin state -------------------------------------------------------
	// Flags is a bit set. "&" tests whether the FlagUp bit is set.
	if ifc.Flags&net.FlagUp != 0 {
		out.AdminState = Known("up", srcNetInterfaces+" (IFF_UP flag)")
	} else {
		out.AdminState = Known("down", srcNetInterfaces+" (IFF_UP flag)")
	}

	// --- Operational state -------------------------------------------------
	out.OperState = readOperState(ifc.Name)

	// --- MAC address -------------------------------------------------------
	// Loopback ("lo") and some tunnels have no hardware address at all.
	// That is a real, expected situation, so we say so instead of inventing
	// "00:00:00:00:00:00".
	if len(ifc.HardwareAddr) > 0 {
		out.MAC = Known(ifc.HardwareAddr.String(), srcNetInterfaces)
	} else {
		out.MAC = Unknown(srcNetInterfaces, "interface has no hardware address (normal for loopback and tunnels)")
	}

	// --- MTU ---------------------------------------------------------------
	out.MTU = Known(ifc.MTU, srcNetInterfaces)

	// --- IPv4 addresses ----------------------------------------------------
	out.IPv4 = collectIPv4(ifc)

	return out
}

// readOperState reads /sys/class/net/<name>/operstate.
//
// LINUX NOTE: /sys is a virtual filesystem; the kernel generates these
// "files" on the fly. Try it yourself: `cat /sys/class/net/eth0/operstate`.
// Possible values (RFC 2863): up, down, dormant, lowerlayerdown,
// notpresent, testing, unknown. Loopback usually says "unknown" because
// it has no physical link to test. We report the kernel's word as-is.
func readOperState(name string) Fact {
	path := "/sys/class/net/" + name + "/operstate"
	data, err := os.ReadFile(path)
	if err != nil {
		return Unknown(path, "could not read file: "+err.Error())
	}
	state := strings.TrimSpace(string(data))
	if state == "" {
		return Unknown(path, "file was empty")
	}
	return Known(state, path)
}

// collectIPv4 returns all IPv4 addresses on the interface.
func collectIPv4(ifc net.Interface) Fact {
	addrs, err := ifc.Addrs()
	if err != nil {
		return Unknown(srcNetInterfaces+" Addrs()", "could not read addresses: "+err.Error())
	}

	list := []IPv4Addr{} // empty slice -> JSON [] (not null): we looked, and there are none
	for _, a := range addrs {
		// Addrs() returns a generic net.Addr. On Linux each one is a
		// *net.IPNet (an IP plus its mask). The ", ok" form checks the type
		// safely instead of crashing.
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		// To4() returns nil for IPv6 addresses. v0.1 is IPv4 only.
		ip4 := ipnet.IP.To4()
		if ip4 == nil {
			continue
		}
		list = append(list, describeIPv4(ip4, ipnet.Mask))
	}
	return Known(list, srcNetInterfaces+" Addrs()")
}

// describeIPv4 does the subnet math. Study this function with pen and paper.
func describeIPv4(ip net.IP, mask net.IPMask) IPv4Addr {
	// Size() counts the 1-bits in the mask: 255.255.255.0 -> 24.
	prefix, _ := mask.Size()

	// A mask may come back as 16 bytes (IPv6 form); keep the last 4.
	if len(mask) == net.IPv6len {
		mask = mask[12:]
	}

	network := make(net.IP, 4)
	broadcast := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		network[i] = ip[i] & mask[i]    // AND keeps only network bits
		broadcast[i] = ip[i] | ^mask[i] // OR with inverted mask sets all host bits to 1
	}

	return IPv4Addr{
		CIDR:         fmt.Sprintf("%s/%d", ip, prefix),
		Address:      ip.String(),
		PrefixLength: prefix,
		Netmask:      net.IP(mask).String(),
		Network:      network.String(),
		Broadcast:    broadcast.String(),
	}
}

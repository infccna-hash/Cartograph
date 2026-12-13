// Package topology turns collected facts into a map of the network:
// devices, the physical links between them, and the IP subnets (segments)
// they share. Every element says HOW sure we are, and WHY.
package topology

// Confidence levels. These are the most important words in Cartograph's
// output, so they are defined once, here, and used everywhere.
const (
	// Verified: two independent observations agree.
	//   - a device: it answered SNMP and told us its own name.
	//   - a link: BOTH ends list each other as LLDP/CDP neighbors on the
	//     same pair of ports.
	StatusVerified = "verified"

	// Reported: exactly one first-hand observation, not yet confirmed.
	//   - a device: a neighbor announced it over LLDP/CDP, but we did not
	//     (or could not) poll it ourselves.
	//   - a link: only ONE end lists the other as a neighbor.
	StatusReported = "reported"

	// Observed: we know something is at this address, but not what it is.
	//   - a host: it answered ping, or appears in an ARP table.
	StatusObserved = "observed"

	// Inferred: a conclusion drawn by reasoning, not seen directly.
	//   - a segment: interfaces are configured in the same IP subnet, so we
	//     infer they share a broadcast domain. We did not see the wiring.
	StatusInferred = "inferred"
)

// SchemaVersion identifies the JSON layout, so later tools can read old files.
const SchemaVersion = "cartograph.topology/v1"

// Topology is the full result of one discovery run.
type Topology struct {
	Schema      string    `json:"schema"`
	GeneratedAt string    `json:"generated_at"`
	Scope       []string  `json:"scope"`
	Summary     Summary   `json:"summary"`
	Devices     []Device  `json:"devices"`
	Links       []Link    `json:"links"`
	Segments    []Segment `json:"segments"`
	Warnings    []string  `json:"warnings"`
}

// Summary counts things, for a quick look.
type Summary struct {
	NetworkDevices  int `json:"network_devices"`
	Hosts           int `json:"hosts"`
	LinksVerified   int `json:"links_verified"`
	LinksReported   int `json:"links_reported"`
	Segments        int `json:"segments"`
	DevicesVerified int `json:"devices_verified"`
	DevicesReported int `json:"devices_reported"`
}

// Evidence is one observation that supports an element of the topology.
// Source uses the same "method:where:what" form as facts, e.g.
// "snmp:192.168.99.1:lldpRemTable" or "icmp:192.168.99.50".
type Evidence struct {
	Source     string `json:"source"`
	ObservedAt string `json:"observed_at"`
	Detail     string `json:"detail"`
}

// Device is a node of the map: a router/switch, or a host we only observed.
type Device struct {
	ID           string      `json:"id"`   // "dev:r1" or "host:192.168.99.50"
	Kind         string      `json:"kind"` // "network-device" or "host"
	Name         string      `json:"name"`
	Status       string      `json:"status"`
	ManagementIP string      `json:"management_ip,omitempty"`
	Platform     string      `json:"platform,omitempty"`
	SysObjectID  string      `json:"sys_object_id,omitempty"`
	Addresses    []string    `json:"addresses,omitempty"` // "192.168.99.1/24 on GigabitEthernet0/1"
	MACs         []string    `json:"macs,omitempty"`      // hosts: MACs seen in ARP tables
	Interfaces   []Interface `json:"interfaces,omitempty"`
	Evidence     []Evidence  `json:"evidence"`
	Notes        []string    `json:"notes,omitempty"`
}

// Interface is a port of a polled device.
type Interface struct {
	Name  string   `json:"name"`
	Alias string   `json:"alias,omitempty"`
	Admin string   `json:"admin_status,omitempty"`
	Oper  string   `json:"oper_status,omitempty"`
	MAC   string   `json:"mac,omitempty"`
	IPs   []string `json:"ips,omitempty"`
}

// Endpoint is one end of a link.
type Endpoint struct {
	Device string `json:"device"` // a Device.ID
	Port   string `json:"port"`
}

// Link is a physical (layer 2) connection between two ports.
type Link struct {
	ID        string     `json:"id"`
	A         Endpoint   `json:"a"`
	B         Endpoint   `json:"b"`
	Status    string     `json:"status"`
	Protocols []string   `json:"protocols"` // which neighbor protocols reported it
	Evidence  []Evidence `json:"evidence"`
	Notes     []string   `json:"notes,omitempty"`
}

// Segment is an IP subnet and the interfaces configured inside it.
type Segment struct {
	Network  string     `json:"network"` // "192.168.99.0/24"
	Status   string     `json:"status"`  // always inferred, see StatusInferred
	Members  []Member   `json:"members"`
	Evidence []Evidence `json:"evidence"`
	Notes    []string   `json:"notes,omitempty"`
}

// Member is one address inside a segment.
type Member struct {
	Device string `json:"device"`
	Port   string `json:"port,omitempty"`
	IP     string `json:"ip"`
	// Basis says why this member is here: "configured" (the device's own
	// ipAddrTable) or "address-in-subnet" (a host whose IP falls inside).
	Basis string `json:"basis"`
}

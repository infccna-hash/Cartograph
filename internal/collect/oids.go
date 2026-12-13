// Package collect reads one device over SNMP and turns raw OIDs into a
// structured snapshot: identity, interfaces, IP addresses, ARP table and
// LLDP/CDP neighbors.
package collect

// The OIDs Cartograph reads, with the MIB each one comes from.
// Comments give the name you would see in `snmpwalk` with MIBs loaded,
// so you can look each one up (e.g. on oidref.com or in the RFC).
const (
	// SNMPv2-MIB (RFC 3418): the "system" group, one value per device.
	oidSysDescr    = "1.3.6.1.2.1.1.1.0" // free text: vendor, OS, version
	oidSysObjectID = "1.3.6.1.2.1.1.2.0" // vendor + model as an OID (1.3.6.1.4.1.9.* = Cisco)
	oidSysUpTime   = "1.3.6.1.2.1.1.3.0" // time since the agent restarted, in 1/100 s
	oidSysName     = "1.3.6.1.2.1.1.5.0" // hostname (on IOS includes the domain if "ip domain-name" is set)
	oidSystem      = "1.3.6.1.2.1.1"

	// IF-MIB (RFC 2863): ifTable, one row per interface, indexed by ifIndex.
	oidIfDescr     = "1.3.6.1.2.1.2.2.1.2" // "GigabitEthernet0/1"
	oidIfType      = "1.3.6.1.2.1.2.2.1.3" // 6 = ethernetCsmacd, 24 = softwareLoopback, 53 = propVirtual (VLAN SVI)
	oidIfMtu       = "1.3.6.1.2.1.2.2.1.4"
	oidIfPhysAddr  = "1.3.6.1.2.1.2.2.1.6"     // MAC address
	oidIfAdmin     = "1.3.6.1.2.1.2.2.1.7"     // 1 up, 2 down ("shutdown")
	oidIfOper      = "1.3.6.1.2.1.2.2.1.8"     // 1 up, 2 down, 7 lowerLayerDown...
	oidIfName      = "1.3.6.1.2.1.31.1.1.1.1"  // ifXTable: short name "Gi0/1"
	oidIfHighSpeed = "1.3.6.1.2.1.31.1.1.1.15" // ifXTable: speed in Mbit/s
	oidIfAlias     = "1.3.6.1.2.1.31.1.1.1.18" // ifXTable: the "description" you configure

	// IP-MIB (RFC 4293, legacy ipAddrTable): which IPv4 addresses the device owns.
	oidIPAdEntIfIndex = "1.3.6.1.2.1.4.20.1.2" // index = the IP address itself
	oidIPAdEntNetMask = "1.3.6.1.2.1.4.20.1.3"

	// IP-MIB ipNetToMediaTable: the device's ARP cache (IP -> MAC per interface).
	oidIPNetToMediaPhys = "1.3.6.1.2.1.4.22.1.2" // index = ifIndex.a.b.c.d
	oidIPNetToMediaType = "1.3.6.1.2.1.4.22.1.4" // 2 invalid, 3 dynamic, 4 static

	// LLDP-MIB (IEEE 802.1AB). LLDP is the vendor-neutral neighbor protocol.
	oidLldpLocPortIDSubtype = "1.0.8802.1.1.2.1.3.7.1.2" // index = lldpLocPortNum
	oidLldpLocPortID        = "1.0.8802.1.1.2.1.3.7.1.3"
	oidLldpLocPortDesc      = "1.0.8802.1.1.2.1.3.7.1.4"
	oidLldpRemTable         = "1.0.8802.1.1.2.1.4.1.1" // index = timeMark.localPortNum.remIndex
	oidLldpRemManAddrTable  = "1.0.8802.1.1.2.1.4.2.1" // index = ...remIndex.addrSubtype.len.addr

	// CISCO-CDP-MIB. CDP is Cisco's own neighbor protocol, on by default on IOS.
	oidCdpCacheTable = "1.3.6.1.4.1.9.9.23.1.2.1.1" // index = ifIndex.deviceIndex
)

// lldpRemTable column numbers.
const (
	lldpRemChassisIDSubtype = 4
	lldpRemChassisID        = 5
	lldpRemPortIDSubtype    = 6
	lldpRemPortID           = 7
	lldpRemPortDesc         = 8
	lldpRemSysName          = 9
	lldpRemSysDesc          = 10
)

// cdpCacheTable column numbers.
const (
	cdpCacheAddressType = 3 // 1 = ip
	cdpCacheAddress     = 4
	cdpCacheDeviceID    = 6
	cdpCacheDevicePort  = 7
	cdpCachePlatform    = 8
)

var ifStatusNames = map[int64]string{
	1: "up", 2: "down", 3: "testing", 4: "unknown", 5: "dormant", 6: "notPresent", 7: "lowerLayerDown",
}

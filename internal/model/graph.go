// Package model holds the wire types shared by the engine and the UI.
// Layout coordinates are deliberately absent: the frontend owns positioning.
package model

// Role is a passive, best-effort guess about what a node does.
type Role string

// Roles, in no particular order.
const (
	RoleGateway   Role = "gateway"
	RoleDNS       Role = "dns"
	RoleMDNS      Role = "mdns_chatter"
	RoleLAN       Role = "lan_host"
	RoleWAN       Role = "wan_peer"
	RoleMulticast Role = "multicast_group"
	RoleUnknown   Role = "unknown"
)

// Zone IDs that are not CIDRs.
const (
	ZoneWAN       = "wan"
	ZoneMulticast = "multicast"
	ZoneL2        = "l2"
)

// Counters are totals plus smoothed rates.
type Counters struct {
	Packets uint64  `json:"packets"`
	Bytes   uint64  `json:"bytes"`
	PPS     float64 `json:"pps"`
	BPS     float64 `json:"bps"` // bytes per second
}

// HostNode is one observed endpoint.
type HostNode struct {
	ID       string   `json:"id"`
	MACs     []string `json:"macs,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	Hostname string   `json:"hostname,omitempty"`
	Names    []string `json:"names,omitempty"` // every name seen for its addresses
	Vendor   string   `json:"vendor,omitempty"`
	SubnetID string   `json:"subnet_id"`
	Role     Role     `json:"role_hint"`
	Services []string `json:"services,omitempty"`
	Counters
	Idle float64 `json:"idle"` // seconds since last seen, capture time

	NewDevice bool   `json:"new_device,omitempty"` // appeared after learning
	Label     string `json:"label,omitempty"`      // the user's own name for it

	// Set for external hosts when an ownership database is loaded.
	ASN     uint32 `json:"asn,omitempty"`
	Org     string `json:"org,omitempty"`
	Country string `json:"country,omitempty"`
}

// SubnetCluster is a network zone.
type SubnetCluster struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // lan, wan, multicast, l2
	Members int    `json:"members"`
	Counters
}

// FlowEdge is a conversation between two nodes for one protocol and service.
// Forward means SrcNode (usually the client) to DstNode.
type FlowEdge struct {
	ID       string `json:"id"`
	SrcNode  string `json:"src_node"`
	DstNode  string `json:"dst_node"`
	Protocol string `json:"protocol"`
	Port     uint16 `json:"dst_port"`
	Service  string `json:"service,omitempty"`
	Category string `json:"category"`
	Counters
	FwdBytes uint64  `json:"fwd_bytes"`
	RevBytes uint64  `json:"rev_bytes"`
	Idle     float64 `json:"idle"`
}

// BurstEvent asks the UI to animate traffic along an edge.
type BurstEvent struct {
	EdgeID    string  `json:"edge_id"`
	Direction string  `json:"direction"` // forward or reverse
	Intensity float64 `json:"intensity"` // 0..1
	Category  string  `json:"category"`
}

// Totals summarise the whole capture.
type Totals struct {
	Counters
	Hosts   int    `json:"hosts"`
	Flows   int    `json:"flows"`
	Dropped uint64 `json:"dropped"` // events or entries discarded under load
}

// Alert reports a device not seen before on the local network.
type Alert struct {
	ID     int     `json:"id"`
	Time   float64 `json:"time"`
	HostID string  `json:"host_id"`
	MAC    string  `json:"mac"`
	Random bool    `json:"random"`         // locally administered, often a privacy address
	Away   float64 `json:"away,omitempty"` // seconds absent, for a known device that is back

	Watched bool `json:"watched,omitempty"` // one the user asked about has shown up

	// For a new device: the address of an earlier device it may be, because it
	// has the same hostname and that one has gone quiet. The user decides.
	Same string `json:"same,omitempty"`

	// For an alert from one of the extra rules: which ("newbusy", "usage" or
	// "night"), and a sentence of numbers saying why.
	Rule   string `json:"rule,omitempty"`
	Detail string `json:"detail,omitempty"`

	// For an alert that a program has started using the network for the first time.
	Program string `json:"program,omitempty"`
}

// Device is an entry in the list of known local stations.
type Device struct {
	MAC    string  `json:"mac"`
	HostID string  `json:"host_id,omitempty"` // set while the node exists
	Name   string  `json:"name,omitempty"`
	Label  string  `json:"label,omitempty"`
	First  float64 `json:"first,omitempty"` // when first seen, if recorded
	New    bool    `json:"new,omitempty"`
	Here   bool    `json:"here,omitempty"` // heard recently
	Last   float64 `json:"last,omitempty"` // when last heard, if recorded

	Watched bool `json:"watched,omitempty"`

	Random bool   `json:"random,omitempty"` // a private (locally administered) address
	Same   string `json:"same,omitempty"`   // an earlier device it may be; see Alert.Same
}

// Program is something running on this computer that is talking to the
// network, with what it has sent and received since Wirewake started.
type Program struct {
	Name  string   `json:"name"`
	Up    uint64   `json:"up"`
	Down  uint64   `json:"down"`
	BPS   float64  `json:"bps"`
	Idle  float64  `json:"idle"`
	Peers []string `json:"peers,omitempty"` // IDs of the hosts it talks to
}

// Snapshot is the complete visible state at one instant.
type Snapshot struct {
	Type    string          `json:"type"` // always "snapshot"
	Epoch   int             `json:"epoch"`
	Time    float64         `json:"time"` // capture time, unix seconds
	Hosts   []HostNode      `json:"hosts"`
	Subnets []SubnetCluster `json:"subnets"`
	Flows   []FlowEdge      `json:"flows"`
	Bursts  []BurstEvent    `json:"bursts"`
	Totals  Totals          `json:"totals"`

	Alerts   []Alert `json:"alerts"`
	Learning float64 `json:"learning"` // seconds left before alerts start

	// Programs is set only where Wirewake can see which program owns each
	// connection of this computer: live capture on Linux.
	Programs []Program `json:"programs,omitempty"`

	Devices     []Device `json:"devices"` // may be capped; see DeviceCount
	DeviceCount int      `json:"device_count"`
}

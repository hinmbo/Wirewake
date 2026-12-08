package engine

import (
	"strconv"

	"wirewake/internal/dissect"
)

var services = map[uint16]string{
	22: "ssh", 23: "telnet", 25: "smtp", 53: "dns", 67: "dhcp", 68: "dhcp", 80: "http",
	110: "pop3", 123: "ntp", 137: "netbios", 138: "netbios", 139: "netbios", 143: "imap",
	161: "snmp", 389: "ldap", 443: "https", 445: "smb", 514: "syslog", 548: "afp",
	587: "submission", 631: "ipp", 853: "dns-over-tls", 993: "imaps", 995: "pop3s",
	1883: "mqtt", 1900: "ssdp", 3306: "mysql", 3389: "rdp", 3478: "stun", 5222: "xmpp",
	5353: "mdns", 5355: "llmnr", 5432: "postgres", 5900: "vnc", 6379: "redis",
	8080: "http-alt", 8443: "https-alt", 9100: "printer", 51820: "wireguard",
}

func knownService(p uint16) string { return services[p] }

func serviceLabel(proto string, port uint16) string {
	if s := services[port]; s != "" {
		if proto == dissect.ProtoUDP && port == 443 {
			return "quic"
		}
		return s
	}
	return proto + "/" + strconv.Itoa(int(port))
}

// category is the coarse protocol family the UI colours by.
func category(proto string, port uint16) string {
	switch proto {
	case dissect.ProtoARP:
		return "arp"
	case dissect.ProtoICMP:
		return "icmp"
	case dissect.ProtoLLDP, dissect.ProtoCDP:
		return "discovery"
	case dissect.ProtoTCP, dissect.ProtoUDP:
		switch port {
		case 53, 853:
			return "dns"
		case 443, 8443:
			if proto == dissect.ProtoUDP {
				return "quic"
			}
			return "tls"
		case 80, 8080:
			return "http"
		case 67, 68, 137, 138, 1900, 5353, 5355:
			return "discovery"
		}
		return proto
	}
	return "other"
}

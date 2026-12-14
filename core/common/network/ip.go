package network

import (
	"fmt"
	"net"
	"net/netip"
)

func IsValidSubnet(subnet string) error {
	_, _, err := net.ParseCIDR(subnet)
	if err != nil {
		return fmt.Errorf("failed to parse subnet: %w", err)
	}

	return nil
}

func IsIPInSubnet(ip, subnet string) (bool, error) {
	_, ipNet, err := net.ParseCIDR(subnet)
	if err != nil {
		return false, fmt.Errorf("failed to parse subnet: %w", err)
	}

	return ipNet.Contains(net.ParseIP(ip)), nil
}

func IsValidSubnets(subnets []string) error {
	for _, subnet := range subnets {
		if err := IsValidSubnet(subnet); err != nil {
			return err
		}
	}

	return nil
}

func IsIPInSubnets(ip string, subnets []string) (bool, error) {
	for _, subnet := range subnets {
		if ok, err := IsIPInSubnet(ip, subnet); err != nil {
			return false, err
		} else if ok {
			return true, nil
		}
	}

	return false, nil
}

// IPList is a parsed list of IP addresses and CIDR ranges.
type IPList struct {
	addresses map[netip.Addr]struct{}
	ranges    []netip.Prefix
}

// IsIPListEntry tells whether the entry is an IP address or a CIDR range, the
// two forms an IP list takes.
func IsIPListEntry(entry string) bool {
	if _, err := netip.ParseAddr(entry); err == nil {
		return true
	}

	_, err := netip.ParsePrefix(entry)

	return err == nil
}

// ParseIPList parses the entries. One that is neither an IP address nor a
// CIDR range is left out.
func ParseIPList(entries []string) *IPList {
	list := &IPList{}

	for _, entry := range entries {
		if addr, err := netip.ParseAddr(entry); err == nil {
			if list.addresses == nil {
				list.addresses = make(map[netip.Addr]struct{})
			}

			list.addresses[addr.Unmap()] = struct{}{}

			continue
		}

		if prefix, err := netip.ParsePrefix(entry); err == nil {
			list.ranges = append(list.ranges, prefix)
		}
	}

	return list
}

// Contains reports whether the list has the IP. It parses the IP and looks
// it up, nothing else: it runs on every request.
func (l *IPList) Contains(ip string) bool {
	if l == nil || (len(l.addresses) == 0 && len(l.ranges) == 0) {
		return false
	}

	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}

	// An IPv4 address may arrive in its IPv6 form.
	addr = addr.Unmap()

	if _, ok := l.addresses[addr]; ok {
		return true
	}

	for _, prefix := range l.ranges {
		if prefix.Contains(addr) {
			return true
		}
	}

	return false
}

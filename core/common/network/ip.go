package network

import (
	"fmt"
	"net"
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

// IsWhitelistEntry tells whether the entry is an IP address or a CIDR range,
// the two forms a whitelist takes.
func IsWhitelistEntry(entry string) bool {
	if net.ParseIP(entry) != nil {
		return true
	}

	_, _, err := net.ParseCIDR(entry)

	return err == nil
}

// IsIPInWhitelist reports whether the IP is one of the whitelist entries. An
// entry that is neither an IP address nor a CIDR range matches nothing.
func IsIPInWhitelist(ip string, whitelist []string) bool {
	addr := net.ParseIP(ip)
	if addr == nil {
		return false
	}

	for _, entry := range whitelist {
		if entryAddr := net.ParseIP(entry); entryAddr != nil {
			if entryAddr.Equal(addr) {
				return true
			}

			continue
		}

		if _, ipNet, err := net.ParseCIDR(entry); err == nil && ipNet.Contains(addr) {
			return true
		}
	}

	return false
}

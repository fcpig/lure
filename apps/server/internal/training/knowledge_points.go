package training

import "strings"

// These IDs mirror the leaf nodes in the student subject map. Keeping the
// allowlist server-side prevents arbitrary labels from becoming diagnostic
// data while leaving teachers free to select several relevant foundations.
var knowledgePointIDs = map[string]struct{}{
	"web-http-session": {}, "web-html": {}, "web-javascript": {}, "web-php": {}, "web-java": {}, "web-python": {}, "web-sqli": {}, "web-xss": {}, "web-upload": {}, "web-authz": {},
	"network-tcp-ip": {}, "network-dns": {}, "network-routing-nat": {}, "network-http": {}, "network-tls": {}, "network-services": {}, "network-wireshark": {}, "network-tcp-troubleshooting": {}, "network-protocol": {},
	"system-linux-shell": {}, "system-linux-privilege": {}, "system-linux-logs": {}, "system-windows-acl": {}, "system-windows-domain": {}, "system-windows-logs": {}, "foundation-crypto": {}, "foundation-password-audit": {}, "foundation-steganography": {},
}

func normalizeKnowledgePointIDs(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if _, ok := knowledgePointIDs[value]; !ok {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

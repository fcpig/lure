package database

import (
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestLayeredTextAttachmentMatchesTeachingRoute(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/challenge-assets/catalog/v1/019/message.txt")
	if err != nil {
		t.Fatal(err)
	}
	const marker = "status=delivered payload="
	line := ""
	for _, candidate := range strings.Split(string(raw), "\n") {
		if strings.Contains(candidate, marker) {
			line = candidate
			break
		}
	}
	if line == "" {
		t.Fatal("delivered payload not found")
	}
	payload := line[strings.Index(line, marker)+len(marker):]

	decodedHex, err := hex.DecodeString(payload)
	if err != nil {
		t.Fatalf("hex layer: %v", err)
	}
	decodedBase64, err := base64.StdEncoding.DecodeString(string(decodedHex))
	if err != nil {
		t.Fatalf("base64 layer: %v", err)
	}
	rot13 := func(value string) string {
		var out strings.Builder
		for _, r := range value {
			switch {
			case r >= 'a' && r <= 'z':
				out.WriteRune('a' + (r-'a'+13)%26)
			case r >= 'A' && r <= 'Z':
				out.WriteRune('A' + (r-'A'+13)%26)
			default:
				out.WriteRune(r)
			}
		}
		return out.String()
	}
	decodedURL, err := url.QueryUnescape(rot13(string(decodedBase64)))
	if err != nil {
		t.Fatalf("URL layer: %v", err)
	}
	if decodedURL != "flag{catalog-v2-019-layered-clue}" {
		t.Fatalf("decoded payload = %q", decodedURL)
	}
}

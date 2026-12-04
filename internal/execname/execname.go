package execname

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
)

// Step Functions execution name limit.
const MaxIDLen = 80

var valid = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func FromID(id string) (string, error) {
	if id == "" || len(id) > MaxIDLen || !valid.MatchString(id) {
		return "", fmt.Errorf("id %q must match [A-Za-z0-9_-]{1,%d}", id, MaxIDLen)
	}
	return id, nil
}

func FromContent(prefix string, content []byte) string {
	sum := sha256.Sum256(content)
	return prefix + "-" + hex.EncodeToString(sum[:])[:32]
}

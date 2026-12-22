package mangadex

import (
	"crypto/sha256"
	"fmt"
)

func sha256Sum(v string) string {
	sum := sha256.Sum256([]byte(v))
	return fmt.Sprintf("%x", sum)
}

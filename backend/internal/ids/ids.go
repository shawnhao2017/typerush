package ids

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

func New(prefix string) (string, error) {
	random := make([]byte, 18)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(random), nil
}

func MustNew(prefix string) string {
	value, err := New(prefix)
	if err != nil {
		panic(err)
	}
	return value
}

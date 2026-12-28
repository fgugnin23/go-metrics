package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

const (
	Header  = "HashSHA256"
	HexSize = 2 * sha256.Size
)

func sum(body []byte, key string) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return mac.Sum(nil)
}

func Sign(body []byte, key string) string {
	return hex.EncodeToString(sum(body, key))
}

func Verify(body []byte, key, value string) bool {
	digest, err := hex.DecodeString(value)
	return err == nil && hmac.Equal(digest, sum(body, key))
}

package signature

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHMACSHA256(t *testing.T) {
	const key = "Jefe"
	const digest = "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"
	body := []byte("what do ya want for nothing?")
	assert.Equal(t, digest, Sign(body, key))
	assert.True(t, Verify(body, key, digest))
	assert.False(t, Verify(body, key, digest[:32]))
}

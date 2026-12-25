package middleware

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The cases mirror client/src/lib/utils/safe-next.test.ts.
func TestIsSafeNext(t *testing.T) {
	for _, value := range []string{
		"/",
		"/cards",
		"/oauth/authorize?x=1",
		"/oauth/authorize?response_type=code&redirect_uri=https%3A%2F%2Fclient.example%2Fcb&state=a%20b",
		"/%2F%2Fevil.com",
	} {
		assert.True(t, IsSafeNext(value), "%q", value)
	}

	for _, value := range []string{
		"",
		"cards",
		" /cards",
		"//evil.com",
		`/\evil.com`,
		`/cards\..\x`,
		"https://evil.com",
		"javascript:alert(1)",
		"/\t/evil.com",
		"/\n/evil.com",
		"/cards\r\nSet-Cookie: x",
		"/cards\x00",
		"/cards\x7f",
		"/cards\u0085",
	} {
		assert.False(t, IsSafeNext(value), "%q", value)
	}
}

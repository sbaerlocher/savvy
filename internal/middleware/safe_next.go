package middleware

import (
	"strings"
	"unicode"
)

// IsSafeNext reports whether next is a relative path that is safe to redirect
// to after login: exactly one leading slash, no backslash and no control
// characters. Browsers read "//host" and "/\host" as another site, and drop
// tabs and newlines before parsing. Mirrors safeNext in
// client/src/lib/utils/safe-next.ts.
func IsSafeNext(next string) bool {
	return strings.HasPrefix(next, "/") &&
		!strings.HasPrefix(next, "//") &&
		!strings.ContainsRune(next, '\\') &&
		strings.IndexFunc(next, unicode.IsControl) < 0
}

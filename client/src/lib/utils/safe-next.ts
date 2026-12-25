/**
 * Return `raw` if it is a relative path that is safe to redirect to after
 * login, otherwise null. Mirrors IsSafeNext in internal/middleware/safe_next.go.
 */
export function safeNext(raw: string | null | undefined): string | null {
	// Exactly one leading slash; no backslash (browsers read it as a slash) and
	// no control characters (browsers drop tabs and newlines before parsing).
	if (
		!raw?.startsWith('/') ||
		raw.startsWith('//') ||
		/[\\\p{Cc}]/u.test(raw)
	) {
		return null;
	}
	const base = 'https://x.invalid';
	return new URL(raw, base).origin === base ? raw : null;
}

/** Append a safe `next` to a URL without query string. */
export function withNext(url: string, raw: string | null | undefined): string {
	const next = safeNext(raw);
	return next ? `${url}?next=${encodeURIComponent(next)}` : url;
}

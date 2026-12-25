/**
 * Formats the date-only part of an ISO string for display.
 *
 * Strips any time component (`split('T')[0]`) before constructing the Date so
 * the local timezone can't shift the calendar day, then delegates to
 * `toLocaleDateString`. The `locale` is passed through verbatim — callers decide
 * whether they hand in a raw i18n code (`'de'`/`'en'`/`'fr'`, with their own
 * fallback) or a mapped BCP-47 tag (`'de-CH'`). This helper never remaps it.
 */
export function formatDisplayDate(iso: string, locale: string): string {
	return new Date(iso.split('T')[0]).toLocaleDateString(locale);
}

/**
 * Today as a `YYYY-MM-DD` string for `<input type="date">` values/max.
 *
 * Built from the local date parts: `toISOString()` is UTC and yields
 * yesterday shortly after local midnight east of UTC.
 */
export function todayInputValue(): string {
	const now = new Date();
	const month = String(now.getMonth() + 1).padStart(2, '0');
	const day = String(now.getDate()).padStart(2, '0');
	return `${now.getFullYear()}-${month}-${day}`;
}

/** "3 h ago" style, as the session list shows it. `tr` is the translator. */
export function formatRelativeTime(
	iso: string,
	tr: (key: string, params?: Record<string, number>) => string
): string {
	const diffMs = Date.now() - new Date(iso).getTime();
	const diffMinutes = Math.floor(diffMs / 60000);
	const diffHours = Math.floor(diffMs / 3600000);
	const diffDays = Math.floor(diffMs / 86400000);

	if (diffMinutes < 1) return tr('notifications.timeAgo.justNow');
	if (diffMinutes < 60)
		return tr('notifications.timeAgo.minutesAgo', { count: diffMinutes });
	if (diffHours < 24)
		return tr('notifications.timeAgo.hoursAgo', { count: diffHours });
	return tr('notifications.timeAgo.daysAgo', { count: diffDays });
}

import { describe, expect, it } from 'vitest';
import { safeNext, withNext } from './safe-next';

describe('safeNext', () => {
	it.each([
		'/',
		'/cards',
		'/oauth/authorize?x=1',
		'/oauth/authorize?response_type=code&redirect_uri=https%3A%2F%2Fclient.example%2Fcb&state=a%20b',
		// Encoded slashes stay part of the path: still same-origin.
		'/%2F%2Fevil.com'
	])('accepts %s', (value) => {
		expect(safeNext(value)).toBe(value);
		expect(new URL(value, 'https://x.invalid').origin).toBe(
			'https://x.invalid'
		);
	});

	it.each([
		null,
		undefined,
		'',
		'cards',
		' /cards',
		'//evil.com',
		'/\\evil.com',
		'/cards\\..\\x',
		'https://evil.com',
		'javascript:alert(1)',
		'/\t/evil.com',
		'/\n/evil.com',
		'/cards\r\nSet-Cookie: x',
		'/cards\u0000',
		'/cards\u007f',
		'/cards\u0085'
	])('rejects %j', (value) => {
		expect(safeNext(value)).toBeNull();
	});
});

describe('withNext', () => {
	it('appends a safe next, encoded', () => {
		expect(withNext('/login/2fa', '/oauth/authorize?a=1&b=2')).toBe(
			'/login/2fa?next=%2Foauth%2Fauthorize%3Fa%3D1%26b%3D2'
		);
	});

	it('drops an unsafe or missing next', () => {
		expect(withNext('/auth/oauth/login', '//evil.com')).toBe(
			'/auth/oauth/login'
		);
		expect(withNext('/auth/oauth/login', null)).toBe('/auth/oauth/login');
	});
});

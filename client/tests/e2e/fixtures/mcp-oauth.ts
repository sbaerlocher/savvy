import { createHash, randomBytes } from 'node:crypto';
import { expect, type APIRequestContext, type Page } from '@playwright/test';

// Nothing listens here; the navigation is answered by page.route. Not a port on
// the browsers' blocklist (such as 9), which fails before the route is asked.
export const REDIRECT_URI = 'http://127.0.0.1:8765/cb';

/** Register a client and build an authorization request for it. */
export async function authorizeRequest(
	request: APIRequestContext,
	clientName = 'E2E MCP Client'
) {
	const response = await request.post('/oauth/register', {
		data: { client_name: clientName, redirect_uris: [REDIRECT_URI] }
	});
	expect(response.status()).toBe(201);
	const { client_id: clientId } = await response.json();

	const verifier = randomBytes(32).toString('base64url');
	const params = new URLSearchParams({
		response_type: 'code',
		client_id: clientId,
		redirect_uri: REDIRECT_URI,
		scope: 'cards:write vouchers:write gift_cards:write shares:write',
		state: 'e2e-state',
		code_challenge: createHash('sha256').update(verifier).digest('base64url'),
		code_challenge_method: 'S256'
	});
	return {
		path: `/oauth/authorize?${params}`,
		clientId: clientId as string,
		verifier
	};
}

/** Click a consent button and return the URL the client is redirected to. */
export async function decide(page: Page, button: RegExp): Promise<URL> {
	await page.route('http://127.0.0.1:8765/**', (route) =>
		route.fulfill({ contentType: 'text/plain', body: 'ok' })
	);
	await page.getByRole('button', { name: button }).click();
	await page.waitForURL(/^http:\/\/127\.0\.0\.1:8765\/cb/);
	return new URL(page.url());
}

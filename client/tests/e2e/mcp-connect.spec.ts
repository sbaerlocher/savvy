import { createHash, randomBytes } from 'node:crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { expect, test, TEST_USERS } from './fixtures/test-fixtures';

// Nothing listens here; the navigation is answered by page.route. Not a port on
// the browsers' blocklist (such as 9), which fails before the route is asked.
const REDIRECT_URI = 'http://127.0.0.1:8765/cb';

/** Register a client and build an authorization request for it. */
async function authorizePath(request: APIRequestContext): Promise<string> {
	const response = await request.post('/oauth/register', {
		data: { client_name: 'E2E MCP Client', redirect_uris: [REDIRECT_URI] }
	});
	expect(response.status()).toBe(201);
	const { client_id } = await response.json();

	const challenge = createHash('sha256')
		.update(randomBytes(32).toString('base64url'))
		.digest('base64url');
	const params = new URLSearchParams({
		response_type: 'code',
		client_id,
		redirect_uri: REDIRECT_URI,
		scope: 'cards:read cards:write',
		state: 'e2e-state',
		code_challenge: challenge,
		code_challenge_method: 'S256'
	});
	return `/oauth/authorize?${params}`;
}

async function approveAndExpectCode(page: Page) {
	await expect(page).toHaveURL(/\/connect\?/);
	await expect(page.getByText('E2E MCP Client')).toBeVisible();
	await expect(page.getByText('127.0.0.1:8765')).toBeVisible();
	await expect(page.locator('input[value="read"]')).toBeChecked();
	await expect(page.locator('input[value="write"]')).not.toBeChecked();

	await page.route('http://127.0.0.1:8765/**', (route) =>
		route.fulfill({ contentType: 'text/plain', body: 'ok' })
	);
	await page
		.getByRole('button', { name: /^(Zulassen|Allow|Autoriser)$/ })
		.click();

	await page.waitForURL(/^http:\/\/127\.0\.0\.1:8765\/cb/);
	const redirected = new URL(page.url());
	expect(redirected.searchParams.get('code')).toBeTruthy();
	expect(redirected.searchParams.get('state')).toBe('e2e-state');
}

test.describe('MCP consent page', () => {
	test.beforeEach(async ({ page, request }) => {
		const config = await (await request.get('/api/v1/config')).json();
		test.skip(!config.features?.mcp, 'MCP is disabled');
		await page.context().clearCookies();
	});

	test('should let a logged-in user approve a client', async ({
		page,
		request,
		loginPage
	}) => {
		await loginPage.login(
			TEST_USERS.regular.email,
			TEST_USERS.regular.password
		);
		await page.goto(await authorizePath(request));

		await approveAndExpectCode(page);
	});

	test('should return to the consent page after login', async ({
		page,
		request,
		loginPage
	}) => {
		await page.goto(await authorizePath(request));
		await expect(page).toHaveURL(/\/login\?next=/);

		// Not loginPage.login(): it opens /login again and drops `next`.
		await loginPage.emailInput.fill(TEST_USERS.regular.email);
		await loginPage.passwordInput.fill(TEST_USERS.regular.password);
		await loginPage.submitButton.click();

		await approveAndExpectCode(page);
	});
});

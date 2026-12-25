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

/** Click a consent button and return the URL the client is redirected to. */
async function decide(page: Page, button: RegExp): Promise<URL> {
	await page.route('http://127.0.0.1:8765/**', (route) =>
		route.fulfill({ contentType: 'text/plain', body: 'ok' })
	);
	await page.getByRole('button', { name: button }).click();
	await page.waitForURL(/^http:\/\/127\.0\.0\.1:8765\/cb/);
	return new URL(page.url());
}

async function approveAndExpectCode(page: Page) {
	await expect(page).toHaveURL(/\/connect\?/);
	await expect(page.getByText('E2E MCP Client')).toBeVisible();
	await expect(page.getByText('127.0.0.1:8765')).toBeVisible();
	await expect(page.locator('input[value="read"]')).toBeChecked();
	await expect(page.locator('input[value="write"]')).not.toBeChecked();

	const redirected = await decide(page, /^(Zulassen|Allow|Autoriser)$/);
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

	test('should send access_denied when the user denies', async ({
		page,
		request,
		loginPage
	}) => {
		await loginPage.login(
			TEST_USERS.regular.email,
			TEST_USERS.regular.password
		);
		await page.goto(await authorizePath(request));
		await expect(page).toHaveURL(/\/connect\?/);

		const redirected = await decide(page, /^(Ablehnen|Deny|Refuser)$/);
		expect(redirected.searchParams.get('error')).toBe('access_denied');
		expect(redirected.searchParams.get('state')).toBe('e2e-state');
		expect(redirected.searchParams.get('code')).toBeNull();
	});

	test('should reject a request with a repeated parameter', async ({
		page,
		request,
		loginPage
	}) => {
		await loginPage.login(
			TEST_USERS.regular.email,
			TEST_USERS.regular.password
		);
		const path = await authorizePath(request);
		await page.goto(`${path.replace('/oauth/authorize', '/connect')}&client_id=x`);

		await expect(
			page.getByText(/ungültig|is invalid|est invalide/)
		).toBeVisible();
		await expect(
			page.getByRole('button', {
				name: /^(Zulassen|Allow|Autoriser|Ablehnen|Deny|Refuser)$/
			})
		).toHaveCount(0);
	});
});

import type { Page } from '@playwright/test';
import { authorizeRequest, decide } from './fixtures/mcp-oauth';
import { expect, test, TEST_USERS } from './fixtures/test-fixtures';

async function approveAndExpectCode(page: Page) {
	await expect(page).toHaveURL(/\/connect\?/);
	await expect(page.getByText('E2E MCP Client')).toBeVisible();
	await expect(page.getByText('127.0.0.1:8765')).toBeVisible();
	await expect(
		page.getByText(
			/Kundenkarten, Gutscheine, Geschenkkarten, Teilen|Cards, Vouchers, Gift Cards, Sharing|Cartes, Bons, Cartes-cadeaux, Partage/
		)
	).toBeVisible();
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
		await page.goto((await authorizeRequest(request)).path);

		await approveAndExpectCode(page);
	});

	test('should return to the consent page after login', async ({
		page,
		request,
		loginPage
	}) => {
		await page.goto((await authorizeRequest(request)).path);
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
		await page.goto((await authorizeRequest(request)).path);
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
		const { path } = await authorizeRequest(request);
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

import { describe, it, expect, vi, afterEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';

const { authorizeInfo, decide, page } = vi.hoisted(() => ({
	authorizeInfo: vi.fn(),
	decide: vi.fn(),
	page: { url: new URL('https://savvy.test/connect') }
}));

vi.mock('#lib/api/oauth.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/api/oauth.js')>()),
	oauthApi: { authorizeInfo, decide }
}));
vi.mock('$app/state', () => ({ page }));

import Page from './+page.svelte';
import { ApiError } from '#lib/api/client.js';

const loginRequired = () =>
	new ApiError(401, 'login_required', 'Sign in again to grant access');

function stubLocation() {
	const assign = vi.fn();
	const reload = vi.fn();
	vi.stubGlobal('location', { ...window.location, assign, reload });
	return { assign, reload };
}

afterEach(() => {
	vi.unstubAllGlobals();
	vi.clearAllMocks();
});

describe('consent page', () => {
	it('shows the invalid state and no buttons for a repeated parameter', async () => {
		page.url = new URL('https://savvy.test/connect?client_id=a&client_id=b');
		render(Page);

		expect(await screen.findByText(/ist ungültig/)).toBeTruthy();
		expect(screen.queryByRole('button')).toBeNull();
		expect(authorizeInfo).not.toHaveBeenCalled();
	});

	it('names every resource the client asks for', async () => {
		page.url = new URL('https://savvy.test/connect?client_id=a');
		authorizeInfo.mockResolvedValue({
			client_name: 'Hermes',
			redirect_uri_host: '127.0.0.1:1',
			scopes: ['cards:read', 'vouchers:read', 'gift_cards:read'],
			access: ['read'],
			account_id: 'a',
			account_email: 'a@example.com'
		});
		render(Page);

		expect(
			await screen.findByText(
				'Umfang: Kundenkarten, Gutscheine, Geschenkkarten'
			)
		).toBeTruthy();
	});

	it('restarts at the authorization endpoint when a fresh login is required', async () => {
		const { assign } = stubLocation();
		page.url = new URL('https://savvy.test/connect?client_id=a&state=x');
		authorizeInfo.mockRejectedValue(loginRequired());
		render(Page);

		await vi.waitFor(() =>
			expect(assign).toHaveBeenCalledWith(
				'/oauth/authorize?client_id=a&state=x'
			)
		);
		expect(screen.queryByText(/ist ungültig/)).toBeNull();
	});

	it('restarts instead of reloading when the decision requires a fresh login', async () => {
		const { assign, reload } = stubLocation();
		page.url = new URL('https://savvy.test/connect?client_id=a');
		authorizeInfo.mockResolvedValue({
			client_name: 'Hermes',
			redirect_uri_host: '127.0.0.1:1',
			scopes: ['cards:read'],
			access: ['read'],
			account_id: 'a',
			account_email: 'a@example.com'
		});
		decide.mockRejectedValue(loginRequired());
		render(Page);

		const buttons = await screen.findAllByRole('button');
		await fireEvent.click(buttons[0]);

		await vi.waitFor(() =>
			expect(assign).toHaveBeenCalledWith('/oauth/authorize?client_id=a')
		);
		expect(reload).not.toHaveBeenCalled();
	});
});

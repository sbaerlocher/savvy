import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';

const { authorizeInfo, page } = vi.hoisted(() => ({
	authorizeInfo: vi.fn(),
	page: { url: new URL('https://savvy.test/connect') }
}));

vi.mock('#lib/api/oauth.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/api/oauth.js')>()),
	oauthApi: { authorizeInfo }
}));
vi.mock('$app/state', () => ({ page }));

import Page from './+page.svelte';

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
});

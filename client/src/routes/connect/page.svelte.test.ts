import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';

const { authorizeInfo } = vi.hoisted(() => ({ authorizeInfo: vi.fn() }));

vi.mock('#lib/api/oauth.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/api/oauth.js')>()),
	oauthApi: { authorizeInfo }
}));
vi.mock('$app/state', () => ({
	page: { url: new URL('https://savvy.test/connect?client_id=a&client_id=b') }
}));

import Page from './+page.svelte';

describe('consent page', () => {
	it('shows the invalid state and no buttons for a repeated parameter', async () => {
		render(Page);

		expect(await screen.findByText(/ist ungültig/)).toBeTruthy();
		expect(screen.queryByRole('button')).toBeNull();
		expect(authorizeInfo).not.toHaveBeenCalled();
	});
});

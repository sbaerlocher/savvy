import { describe, it, expect, vi, beforeEach } from 'vitest';

vi.mock('#lib/stores/auth.js', () => ({
	authStore: { logout: vi.fn() }
}));

import { authStore } from '#lib/stores/auth.js';
import { logoutToConfirmation } from './logout';

describe('logoutToConfirmation', () => {
	beforeEach(() => {
		vi.mocked(authStore.logout).mockReset();
		window.location.href = 'http://localhost/profile';
	});

	it('lands on the logged-out page after signing out', async () => {
		vi.mocked(authStore.logout).mockResolvedValue(undefined);
		await logoutToConfirmation();
		expect(new URL(window.location.href).pathname).toBe('/logged-out');
	});

	it('stays put when the logout fails', async () => {
		vi.mocked(authStore.logout).mockRejectedValue(new Error('offline'));
		await logoutToConfirmation();
		expect(new URL(window.location.href).pathname).toBe('/profile');
	});
});

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/svelte';
import { writable } from 'svelte/store';

const { listGrants, revokeGrant, toastError, revoked } = vi.hoisted(() => ({
	listGrants: vi.fn(),
	revokeGrant: vi.fn(),
	toastError: vi.fn(),
	revoked: { store: null as unknown as import('svelte/store').Writable<number> }
}));

vi.mock('#lib/api/oauth.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/api/oauth.js')>()),
	oauthApi: { listGrants, revokeGrant },
	get oauthGrantsRevoked() {
		return revoked.store;
	}
}));
vi.mock('#lib/stores/toast.js', () => ({
	toastStore: { success: vi.fn(), error: toastError }
}));

import { ApiError } from '#lib/api/client.js';
import ConnectedClients from './ConnectedClients.svelte';

const GRANT = {
	id: 'g1',
	client_name: 'Hermes',
	access: 'read',
	scopes: ['cards:read', 'gift_cards:read'],
	created_at: new Date(Date.now() - 2 * 86_400_000).toISOString(),
	last_used_at: null
};

const disconnect = async () =>
	fireEvent.click(await screen.findByRole('button', { name: /Trennen/ }));

describe('ConnectedClients', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		revoked.store = writable(0);
		listGrants.mockResolvedValue({ grants: [GRANT] });
	});

	it('reloads after the grants were revoked by a password change', async () => {
		render(ConnectedClients);
		expect(await screen.findByText('Hermes')).toBeTruthy();

		listGrants.mockResolvedValue({ grants: [] });
		revoked.store.update((n) => n + 1);

		await vi.waitFor(() => expect(screen.queryByText('Hermes')).toBeNull());
		expect(listGrants).toHaveBeenCalledTimes(2);
	});

	it('ignores a stale response that arrives after the reload', async () => {
		let resolveFirst!: (value: { grants: (typeof GRANT)[] }) => void;
		listGrants.mockReturnValueOnce(
			new Promise((resolve) => (resolveFirst = resolve))
		);
		render(ConnectedClients);

		listGrants.mockResolvedValue({ grants: [] });
		revoked.store.update((n) => n + 1);
		expect(
			await screen.findByText(`${window.location.origin}/mcp`, {
				exact: false
			})
		).toBeTruthy();

		resolveFirst({ grants: [GRANT] });
		await new Promise((resolve) => setTimeout(resolve, 0));

		expect(screen.queryByText('Hermes')).toBeNull();
		expect(listGrants).toHaveBeenCalledTimes(2);
	});

	it('shows name, access, connection date and never used', async () => {
		render(ConnectedClients);

		expect(await screen.findByText('Hermes')).toBeTruthy();
		expect(screen.getByText('Nur lesen')).toBeTruthy();
		expect(screen.getByText('Kundenkarten, Geschenkkarten')).toBeTruthy();
		expect(screen.getByText(/Verbunden: vor 2 Tag/)).toBeTruthy();
		expect(screen.getByText(/Zuletzt verwendet: noch nie/)).toBeTruthy();
	});

	it('labels write access', async () => {
		listGrants.mockResolvedValue({
			grants: [{ ...GRANT, access: 'write' }]
		});
		render(ConnectedClients);

		expect(await screen.findByText('Lesen und bearbeiten')).toBeTruthy();
	});

	it('marks resources that stay read-only in a write grant', async () => {
		listGrants.mockResolvedValue({
			grants: [
				{
					...GRANT,
					access: 'write',
					scopes: ['cards:read', 'vouchers:read', 'vouchers:write']
				}
			]
		});
		render(ConnectedClients);

		expect(
			await screen.findByText('Kundenkarten (Nur lesen), Gutscheine')
		).toBeTruthy();
	});

	it('shows the empty state with the MCP URL', async () => {
		listGrants.mockResolvedValue({ grants: [] });
		render(ConnectedClients);

		expect(
			await screen.findByText(`${window.location.origin}/mcp`, {
				exact: false
			})
		).toBeTruthy();
	});

	it('shows a load error instead of the empty state', async () => {
		listGrants.mockRejectedValue(new TypeError('offline'));
		render(ConnectedClients);

		expect(await screen.findByRole('alert')).toBeTruthy();
		expect(screen.queryByText(/\/mcp/)).toBeNull();
	});

	it.each([
		['success', () => revokeGrant.mockResolvedValue({ message: 'ok' })],
		[
			'404',
			() =>
				revokeGrant.mockRejectedValue(new ApiError(404, 'not_found', 'gone'))
		]
	])('removes the row on %s', async (_, arrange) => {
		arrange();
		render(ConnectedClients);
		await disconnect();

		await vi.waitFor(() => expect(screen.queryByText('Hermes')).toBeNull());
		expect(revokeGrant).toHaveBeenCalledWith('g1');
		expect(toastError).not.toHaveBeenCalled();
	});

	it('keeps the row and shows a message on other errors', async () => {
		revokeGrant.mockRejectedValue(new ApiError(500, 'server_error', 'boom'));
		render(ConnectedClients);
		await disconnect();

		await vi.waitFor(() => expect(toastError).toHaveBeenCalled());
		expect(screen.getByText('Hermes')).toBeTruthy();
	});
});

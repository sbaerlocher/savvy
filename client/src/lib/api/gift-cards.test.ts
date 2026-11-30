import { describe, it, expect, beforeEach, vi } from 'vitest';
import type { GiftCardDTO, TransactionDTO } from '#lib/types/api.js';

const { apiGet, getAllGiftCards, replaceAllGiftCards } = vi.hoisted(() => ({
	apiGet: vi.fn(),
	getAllGiftCards: vi.fn(),
	replaceAllGiftCards: vi.fn()
}));

vi.mock('./client', () => ({
	api: { get: apiGet }
}));

vi.mock('#lib/stores/offline-db.js', () => ({
	offlineDB: { getAllGiftCards, replaceAllGiftCards }
}));

import { giftCardsApi } from './gift-cards';

function giftCard(overrides: Partial<GiftCardDTO>): GiftCardDTO {
	return {
		id: 'gc-1',
		card_number: '1234',
		initial_balance: 100,
		current_balance: 60,
		currency: 'CHF',
		is_favorite: false,
		shared_with_count: 0,
		created_at: '2026-01-01T00:00:00Z',
		updated_at: '2026-01-01T00:00:00Z',
		...overrides
	};
}

describe('giftCardsApi.list offline cache', () => {
	const transactions = [{ id: 'tx-1' }] as TransactionDTO[];

	beforeEach(() => {
		vi.clearAllMocks();
		Object.defineProperty(navigator, 'onLine', {
			writable: true,
			value: true
		});
		replaceAllGiftCards.mockResolvedValue(undefined);
	});

	it('keeps cached transactions while the balances are unchanged', async () => {
		getAllGiftCards.mockResolvedValue([giftCard({ transactions })]);
		apiGet.mockResolvedValue({ gift_cards: [giftCard({})] });

		await giftCardsApi.list();

		expect(replaceAllGiftCards).toHaveBeenCalledWith([
			giftCard({ transactions })
		]);
	});

	it('drops cached transactions once the balance changed', async () => {
		getAllGiftCards.mockResolvedValue([giftCard({ transactions })]);
		apiGet.mockResolvedValue({
			gift_cards: [giftCard({ current_balance: 40 })]
		});

		await giftCardsApi.list();

		const [stored] = replaceAllGiftCards.mock.calls[0][0] as GiftCardDTO[];
		expect(stored.current_balance).toBe(40);
		expect(stored.transactions).toBeUndefined();
	});

	it('drops cached transactions once the initial balance changed', async () => {
		getAllGiftCards.mockResolvedValue([giftCard({ transactions })]);
		apiGet.mockResolvedValue({
			gift_cards: [giftCard({ initial_balance: 120 })]
		});

		await giftCardsApi.list();

		const [stored] = replaceAllGiftCards.mock.calls[0][0] as GiftCardDTO[];
		expect(stored.transactions).toBeUndefined();
	});
});

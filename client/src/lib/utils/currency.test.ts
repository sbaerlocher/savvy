import { describe, it, expect } from 'vitest';
import { formatBalances, sumBalancesByCurrency } from './currency.js';

describe('sumBalancesByCurrency', () => {
	it('keeps currencies apart instead of adding them up', () => {
		expect(
			sumBalancesByCurrency([
				{ current_balance: 50, currency: 'EUR' },
				{ current_balance: 20, currency: 'USD' },
				{ current_balance: 5.5, currency: 'EUR' }
			])
		).toEqual({ EUR: 55.5, USD: 20 });
	});

	it('leaves out empty balances', () => {
		expect(
			sumBalancesByCurrency([
				{ current_balance: 0, currency: 'CHF' },
				{ currency: 'EUR' }
			])
		).toEqual({});
	});
});

describe('formatBalances', () => {
	it('labels each sum with its own currency code', () => {
		expect(formatBalances({ USD: 20, EUR: 50 })).toBe('EUR 50.00 · USD 20.00');
		expect(formatBalances({ EUR: 49.6 }, 0)).toBe('EUR 50');
	});

	it('renders nothing without balances', () => {
		expect(formatBalances({})).toBe('');
	});
});

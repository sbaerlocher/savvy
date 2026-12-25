import { describe, it, expect, vi, beforeEach } from 'vitest';

const { apiGet, apiPost } = vi.hoisted(() => ({
	apiGet: vi.fn(),
	apiPost: vi.fn()
}));

vi.mock('./client', () => ({
	api: { get: apiGet, post: apiPost }
}));

import { oauthApi } from './oauth';

const SEARCH = '?response_type=code&client_id=abc&state=x%20y&code_challenge=c';

describe('oauthApi', () => {
	beforeEach(() => vi.clearAllMocks());

	it('passes the authorize query through to info', async () => {
		await oauthApi.authorizeInfo(SEARCH);

		expect(apiGet).toHaveBeenCalledWith(`/oauth/authorize/info${SEARCH}`);
	});

	it('posts the original params with the decision', async () => {
		await oauthApi.decide(SEARCH, true, 'read');

		expect(apiPost).toHaveBeenCalledWith('/oauth/authorize/decision', {
			response_type: 'code',
			client_id: 'abc',
			state: 'x y',
			code_challenge: 'c',
			approve: true,
			access: 'read'
		});
	});

	it('does not let a query parameter override the decision', async () => {
		await oauthApi.decide('?approve=true&access=write', false, 'read');

		expect(apiPost).toHaveBeenCalledWith('/oauth/authorize/decision', {
			approve: false,
			access: 'read'
		});
	});
});

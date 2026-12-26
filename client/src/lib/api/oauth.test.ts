import { describe, it, expect, vi, beforeEach } from 'vitest';

const { apiGet, apiPost } = vi.hoisted(() => ({
	apiGet: vi.fn(),
	apiPost: vi.fn()
}));

vi.mock('./client', () => ({
	api: { get: apiGet, post: apiPost }
}));

import { oauthApi, parseAuthorizeQuery, scopeResourceKeys } from './oauth';

const KNOWN = {
	response_type: 'code',
	client_id: 'abc',
	redirect_uri: 'http://127.0.0.1:8765/cb',
	scope: 'cards:read cards:write',
	state: 'x y&z',
	code_challenge: 'c',
	code_challenge_method: 'S256'
};
const SEARCH = `?${new URLSearchParams(KNOWN)}`;

describe('parseAuthorizeQuery', () => {
	it.each(Object.keys(KNOWN))('rejects a repeated %s', (name) => {
		expect(parseAuthorizeQuery(`${SEARCH}&${name}=evil`)).toBeNull();
	});

	it('keeps only the known names, matched exactly', () => {
		const extra = '&Client_ID=evil&Access=write&access=write&approve=true&x=1';

		expect(parseAuthorizeQuery(SEARCH + extra)).toEqual(KNOWN);
	});
});

describe('scopeResourceKeys', () => {
	it('names the resources and sharing', () => {
		expect(
			scopeResourceKeys(['shares:write', 'cards:read', 'cards:write'])
		).toEqual(['nav.cards', 'connect.sharing']);
	});
});

describe('oauthApi', () => {
	beforeEach(() => vi.clearAllMocks());

	it('asks info about the parsed params only', async () => {
		await oauthApi.authorizeInfo(
			parseAuthorizeQuery(`${SEARCH}&Client_ID=evil`)!
		);

		expect(apiGet).toHaveBeenCalledWith(`/oauth/authorize/info${SEARCH}`);
	});

	it('posts exactly the known params plus approve, access and account', async () => {
		await oauthApi.decide(
			parseAuthorizeQuery(
				`${SEARCH}&Access=write&approve=true&account_id=evil`
			)!,
			false,
			'read',
			'account-1'
		);

		expect(apiPost.mock.calls[0]).toStrictEqual([
			'/oauth/authorize/decision',
			{ ...KNOWN, approve: false, access: 'read', account_id: 'account-1' }
		]);
	});
});

import { writable } from 'svelte/store';
import { api } from './client';

/**
 * Bumped when the server revoked the user's grants (password change), so a
 * mounted client list reloads instead of showing them as connected.
 */
export const oauthGrantsRevoked = writable(0);

export type OAuthAccess = 'read' | 'write';

export interface AuthorizeInfo {
	client_name: string;
	redirect_uri_host: string;
	scopes: string[];
	access: OAuthAccess[];
	/** The account the page is shown for; the decision sends it back. */
	account_id: string;
	account_email: string;
}

/** Translation keys of the resources a client can reach with these scopes. */
export function scopeResourceKeys(scopes: string[]): string[] {
	const keys: Record<string, string> = {
		cards: 'nav.cards',
		vouchers: 'nav.vouchers',
		gift_cards: 'nav.giftCards',
		shares: 'connect.sharing'
	};
	const resources = new Set(scopes.map((scope) => scope.split(':')[0]));
	return Object.keys(keys)
		.filter((resource) => resources.has(resource))
		.map((resource) => keys[resource]);
}

const AUTHORIZE_PARAMS = [
	'response_type',
	'client_id',
	'redirect_uri',
	'scope',
	'state',
	'code_challenge',
	'code_challenge_method'
] as const;

export type AuthorizeParams = Partial<
	Record<(typeof AUTHORIZE_PARAMS)[number], string>
>;

/**
 * The authorization request in a query string: only the known parameters, so
 * that what is displayed and what is decided on are the same object. Null if
 * one of them is repeated.
 */
export function parseAuthorizeQuery(search: string): AuthorizeParams | null {
	const query = new URLSearchParams(search);
	const params: AuthorizeParams = {};
	for (const name of AUTHORIZE_PARAMS) {
		if (query.getAll(name).length > 1) return null;
		const value = query.get(name);
		if (value !== null) params[name] = value;
	}
	return params;
}

export interface OAuthGrant {
	id: string;
	client_name: string;
	access: OAuthAccess;
	scopes: string[];
	created_at: string;
	last_used_at: string | null;
}

export const oauthApi = {
	async listGrants(): Promise<{ grants: OAuthGrant[] }> {
		return api.get('/oauth/grants');
	},

	async revokeGrant(id: string): Promise<{ message: string }> {
		return api.delete(`/oauth/grants/${id}`);
	},

	async authorizeInfo(params: AuthorizeParams): Promise<AuthorizeInfo> {
		return api.get(`/oauth/authorize/info?${new URLSearchParams(params)}`);
	},

	async decide(
		params: AuthorizeParams,
		approve: boolean,
		access: OAuthAccess,
		accountId: string
	): Promise<{ redirect_to: string }> {
		return api.post('/oauth/authorize/decision', {
			...params,
			approve,
			access,
			account_id: accountId
		});
	}
};

import { api } from './client';

export type OAuthAccess = 'read' | 'write';

export interface AuthorizeInfo {
	client_name: string;
	redirect_uri_host: string;
	scopes: string[];
	access: OAuthAccess[];
}

/** `search` is the query string of the authorization request, with its `?`. */
export const oauthApi = {
	async authorizeInfo(search: string): Promise<AuthorizeInfo> {
		return api.get(`/oauth/authorize/info${search}`);
	},

	async decide(
		search: string,
		approve: boolean,
		access: OAuthAccess
	): Promise<{ redirect_to: string }> {
		return api.post('/oauth/authorize/decision', {
			...Object.fromEntries(new URLSearchParams(search)),
			approve,
			access
		});
	}
};

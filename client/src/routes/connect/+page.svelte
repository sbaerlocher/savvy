<script lang="ts">
	import PageShell from '#lib/components/layout/PageShell.svelte';
	import LoadingSpinner from '#lib/components/LoadingSpinner.svelte';
	import Button from '#lib/components/ui/Button.svelte';
	import { ApiError } from '#lib/api/client.js';
	import {
		oauthApi,
		parseAuthorizeQuery,
		scopeResourceKeys,
		type AuthorizeInfo,
		type AuthorizeParams,
		type OAuthAccess
	} from '#lib/api/oauth.js';
	import { t } from '#lib/stores/i18n.js';
	import { isOnline } from '#lib/stores/offline.js';
	import { logger } from '#lib/utils/logger.js';
	import { page } from '$app/state';
	import { onMount } from 'svelte';

	const pageLogger = logger.child('ConnectPage');

	let params: AuthorizeParams | null = null;
	let info = $state<AuthorizeInfo | null>(null);
	let isLoading = $state(true);
	let access = $state<OAuthAccess>('read');
	let isSubmitting = $state(false);
	let errorKey = $state('');

	// The OAuth login of an account bound to the identity provider is too old
	// to grant access. Restart at the authorization endpoint, which leads
	// through the provider's login and back here with a fresh session.
	function isLoginRequired(error: unknown): boolean {
		return (
			error instanceof ApiError &&
			error.status === 401 &&
			error.error === 'login_required'
		);
	}

	function restartAuthorization() {
		window.location.assign(`/oauth/authorize${page.url.search}`);
	}

	onMount(async () => {
		try {
			params = parseAuthorizeQuery(page.url.search);
			if (params) info = await oauthApi.authorizeInfo(params);
		} catch (error) {
			if (isLoginRequired(error)) {
				// The spinner stays until the browser has left.
				restartAuthorization();
				return;
			}
			pageLogger.warn('Failed to load authorization request', { error });
		}
		isLoading = false;
	});

	async function decide(approve: boolean) {
		if (!params || !info) return;
		isSubmitting = true;
		errorKey = '';
		try {
			const { redirect_to } = await oauthApi.decide(
				params,
				approve,
				access,
				info.account_id
			);
			// The client's redirect URI, outside the app: no goto(). The buttons
			// stay disabled until the browser has left.
			window.location.assign(redirect_to);
		} catch (error) {
			if (isLoginRequired(error)) {
				restartAuthorization();
				return;
			}
			pageLogger.error('Failed to send authorization decision', { error });
			// Session or CSRF token gone: reload, which leads through the login
			// and back here. Another account signed in meanwhile: reload, so the
			// request is shown again for that account.
			if (
				error instanceof ApiError &&
				(error.status === 401 ||
					error.error === 'csrf_token_mismatch' ||
					error.error === 'account_changed')
			) {
				window.location.reload();
				return;
			}
			errorKey =
				error instanceof ApiError && error.error === 'forbidden'
					? 'connect.impersonating'
					: 'connect.failed';
			isSubmitting = false;
		}
	}
</script>

<svelte:head>
	<title>{$t('connect.title')} · {$t('common.appName')}</title>
</svelte:head>

<PageShell title={$t('connect.title')} width="narrow" mobileActions={false}>
	{#if isLoading}
		<LoadingSpinner />
	{:else if !info}
		<div class="card">
			<p class="text-sm text-text-muted">{$t('connect.invalid')}</p>
		</div>
	{:else}
		<div class="card space-y-5">
			<div class="space-y-2 break-words">
				<p class="text-text">
					{$t('connect.request', { client: info.client_name })}
				</p>
				<p class="text-sm font-medium text-text">
					{$t('connect.resources', {
						resources: scopeResourceKeys(info.scopes)
							.map((key) => $t(key))
							.join(', ')
					})}
				</p>
				<p class="text-sm text-text-muted">
					{$t('connect.redirect', { host: info.redirect_uri_host })}
				</p>
				<p class="text-sm text-text-muted">
					{$t('connect.account', { email: info.account_email })}
				</p>
			</div>

			<fieldset class="space-y-3" disabled={isSubmitting}>
				<legend class="label">{$t('connect.access')}</legend>
				{#each info.access as option (option)}
					<label class="flex items-start gap-3">
						<input
							type="radio"
							name="access"
							value={option}
							bind:group={access}
							class="mt-0.5 h-4 w-4 text-accent focus:ring-accent border-border-field"
						/>
						<span>
							<span class="block text-sm font-medium text-text">
								{$t(`connect.${option}.label`)}
							</span>
							<span class="block text-sm text-text-subtle">
								{$t(`connect.${option}.description`)}
								{#if option === 'write' && info.scopes.includes('shares:write')}
									{$t('connect.write.sharing')}
								{/if}
							</span>
						</span>
					</label>
				{/each}
			</fieldset>

			{#if errorKey}
				<p
					role="alert"
					class="rounded-lg bg-danger-50 p-3 text-sm text-danger-800"
				>
					{$t(errorKey)}
				</p>
			{/if}

			<div class="flex flex-wrap gap-3">
				<Button
					disabled={isSubmitting || !$isOnline}
					onclick={() => decide(true)}
				>
					{$t('connect.approve')}
				</Button>
				<Button
					variant="ghost"
					disabled={isSubmitting || !$isOnline}
					onclick={() => decide(false)}
				>
					{$t('connect.deny')}
				</Button>
			</div>
		</div>
	{/if}
</PageShell>

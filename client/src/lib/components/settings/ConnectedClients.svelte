<script lang="ts">
	import { ApiError } from '#lib/api/client.js';
	import {
		oauthApi,
		oauthGrantsRevoked,
		scopeResourceKeys,
		type OAuthGrant
	} from '#lib/api/oauth.js';
	import { t } from '#lib/stores/i18n.js';
	import { toastStore } from '#lib/stores/toast.js';
	import { formatRelativeTime } from '#lib/utils/date.js';
	import { logger } from '#lib/utils/logger.js';
	import { onDestroy } from 'svelte';

	const clientsLogger = logger.child('ConnectedClients');

	let grants = $state<OAuthGrant[]>([]);
	let isLoading = $state(true);
	let loadFailed = $state(false);
	let revokingId = $state<string | null>(null);

	// Only the latest request may update the list: a response that arrives
	// after a newer reload (e.g. after a password change) is stale.
	let loadSeq = 0;

	async function load() {
		const seq = ++loadSeq;
		try {
			const response = await oauthApi.listGrants();
			if (seq !== loadSeq) return;
			grants = response.grants;
			loadFailed = false;
		} catch (error) {
			if (seq !== loadSeq) return;
			clientsLogger.error('Failed to load connected clients', { error });
			loadFailed = true;
		} finally {
			if (seq === loadSeq) isLoading = false;
		}
	}

	// Fires once on mount, then after each password change.
	onDestroy(oauthGrantsRevoked.subscribe(() => void load()));

	// The tag shows the highest access; resources below it are marked.
	function resourceLabels(grant: OAuthGrant): string {
		const writable = scopeResourceKeys(
			grant.scopes.filter((scope) => scope.endsWith(':write'))
		);
		return scopeResourceKeys(grant.scopes)
			.map((key) =>
				grant.access === 'write' && !writable.includes(key)
					? `${$t(key)} (${$t('connect.read.label')})`
					: $t(key)
			)
			.join(', ');
	}

	async function disconnect(id: string) {
		revokingId = id;
		try {
			await oauthApi.revokeGrant(id);
			toastStore.success($t('settings.connectedClients.disconnectSuccess'));
		} catch (error) {
			// 404: the grant is already gone, so the row goes too.
			if (!(error instanceof ApiError && error.status === 404)) {
				toastStore.error($t('settings.connectedClients.disconnectError'));
				return;
			}
		} finally {
			revokingId = null;
		}
		grants = grants.filter((g) => g.id !== id);
	}
</script>

<div class="card card-flat">
	<h3 class="card-title mb-4">{$t('settings.connectedClients.title')}</h3>

	{#if isLoading}
		<div class="flex justify-center py-4">
			<span class="relative inline-flex h-4 w-4">
				<span
					class="absolute inline-flex h-full w-full animate-ping rounded-full bg-accent-400 opacity-75"
				></span><span
					class="relative inline-flex h-4 w-4 rounded-full bg-accent"
				></span>
			</span>
		</div>
	{:else if loadFailed}
		<p class="text-body text-text-subtle" role="alert">
			{$t('settings.connectedClients.loadError')}
		</p>
	{:else if grants.length === 0}
		<p class="text-body text-text-subtle">
			{$t('settings.connectedClients.empty')}
		</p>
		<p class="mt-1 text-body-sm break-words text-text-muted">
			{$t('settings.connectedClients.emptyHint', {
				url: `${window.location.origin}/mcp`
			})}
		</p>
	{:else}
		<div class="flex flex-col gap-2.5">
			{#each grants as grant (grant.id)}
				<div class="session-row">
					<div class="min-w-0 flex-1">
						<div class="flex flex-wrap items-center gap-1.5">
							<span class="text-body font-semibold break-words text-text">
								{grant.client_name}
							</span>
							<span class="tag">{$t(`connect.${grant.access}.label`)}</span>
						</div>
						<div class="mt-0.5 text-body-sm text-text-muted">
							{resourceLabels(grant)}
						</div>
						<div class="mt-0.5 font-mono text-mono-sm text-text-muted">
							{$t('settings.connectedClients.connectedAt')}:
							{formatRelativeTime(grant.created_at, $t)}
						</div>
						<div class="font-mono text-mono-sm text-text-muted">
							{$t('settings.connectedClients.lastUsed')}:
							{grant.last_used_at
								? formatRelativeTime(grant.last_used_at, $t)
								: $t('settings.connectedClients.neverUsed')}
						</div>
					</div>

					<button
						type="button"
						onclick={() => disconnect(grant.id)}
						disabled={revokingId !== null}
						class="flex-none text-body-sm font-semibold text-danger-600 transition-opacity hover:opacity-60 disabled:opacity-50"
						aria-label="{$t(
							'settings.connectedClients.disconnect'
						)}: {grant.client_name}"
					>
						{$t('settings.connectedClients.disconnect')}
					</button>
				</div>
			{/each}
		</div>
	{/if}
</div>

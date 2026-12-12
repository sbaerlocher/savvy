<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { t } from '#lib/stores/i18n.js';
	import { toastStore } from '#lib/stores/toast.js';
	import { logger } from '#lib/utils/logger.js';
	import { adminApi } from '#lib/api/index.js';
	import LoadingSpinner from '#lib/components/LoadingSpinner.svelte';
	import { platform } from '#lib/utils/platform.js';
	import {
		ICON_CHECK_CIRCLE,
		ICON_CHEVRON_DOWN,
		ICON_REFRESH,
		ICON_REFRESH_CIRCLE,
		ICON_WARNING,
		ICON_X_CIRCLE
	} from '#lib/icons.js';

	const pageLogger = logger.child('SystemHealthPage');

	// iOS renders its own chrome for this screen (mockup screen-AdminIOS, frame
	// "System-Health"): a status banner plus one grouped-inset accordion card per
	// service, each carrying its own test action. `platform` is a module
	// constant, so a plain const.
	const IOS = platform === 'ios';

	type HealthStatus = 'ready' | 'degraded' | 'not_ready';

	interface CheckResult {
		status: 'healthy' | 'unhealthy' | 'not_configured';
		enabled: boolean;
		latency_ms?: number;
		error?: string;
	}

	interface SystemHealth {
		status: HealthStatus;
		timestamp: string;
		checks: {
			database: CheckResult;
			smtp: CheckResult;
			oauth: CheckResult;
			vapid: CheckResult;
			totp_encryption: CheckResult;
		};
	}

	let health = $state<SystemHealth | null>(null);
	let isLoading = $state(true);
	let isSendingEmail = $state(false);
	let isSendingPush = $state(false);
	let expandedService = $state<string | null>(null);

	function toggleService(service: string) {
		expandedService = expandedService === service ? null : service;
	}
	let autoRefresh = $state(true);
	let refreshInterval: ReturnType<typeof setInterval> | null = null;
	let lastRefresh = $state<Date | null>(null);

	// Auto-refresh every 30 seconds
	const REFRESH_INTERVAL = 30000;

	onMount(async () => {
		pageLogger.debug('System Health page loaded');
		await loadHealthStatus();
		startAutoRefresh();
	});

	onDestroy(() => {
		stopAutoRefresh();
	});

	async function loadHealthStatus() {
		isLoading = true;
		try {
			const response = await fetch('/api/v1/admin/system-health');
			if (response.ok) {
				health = await response.json();
				lastRefresh = new Date();
			} else {
				toastStore.error($t('admin.systemHealth.loadError'));
			}
		} catch (error) {
			pageLogger.error('Failed to load health status', { error });
			toastStore.error($t('admin.systemHealth.loadError'));
		} finally {
			isLoading = false;
		}
	}

	async function sendTestEmail() {
		if (isSendingEmail) return;

		isSendingEmail = true;
		try {
			const data = await adminApi.sendTestEmail();
			toastStore.success(
				data.message || $t('admin.systemHealth.sendTestEmail')
			);
		} catch (error) {
			pageLogger.error('Failed to send test email', { error });
			toastStore.error($t('admin.systemHealth.sendTestEmail'));
		} finally {
			isSendingEmail = false;
		}
	}

	async function sendTestPush() {
		if (isSendingPush) return;

		isSendingPush = true;
		try {
			const data = await adminApi.sendTestPush();
			toastStore.success(data.message || $t('admin.systemHealth.sendTestPush'));
		} catch (error) {
			pageLogger.error('Failed to send test push', { error });
			toastStore.error($t('admin.systemHealth.sendTestPush'));
		} finally {
			isSendingPush = false;
		}
	}

	function startAutoRefresh() {
		if (!autoRefresh) return;
		refreshInterval = setInterval(loadHealthStatus, REFRESH_INTERVAL);
	}

	function stopAutoRefresh() {
		if (refreshInterval) {
			clearInterval(refreshInterval);
			refreshInterval = null;
		}
	}

	function toggleAutoRefresh() {
		autoRefresh = !autoRefresh;
		if (autoRefresh) {
			startAutoRefresh();
		} else {
			stopAutoRefresh();
		}
	}

	function getStatusColor(check: CheckResult): string {
		if (!check.enabled) return 'text-text-faint';
		return check.status === 'healthy' ? 'text-success-600' : 'text-danger-600';
	}

	function getStatusLabel(status: string): string {
		switch (status) {
			case 'healthy':
				return $t('admin.systemHealth.healthy');
			case 'unhealthy':
				return $t('admin.systemHealth.unhealthy');
			case 'not_configured':
				return $t('admin.systemHealth.notConfigured');
			default:
				return status;
		}
	}

	// Desktop mockup (screen-AdminDesktop, "System-Health · Tabelle") renders the
	// services from one list into a four-column grid; the native platforms keep
	// the expandable card list. `platform` is a module constant, so a plain
	// const, not $derived.
	const DESKTOP = platform === 'other';

	// Android renders the M3 chrome from its mockup (screen-AdminAndroid, frame
	// "System-Health · Karten"): top app bar with back and refresh, a status
	// banner, the auto-refresh line and one tonal card per service.
	const IS_ANDROID = platform === 'android';

	const ICON_DB =
		'M20 13V6a2 2 0 00-2-2H6a2 2 0 00-2 2v7m16 0v5a2 2 0 01-2 2H6a2 2 0 01-2-2v-5m16 0h-2.586a1 1 0 00-.707.293l-2.414 2.414a1 1 0 01-.707.293h-3.172a1 1 0 01-.707-.293l-2.414-2.414A1 1 0 006.586 13H4';
	const ICON_MAIL =
		'M3 8l7.89 5.26a2 2 0 002.22 0L21 8M5 19h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z';
	const ICON_KEY =
		'M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z';
	const ICON_BELL_HEALTH =
		'M15 17h5l-1.405-1.405A2.032 2.032 0 0118 14.158V11a6.002 6.002 0 00-4-5.659V5a2 2 0 10-4 0v.341C7.67 6.165 6 8.388 6 11v3.159c0 .538-.214 1.055-.595 1.436L4 17h5m6 0v1a3 3 0 11-6 0v-1m6 0H9';
	const ICON_LOCK_HEALTH =
		'M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z';
	const ICON_SEND = 'M12 19l9 2-9-18-9 18 9-2zm0 0v-8';

	type ServiceRow = {
		key: keyof SystemHealth['checks'];
		icon: string;
		name: string;
		detail: string;
		check: CheckResult;
		test: 'email' | 'push' | null;
	};

	// Detail column text per service — mirrors the per-service copy the card list
	// shows when expanded.
	function serviceDetail(
		key: keyof SystemHealth['checks'],
		check: CheckResult
	): string {
		if (check.error) return check.error;
		switch (key) {
			case 'database':
				if (check.latency_ms !== undefined)
					return $t('admin.systemHealth.latency').replace(
						'{ms}',
						check.latency_ms.toString()
					);
				if (!check.enabled) return $t('admin.systemHealth.notConfiguredDesc');
				return $t('admin.systemHealth.criticalService');
			case 'smtp':
				return check.enabled ? '' : $t('admin.systemHealth.emailDisabled');
			case 'oauth':
				return check.enabled
					? $t('admin.systemHealth.oauthConnectivity')
					: $t('admin.systemHealth.oauthDisabled');
			case 'vapid':
				return check.enabled ? '' : $t('admin.systemHealth.pushDisabled');
			case 'totp_encryption':
				return check.enabled
					? $t('admin.systemHealth.encryptionValid')
					: $t('admin.systemHealth.totpDisabled');
		}
	}

	const serviceRows = $derived<ServiceRow[]>(
		health
			? (
					[
						['database', ICON_DB, $t('admin.systemHealth.database'), null],
						['smtp', ICON_MAIL, $t('admin.systemHealth.smtp'), 'email'],
						['oauth', ICON_KEY, $t('admin.systemHealth.oauth'), null],
						[
							'vapid',
							ICON_BELL_HEALTH,
							$t('admin.systemHealth.pushNotifications'),
							'push'
						],
						[
							'totp_encryption',
							ICON_LOCK_HEALTH,
							$t('admin.systemHealth.totp'),
							null
						]
					] as const
				).map(([key, icon, name, test]) => ({
					key,
					icon,
					name,
					test,
					check: health!.checks[key],
					detail: serviceDetail(key, health!.checks[key])
				}))
			: []
	);

	const failingCount = $derived(
		serviceRows.filter((s) => s.check.enabled && s.check.status === 'unhealthy')
			.length
	);

	// Status badge tone — same three-way split the card list uses.
	function badgeTone(check: CheckResult): string {
		if (!check.enabled) return 'badge-neutral';
		return check.status === 'healthy' ? 'badge-success' : 'badge-danger';
	}

	function statusDot(check: CheckResult): string {
		if (!check.enabled) return 'bg-text-faint';
		return check.status === 'healthy' ? 'bg-success' : 'bg-danger-600';
	}

	function getTimeAgo(date: Date | null): string {
		if (!date) return '-';
		const seconds = Math.floor((new Date().getTime() - date.getTime()) / 1000);
		if (seconds < 60)
			return $t('admin.systemHealth.secondsAgo').replace(
				'{n}',
				seconds.toString()
			);
		const minutes = Math.floor(seconds / 60);
		if (minutes < 60)
			return $t('admin.systemHealth.minutesAgo').replace(
				'{n}',
				minutes.toString()
			);
		const hours = Math.floor(minutes / 60);
		return $t('admin.systemHealth.hoursAgo').replace('{n}', hours.toString());
	}
</script>

{#if DESKTOP}
	<!-- Desktop mockup: title, status pill, auto-refresh control and the
	     service table all live inside one elevated panel. -->
	<div class="panel">
		<div class="panel-head flex items-end justify-between">
			<div>
				<p class="panel-count">
					{$t('admin.systemHealth.subtitle')}
				</p>
			</div>

			<div class="flex items-center gap-2.5">
				{#if health}
					{@const tone =
						health.status === 'ready'
							? 'bg-success-50 border-success-200 text-success-800'
							: health.status === 'degraded'
								? 'bg-warning-50 border-warning-200 text-warning-800'
								: 'bg-danger-50 border-danger-200 text-danger-800'}
					{@const iconStroke =
						health.status === 'ready'
							? 'text-success-600'
							: health.status === 'degraded'
								? 'text-warning-600'
								: 'text-danger-600'}
					<span
						class="inline-flex h-10 items-center gap-2 rounded-lg border px-3.5 text-label {tone}"
					>
						<svg
							class="h-4.25 w-4.25 shrink-0 {iconStroke}"
							fill="none"
							stroke="currentColor"
							stroke-width="2"
							viewBox="0 0 24 24"
							aria-hidden="true"
						>
							{#if health.status === 'ready'}
								<path
									stroke-linecap="round"
									stroke-linejoin="round"
									d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"
								/>
							{:else if health.status === 'degraded'}
								<path
									stroke-linecap="round"
									stroke-linejoin="round"
									d={ICON_WARNING}
								/>
							{:else}
								<path
									stroke-linecap="round"
									stroke-linejoin="round"
									d="M10 14l2-2m0 0l2-2m-2 2l-2-2m2 2l2 2m7-2a9 9 0 11-18 0 9 9 0 0118 0z"
								/>
							{/if}
						</svg>
						{health.status === 'ready'
							? $t('admin.systemHealth.ready')
							: health.status === 'degraded'
								? $t('admin.systemHealth.degraded')
								: $t('admin.systemHealth.notReady')}
					</span>
				{/if}

				<button
					type="button"
					onclick={toggleAutoRefresh}
					class="inline-flex h-10 items-center gap-2 rounded-lg border-2 bg-surface px-3.5 text-body-sm font-semibold transition-colors {autoRefresh
						? 'border-accent text-accent-hover'
						: 'border-border-field text-text-ink2'}"
				>
					<svg
						class="h-4 w-4 shrink-0"
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						viewBox="0 0 24 24"
						aria-hidden="true"
					>
						{#if autoRefresh}
							<path
								stroke-linecap="round"
								stroke-linejoin="round"
								d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
							/>
						{:else}
							<path
								stroke-linecap="round"
								stroke-linejoin="round"
								d="M10 9v6m4-6v6m7-3a9 9 0 11-18 0 9 9 0 0118 0z"
							/>
						{/if}
					</svg>
					{autoRefresh
						? $t('admin.systemHealth.autoRefreshInterval').replace(
								'{s}',
								(REFRESH_INTERVAL / 1000).toString()
							)
						: $t('admin.systemHealth.paused')}
				</button>

				<button
					type="button"
					onclick={loadHealthStatus}
					disabled={isLoading}
					class="font-mono text-mono-sm text-text-faint transition-colors hover:text-text-muted disabled:cursor-not-allowed disabled:opacity-50"
					title={$t('admin.systemHealth.refreshNow')}
				>
					{isLoading
						? $t('admin.systemHealth.refreshing')
						: $t('admin.systemHealth.updatedAgo').replace(
								'{ago}',
								getTimeAgo(lastRefresh)
							)}
				</button>
			</div>
		</div>

		{#if isLoading && !health}
			<div class="border-t border-border-soft"><LoadingSpinner /></div>
		{:else if health}
			<div class="data-table-fit border-t border-border-soft">
				<table class="data-table">
					<thead>
						<tr>
							<th>{$t('admin.systemHealth.service')}</th>
							<th class="col-optional">{$t('admin.systemHealth.details')}</th>
							<th>{$t('admin.users.actions')}</th>
							<th class="text-right">{$t('admin.systemHealth.statusLabel')}</th>
						</tr>
					</thead>
					<tbody>
						{#each serviceRows as row (row.key)}
							<tr data-testid="health-service-row">
								<td>
									<span class="flex items-center gap-3">
										<span class="icon-tile">
											<svg
												class="h-4.25 w-4.25 {getStatusColor(row.check)}"
												fill="none"
												stroke="currentColor"
												stroke-width="2"
												viewBox="0 0 24 24"
												aria-hidden="true"
											>
												<path
													stroke-linecap="round"
													stroke-linejoin="round"
													d={row.icon}
												/>
											</svg>
										</span>
										<span class="font-semibold text-text">{row.name}</span>
									</span>
								</td>

								<td
									class="col-optional data-table-wrap {row.check.status ===
									'unhealthy'
										? 'text-danger-600'
										: 'text-text-muted'}"
								>
									{row.detail}
								</td>

								<td>
									{#if row.test && row.check.enabled}
										{@const busy =
											row.test === 'email' ? isSendingEmail : isSendingPush}
										<button
											type="button"
											onclick={row.test === 'email'
												? sendTestEmail
												: sendTestPush}
											disabled={busy}
											class="btn btn-sm btn-ghost"
										>
											{#if busy}
												{$t('admin.systemHealth.testing')}
											{:else}
												<svg
													class="h-3.75 w-3.75"
													fill="none"
													stroke="currentColor"
													stroke-width="2"
													viewBox="0 0 24 24"
													aria-hidden="true"
												>
													<path
														stroke-linecap="round"
														stroke-linejoin="round"
														d={ICON_SEND}
													/>
												</svg>
												{row.test === 'email'
													? $t('admin.systemHealth.sendTestEmail')
													: $t('admin.systemHealth.sendTestPush')}
											{/if}
										</button>
									{/if}
								</td>

								<td class="text-right">
									<span class="badge gap-1.5 {badgeTone(row.check)}">
										<span
											class="h-1.5 w-1.5 rounded-full {statusDot(row.check)}"
										></span>
										{getStatusLabel(row.check.status)}
									</span>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{:else}
			<div class="border-t border-border-soft px-7.5 py-6">
				<div class="alert alert-danger">
					<svg
						class="h-6 w-6 text-danger-600"
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						viewBox="0 0 24 24"
						aria-hidden="true"
					>
						<path
							stroke-linecap="round"
							stroke-linejoin="round"
							d="M12 8v4m0 4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
						/>
					</svg>
					<span>{$t('admin.systemHealth.loadErrorRetry')}</span>
				</div>
			</div>
		{/if}
	</div>
{:else if IOS}
	<!-- The title row comes from the shell; the purple re-check glyph that
	     lived in the old header keeps its place as its own row. -->
	<div class="mb-3.5 flex justify-end">
		<button
			type="button"
			onclick={loadHealthStatus}
			disabled={isLoading}
			aria-label={$t('admin.systemHealth.refreshNow')}
			class="liquid-glass-surface inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-purple-600 transition-colors active:text-purple-700 disabled:opacity-50"
		>
			<svg
				class="h-5.5 w-5.5"
				fill="none"
				stroke="currentColor"
				stroke-width="2.1"
				stroke-linecap="round"
				stroke-linejoin="round"
				viewBox="0 0 24 24"
				aria-hidden="true"
			>
				<path d={ICON_REFRESH_CIRCLE} />
			</svg>
		</button>
	</div>

	{#if isLoading && !health}
		<LoadingSpinner />
	{:else if health}
		<!-- iOS: overall-status banner, auto-refresh line and one grouped-inset
			     accordion card per service (mockup screen-AdminIOS, frame
			     "System-Health"). -->
		{@const banner =
			health.status === 'ready'
				? {
						glyph: ICON_CHECK_CIRCLE,
						icon: 'text-success-600',
						title: 'text-success-800',
						sub: 'text-success-700',
						titleKey: 'admin.systemHealth.ready',
						subtitle: $t('admin.systemHealth.readySubtitle')
					}
				: health.status === 'degraded'
					? {
							glyph: ICON_WARNING,
							icon: 'text-warning-600',
							title: 'text-warning-800',
							sub: 'text-warning-700',
							titleKey: 'admin.systemHealth.degraded',
							subtitle: $t('admin.systemHealth.degradedSubtitle', {
								n: failingCount
							})
						}
					: {
							glyph: ICON_X_CIRCLE,
							icon: 'text-danger-600',
							title: 'text-danger-800',
							sub: 'text-danger-700',
							titleKey: 'admin.systemHealth.notReady',
							subtitle: $t('admin.systemHealth.notReadySubtitle')
						}}
		<div
			class="liquid-glass-card mb-2.5 flex items-center gap-2.75 rounded-[var(--radius-inset)] px-3.5 py-3"
		>
			<svg
				class="h-5.5 w-5.5 shrink-0 {banner.icon}"
				fill="none"
				stroke="currentColor"
				stroke-width="2"
				stroke-linecap="round"
				stroke-linejoin="round"
				viewBox="0 0 24 24"
				aria-hidden="true"
			>
				<path d={banner.glyph} />
			</svg>
			<div class="flex-1">
				<div class="text-body font-bold {banner.title}">
					{$t(banner.titleKey)}
				</div>
				<div class="mt-px text-chip font-normal {banner.sub}">
					{banner.subtitle}
				</div>
			</div>
		</div>

		<div class="flex items-center justify-between px-0.5 pb-3.5">
			<button
				type="button"
				onclick={toggleAutoRefresh}
				class="inline-flex items-center gap-1.5 text-chip font-normal text-text-subtle"
			>
				<svg
					class="h-3.5 w-3.5 {autoRefresh
						? 'text-accent-600'
						: 'text-text-faint'}"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					stroke-linejoin="round"
					viewBox="0 0 24 24"
					aria-hidden="true"
				>
					<path d={ICON_REFRESH} />
				</svg>
				{autoRefresh
					? $t('admin.systemHealth.autoRefreshEvery')
					: $t('admin.systemHealth.paused')}
			</button>
			<span class="font-mono text-mono-sm text-text-faint">
				{getTimeAgo(lastRefresh)}
			</span>
		</div>

		<div class="flex flex-col gap-2.5">
			{#each serviceRows as service (service.key)}
				{@const check = service.check}
				{@const isExpanded = expandedService === service.key}
				{@const isHealthy = check.enabled && check.status === 'healthy'}
				<div
					class="liquid-glass-card overflow-hidden rounded-[var(--radius-inset)]"
				>
					<button
						type="button"
						onclick={() => toggleService(service.key)}
						aria-expanded={isExpanded}
						class="flex w-full items-center gap-3 px-3.75 py-3.25 text-left transition-colors active:bg-surface-1"
					>
						<span
							class="flex h-8.5 w-8.5 shrink-0 items-center justify-center rounded-lg border border-border-soft bg-surface-2 {getStatusColor(
								check
							)}"
						>
							<svg
								class="h-4.25 w-4.25"
								fill="none"
								stroke="currentColor"
								stroke-width="2"
								stroke-linecap="round"
								stroke-linejoin="round"
								viewBox="0 0 24 24"
								aria-hidden="true"
							>
								<path d={service.icon} />
							</svg>
						</span>
						<span class="min-w-0 flex-1">
							<span class="block truncate text-subheading text-text">
								{service.name}
							</span>
							<span class="mt-px block text-chip font-normal text-text-subtle">
								{check.enabled
									? $t('admin.systemHealth.serviceEnabled')
									: $t('admin.systemHealth.serviceDisabled')}
							</span>
						</span>
						<span
							class="inline-flex shrink-0 items-center gap-1.5 rounded-full px-2.5 py-0.75 text-eyebrow whitespace-nowrap {check.enabled
								? isHealthy
									? 'bg-success-100 text-success-800'
									: 'bg-danger-100 text-danger-800'
								: 'bg-border-soft text-text-strong'}"
						>
							<span
								class="h-1.5 w-1.5 rounded-full {check.enabled
									? isHealthy
										? 'bg-success'
										: 'bg-danger-600'
									: 'bg-text-faint'}"
							></span>
							{getStatusLabel(check.status)}
						</span>
						<svg
							class="h-4 w-4 shrink-0 text-text-faint transition-transform {isExpanded
								? 'rotate-180'
								: ''}"
							fill="none"
							stroke="currentColor"
							stroke-width="2"
							stroke-linecap="round"
							stroke-linejoin="round"
							viewBox="0 0 24 24"
							aria-hidden="true"
						>
							<path d={ICON_CHEVRON_DOWN} />
						</svg>
					</button>

					{#if isExpanded}
						<div
							class="border-t border-border-soft bg-surface-2 px-3.75 py-3.25"
						>
							<!-- serviceDetail leaves healthy SMTP/VAPID blank (the desktop
							     table shows an empty cell there); the card needs a line.
							     Per-service wording — readyDesc is the overall-status
							     legend and would contradict a degraded banner. -->
							<div
								class="text-label leading-[1.5] font-normal {check.status ===
								'unhealthy'
									? 'text-danger-600'
									: 'text-text-muted'}"
							>
								{service.detail || $t('admin.systemHealth.healthy')}
							</div>
							{#if service.test && check.enabled}
								{@const sending =
									service.test === 'email' ? isSendingEmail : isSendingPush}
								<button
									type="button"
									onclick={service.test === 'email'
										? sendTestEmail
										: sendTestPush}
									disabled={sending}
									class="mt-3 inline-flex h-9.5 items-center gap-1.75 rounded-full border border-border-field bg-surface px-3.75 text-chip text-text disabled:opacity-50"
								>
									<svg
										class="h-3.75 w-3.75"
										fill="none"
										stroke="currentColor"
										stroke-width="2"
										stroke-linecap="round"
										stroke-linejoin="round"
										viewBox="0 0 24 24"
										aria-hidden="true"
									>
										<path d={ICON_SEND} />
									</svg>
									{sending
										? $t('admin.systemHealth.testing')
										: service.test === 'email'
											? $t('admin.systemHealth.sendTestEmail')
											: $t('admin.systemHealth.sendTestPush')}
								</button>
							{/if}
						</div>
					{/if}
				</div>
			{/each}
		</div>
	{/if}
{:else if IS_ANDROID}
	<!-- The title row comes from the shell; the purple refresh action that
	     lived in the old app bar keeps its place as its own row. -->
	<div class="mb-3.5 flex justify-end">
		<button
			type="button"
			onclick={loadHealthStatus}
			disabled={isLoading}
			aria-label={$t('admin.systemHealth.refreshNow')}
			class="text-purple-600 hover:bg-purple-50 rounded-m3-full inline-flex h-11 w-11 items-center justify-center transition-colors disabled:opacity-50"
		>
			<svg
				class="h-5.5 w-5.5"
				fill="none"
				stroke="currentColor"
				stroke-width="2"
				stroke-linecap="round"
				stroke-linejoin="round"
				viewBox="0 0 24 24"
				aria-hidden="true"
			>
				<path d={ICON_REFRESH_CIRCLE} />
			</svg>
		</button>
	</div>

	{#if health && health.status !== 'ready'}
		<!-- Status banner. Degraded is the warning tone, a failed database is
		     the danger one. -->
		{@const isDegraded = health.status === 'degraded'}
		<div
			class="rounded-m3-lg mb-2.5 flex items-center gap-3 border px-3.75 py-3.25 {isDegraded
				? 'bg-warning-50 border-warning-200'
				: 'bg-danger-50 border-danger-200'}"
		>
			<svg
				class="h-6 w-6 shrink-0 {isDegraded
					? 'text-warning-600'
					: 'text-danger-600'}"
				fill="none"
				stroke="currentColor"
				stroke-width="2"
				viewBox="0 0 24 24"
			>
				<path
					stroke-linecap="round"
					stroke-linejoin="round"
					d="M12 9v4M12 17h.01"
				/>
				<path
					stroke-linecap="round"
					stroke-linejoin="round"
					d="M10.3 3.9L2 18a2 2 0 001.7 3h16.6a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0z"
				/>
			</svg>
			<div class="flex-1">
				<div
					class="text-subheading {isDegraded
						? 'text-warning-800'
						: 'text-danger-800'}"
				>
					{isDegraded
						? $t('admin.systemHealth.degraded')
						: $t('admin.systemHealth.notReady')}
				</div>
				<div
					class="text-body-sm mt-px {isDegraded
						? 'text-warning-700'
						: 'text-danger-700'}"
				>
					{isDegraded
						? $t('admin.systemHealth.degradedSubtitle', { n: failingCount })
						: $t('admin.systemHealth.notReadySubtitle')}
				</div>
			</div>
		</div>
	{/if}

	<!-- Auto-refresh line: toggle on the left, last-check stamp on the right. -->
	<div class="flex items-center justify-between px-1 pt-0.5 pb-3.5">
		<button
			type="button"
			onclick={toggleAutoRefresh}
			class="text-body-sm text-text-muted inline-flex items-center gap-1.75"
		>
			<svg
				class="h-3.75 w-3.75 {autoRefresh ? 'text-accent' : 'text-text-faint'}"
				fill="none"
				stroke="currentColor"
				stroke-width="2"
				viewBox="0 0 24 24"
			>
				<path
					stroke-linecap="round"
					stroke-linejoin="round"
					d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
				/>
			</svg>
			{autoRefresh
				? $t('admin.systemHealth.autoRefreshInterval').replace(
						'{s}',
						(REFRESH_INTERVAL / 1000).toString()
					)
				: $t('admin.systemHealth.paused')}
		</button>
		<span class="text-mono-sm text-text-faint font-mono">
			{getTimeAgo(lastRefresh)}
		</span>
	</div>

	<!-- One tonal card per service, expanding into detail plus test action. -->
	<div class="flex flex-col gap-2.5">
		{#if isLoading && !health}
			<LoadingSpinner />
		{:else if !health}
			<!-- The load failed: `services` is empty, so without this the screen
			     would sit blank behind a toast that fades. -->
			<div
				class="rounded-m3-lg bg-danger-50 border-danger-200 flex items-center gap-3 border px-3.75 py-3.25"
			>
				<svg
					class="text-danger-600 h-6 w-6 shrink-0"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					viewBox="0 0 24 24"
				>
					<path
						stroke-linecap="round"
						stroke-linejoin="round"
						d="M12 8v4m0 4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
					/>
				</svg>
				<span class="text-label text-danger-800 font-normal">
					{$t('admin.systemHealth.loadErrorRetry')}
				</span>
			</div>
		{:else}
			{#each serviceRows as service (service.key)}
				{@const check = service.check}
				{@const expanded = expandedService === service.key}
				{@const ok = check.enabled && check.status === 'healthy'}
				{@const detail = service.detail}
				<div
					class="rounded-m3-lg bg-m3-card border-border overflow-hidden border"
				>
					<button
						type="button"
						onclick={() => toggleService(service.key)}
						aria-expanded={expanded}
						class="hover:bg-ground-active flex w-full items-center gap-3.5 px-4 py-3.25 text-left transition-colors"
					>
						<span
							class="bg-tile-tint rounded-m3-full flex h-10 w-10 shrink-0 items-center justify-center {getStatusColor(
								check
							)}"
						>
							<svg
								class="h-4.75 w-4.75"
								fill="none"
								stroke="currentColor"
								stroke-width="2"
								viewBox="0 0 24 24"
							>
								<path
									stroke-linecap="round"
									stroke-linejoin="round"
									d={service.icon}
								/>
							</svg>
						</span>
						<!-- The screen's two nested px-4 wrappers leave 32px less width than
						     the mockup's phone frame, so the longest service name and the
						     "Nicht konfiguriert" pill cannot both keep their natural width.
						     The name is given the floor and the pill truncates instead. -->
						<span class="min-w-0 grow basis-auto overflow-hidden">
							<span class="text-subheading text-text block truncate">
								{service.name}
							</span>
							<span class="text-body-sm text-text-muted mt-px block truncate">
								{check.enabled
									? $t('admin.systemHealth.serviceEnabled')
									: $t('admin.systemHealth.serviceDisabled')}
							</span>
						</span>
						<span
							class="rounded-m3-full text-eyebrow inline-flex min-w-0 items-center gap-1.5 overflow-hidden px-2.5 py-0.75 font-semibold whitespace-nowrap {check.enabled
								? ok
									? 'bg-success-100 text-success-800'
									: 'bg-danger-100 text-danger-800'
								: 'bg-border-soft text-text-strong'}"
						>
							<span
								class="h-1.5 w-1.5 shrink-0 rounded-full {check.enabled
									? ok
										? 'bg-success'
										: 'bg-danger-600'
									: 'bg-text-faint'}"
							></span>
							<span class="truncate">{getStatusLabel(check.status)}</span>
						</span>
						<svg
							class="text-text-subtle h-4 w-4 shrink-0 transition-transform {expanded
								? 'rotate-180'
								: ''}"
							fill="none"
							stroke="currentColor"
							stroke-width="2"
							viewBox="0 0 24 24"
						>
							<path
								stroke-linecap="round"
								stroke-linejoin="round"
								d={ICON_CHEVRON_DOWN}
							/>
						</svg>
					</button>

					{#if expanded}
						<div class="bg-surface-1 px-4 pt-0.5 pb-4">
							<div class="border-accent-100 border-l-2 pt-3 pl-3.5">
								{#if detail}
									<div
										class="text-label leading-normal font-normal {check.status ===
										'unhealthy'
											? 'text-danger-600'
											: 'text-text-muted'}"
									>
										{detail}
									</div>
								{/if}
								{#if service.test && check.enabled}
									<button
										type="button"
										onclick={service.test === 'email'
											? sendTestEmail
											: sendTestPush}
										disabled={service.test === 'email'
											? isSendingEmail
											: isSendingPush}
										class="border-border-field bg-m3-card text-text rounded-m3-full text-body-sm mt-3 inline-flex h-9.5 items-center gap-1.75 border px-3.75 font-semibold disabled:opacity-50"
									>
										{#if (service.test === 'email' && isSendingEmail) || (service.test === 'push' && isSendingPush)}
											{$t('admin.systemHealth.testing')}
										{:else}
											<svg
												class="h-3.75 w-3.75"
												fill="none"
												stroke="currentColor"
												stroke-width="2"
												viewBox="0 0 24 24"
											>
												<path
													stroke-linecap="round"
													stroke-linejoin="round"
													d={ICON_SEND}
												/>
											</svg>
											{service.test === 'email'
												? $t('admin.systemHealth.sendTestEmail')
												: $t('admin.systemHealth.sendTestPush')}
										{/if}
									</button>
								{/if}
							</div>
						</div>
					{/if}
				</div>
			{/each}
		{/if}
	</div>
{/if}

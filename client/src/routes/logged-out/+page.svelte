<script lang="ts">
	import PageShell from '#lib/components/layout/PageShell.svelte';
	import AuthCardIOS from '#lib/components/auth/AuthCardIOS.svelte';
	import Button from '#lib/components/ui/Button.svelte';
	import { t } from '#lib/stores/i18n.js';
	import { resolve } from '$app/paths';
	import { platform } from '#lib/utils/platform.js';

	// Same three platform branches and card chrome as /login, so signing out
	// lands on a screen that looks like the one the user signs in on.
	const ANDROID = platform === 'android';
	const IOS = platform === 'ios';
	const isDesktop = platform === 'other';
</script>

<svelte:head>
	<title>{$t('auth.loggedOut.title')} - {$t('common.appName')}</title>
</svelte:head>

{#if IOS}
	<AuthCardIOS
		title={$t('auth.loggedOut.title')}
		subtitle={$t('auth.loggedOut.message')}
	>
		<a
			href={resolve('login')}
			class="mt-0.5 flex h-13 w-full items-center justify-center rounded-xl bg-accent-600 text-amount font-semibold text-on-accent shadow-accent"
		>
			{$t('auth.loggedOut.loginAgain')}
		</a>
	</AuthCardIOS>
{:else if ANDROID}
	<PageShell width="bleed">
		<div
			class="bg-m3-card rounded-m3-lg w-full max-w-88 px-[var(--spacing-card)] pt-6.5 pb-6"
		>
			<div class="mb-6 flex flex-col items-center text-center">
				<span
					class="bg-accent-600 rounded-m3-md shadow-accent mb-3.5 flex h-13 w-13 items-center justify-center"
				>
					<svg
						class="text-on-accent h-7 w-7"
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						stroke-linecap="round"
						stroke-linejoin="round"
						viewBox="0 0 24 24"
						aria-hidden="true"
					>
						<rect x="2" y="5" width="20" height="14" rx="3"></rect>
						<path d="M2 10h20"></path>
						<path d="M6 15h4"></path>
					</svg>
				</span>
				<h1 class="text-heading text-text">{$t('auth.loggedOut.title')}</h1>
				<p class="text-label text-text-muted mt-1 font-normal">
					{$t('auth.loggedOut.message')}
				</p>
			</div>
			<a
				href={resolve('login')}
				class="text-subheading bg-accent-600 text-on-accent rounded-m3-full shadow-accent flex h-12.5 w-full items-center justify-center"
			>
				{$t('auth.loggedOut.loginAgain')}
			</a>
		</div>
	</PageShell>
{:else}
	<div class="min-h-screen py-12 px-4 sm:px-6 lg:px-8">
		<!-- /login's card without its info column, so it sits centred. -->
		<div class="max-w-xl mx-auto">
			<div class={isDesktop ? 'card sm:p-8 lg:p-10' : 'card sm:p-8'}>
				<div
					class="mb-4 flex items-center gap-4 {isDesktop ? 'lg:gap-3.5' : ''}"
				>
					{#if isDesktop}
						<span
							class="flex h-13 w-13 flex-none items-center justify-center rounded-lg bg-accent shadow-accent"
						>
							<svg
								class="h-7 w-7 text-on-accent"
								viewBox="0 0 24 24"
								fill="none"
								stroke="currentColor"
								stroke-width="2"
								stroke-linecap="round"
								stroke-linejoin="round"
								aria-hidden="true"
							>
								<rect x="2" y="5" width="20" height="14" rx="3"></rect>
								<path d="M2 10h20"></path>
								<path d="M6 15h4"></path>
							</svg>
						</span>
					{:else}
						<img src="/logo.png" alt="Savvy Logo" class="h-12 sm:h-16" />
					{/if}
					<h1
						class="font-bold text-text {isDesktop
							? 'text-3xl lg:text-screen-title'
							: 'text-3xl'}"
					>
						{$t('auth.loggedOut.title')}
					</h1>
				</div>
				<p
					class="mb-8 text-text-muted {isDesktop
						? 'text-sm lg:mb-7.5 lg:text-body'
						: 'text-sm'}"
				>
					{$t('auth.loggedOut.message')}
				</p>
				<Button
					href={resolve('login')}
					class="w-full {isDesktop
						? 'lg:h-12 lg:rounded-lg lg:text-subheading lg:font-semibold lg:shadow-accent'
						: ''}"
				>
					{$t('auth.loggedOut.loginAgain')}
				</Button>
			</div>
		</div>
	</div>
{/if}

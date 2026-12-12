<script lang="ts">
	import type { Snippet } from 'svelte';

	// iOS grouped-inset auth card (mockups screen-PasswordResetIOS frames 1-5,
	// screen-AuthIOS phones 1-2): solid card on the system background, accent
	// icon tile next to the title. Frames differ only in the card body, so the
	// chrome lives here once.
	let {
		title,
		subtitle,
		compact = false,
		children
	}: {
		title: string;
		// The auth mockups pair the title with a muted second line; the
		// password-reset frames use the title alone.
		subtitle?: string;
		// Success/error frames pair a 14px title gap with 28px card bottom
		// padding; the form frames use 18px and 24px.
		compact?: boolean;
		children: Snippet;
	} = $props();
</script>

<!-- The app shell pads `main` by 16px; the mockup insets this screen by 22px
     from the device edge, so cancel the shell padding before applying ours. -->
<div
	class="-mx-4 flex min-h-[calc(100dvh-var(--spacing-page-y))] items-center justify-center px-card sm:-mx-6 lg:-mx-8"
>
	<div
		class="w-full max-w-86 rounded-inset bg-surface px-6 pt-6.5 shadow-card {compact
			? 'pb-7'
			: 'pb-6'}"
	>
		<div
			class="flex items-center gap-2.75 {compact
				? 'mb-3.5'
				: subtitle
					? 'mb-card'
					: 'mb-4.5'}"
		>
			<img
				src="/logo.png"
				alt=""
				aria-hidden="true"
				class="h-9.5 w-9.5 shrink-0"
			/>
			<div>
				<h1 class="text-heading text-text">{title}</h1>
				{#if subtitle}
					<p class="mt-0.75 text-body-sm text-text-muted">{subtitle}</p>
				{/if}
			</div>
		</div>

		{@render children()}
	</div>
</div>

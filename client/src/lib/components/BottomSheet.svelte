<script lang="ts">
	import { platform } from '#lib/utils/platform.js';
	import type { Snippet } from 'svelte';

	interface Props {
		open: boolean;
		onClose: () => void;
		maxHeight?: string;
		ariaLabel?: string;
		/** Android only: use the M3 tonal surface (--color-m3-surface-container)
		 *  instead of the default white surface. Opt-in per call-site so sheets
		 *  whose content is already M3-tonal (Wallet/Merchant filters) match,
		 *  while sheets with white .input content (admin) stay on the light
		 *  surface. */
		tonalAndroid?: boolean;
		/**
		 * Keep the sheet available at `lg` and wider. The default hides it there
		 * because most call sites have a desktop layout that replaces it; the
		 * Android resource detail has none, so its sheets opt in.
		 */
		allowWide?: boolean;
		children: Snippet;
		dialogRef?: HTMLDivElement;
	}

	let {
		open,
		onClose,
		maxHeight = '85vh',
		ariaLabel,
		tonalAndroid = false,
		allowWide = false,
		children,
		dialogRef = $bindable()
	}: Props = $props();

	const backdropClass = $derived.by(() => {
		const wide = allowWide ? '' : 'lg:hidden ';
		switch (platform) {
			case 'ios':
				return `${wide}fixed inset-0 bg-black/30 backdrop-blur-sm z-[60]`;
			default:
				return `${wide}fixed inset-0 bg-black/50 z-[60]`;
		}
	});

	const sheetClass = $derived.by(() => {
		const base = 'absolute bottom-0 left-0 right-0 overflow-y-auto';

		switch (platform) {
			case 'ios':
				return `${base} liquid-glass-surface rounded-t-3xl`;
			case 'android':
				return `${base} ${tonalAndroid ? 'bg-m3-surface-container' : 'bg-surface'} rounded-t-[var(--radius-m3-xl)] shadow-[var(--shadow-m3-sheet)]`;
			default:
				return `${base} bg-surface rounded-t-2xl shadow-2xl`;
		}
	});

	const handleClass = $derived.by(() => {
		switch (platform) {
			case 'ios':
				return 'w-10 h-1 bg-text-faint/50 rounded-full';
			case 'android':
				return 'w-8 h-1 bg-border rounded-full';
			default:
				return 'w-12 h-1.5 bg-border-field rounded-full';
		}
	});
</script>

{#if open}
	<!-- The scrim is decorative: it carries no role and stays out of the
	     accessibility tree, so the dialog nested inside it is not swallowed by an
	     inherited aria-hidden. Dismissal by keyboard is the dialog's own Escape
	     handler below; the click here is the pointer shortcut. -->
	<div class={backdropClass} onclick={onClose} role="presentation">
		<div
			bind:this={dialogRef}
			class={sheetClass}
			style="max-height: {maxHeight}; padding-bottom: max(1.5rem, env(safe-area-inset-bottom));"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => {
				e.stopPropagation();
				if (e.key === 'Escape') {
					e.preventDefault();
					onClose();
				}
			}}
			role="dialog"
			aria-modal="true"
			aria-label={ariaLabel}
			tabindex="-1"
		>
			<!-- Drag Handle -->
			<div class="flex justify-center pt-3 pb-2">
				<div class={handleClass}></div>
			</div>

			{@render children()}
		</div>
	</div>
{/if}

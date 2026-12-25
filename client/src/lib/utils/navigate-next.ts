import { goto } from '$app/navigation';
import { safeNext } from './safe-next';

/** Go where the user was headed before the login, or to `/`. */
export function navigateNext(raw: string | null | undefined): void {
	const next = safeNext(raw) ?? '/';
	// /oauth/ is served by the backend; goto would route it in the client.
	if (next.startsWith('/oauth/')) {
		window.location.assign(next);
		return;
	}
	// A runtime path: there is no route id to resolve().
	// eslint-disable-next-line svelte/no-navigation-without-resolve
	goto(next);
}

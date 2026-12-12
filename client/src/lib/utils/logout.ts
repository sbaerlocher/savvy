import { authStore } from '#lib/stores/auth.js';

/**
 * Sign out and land on the logged-out confirmation page. A full page load,
 * not `goto`, so no in-memory user state survives into the next session.
 */
export async function logoutToConfirmation(): Promise<void> {
	try {
		await authStore.logout();
	} catch {
		// Still signed in; logout() has already shown the error toast
		return;
	}
	window.location.href = '/logged-out';
}

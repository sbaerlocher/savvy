import { get, writable } from 'svelte/store';
import { browser } from '$app/env';
import { authApi, adminApi, ApiError } from '#lib/api/index.js';
import type { UserDTO, LoginRequest, RegisterRequest } from '#lib/types/api.js';
import { logger } from '#lib/utils/logger.js';
import { offlineDB } from '#lib/stores/offline-db.js';
import { languageStore, t } from '#lib/stores/i18n.js';
import { pushStore } from '#lib/stores/push.js';
import { toastStore } from '#lib/stores/toast.js';

const authLogger = logger.child('Auth');

interface AuthState {
	user: UserDTO | null;
	isAuthenticated: boolean;
	isLoading: boolean;
	error: string | null;
	requires2FA: boolean;
}

const AUTH_STORAGE_KEY = 'savvy_auth_state';
// ID of the user whose data the (not user-keyed) IndexedDB cache holds.
const OFFLINE_OWNER_KEY = 'savvy_offline_owner';

function isAuthRejection(error: unknown): boolean {
	return (
		error instanceof ApiError && (error.status === 401 || error.status === 403)
	);
}

/**
 * SECURITY (SVL-003): Only store isAuthenticated flag, not user data
 * - Prevents XSS attacks from stealing user data via localStorage
 * - User data must be fetched from /api/v1/auth/me (validates session)
 */
function loadAuthFromStorage(): AuthState {
	if (!browser) {
		return {
			user: null,
			isAuthenticated: false,
			isLoading: false,
			error: null,
			requires2FA: false
		};
	}

	try {
		const stored = localStorage.getItem(AUTH_STORAGE_KEY);
		if (stored) {
			const parsed = JSON.parse(stored);
			return {
				isAuthenticated: parsed.isAuthenticated || false,
				user: null,
				isLoading: false,
				error: null,
				requires2FA: false
			};
		}
	} catch (error) {
		authLogger.error('Failed to load auth from storage:', error);
	}

	return {
		user: null,
		isAuthenticated: false,
		isLoading: false,
		error: null,
		requires2FA: false
	};
}

function saveAuthToStorage(state: AuthState) {
	if (!browser) return;

	try {
		localStorage.setItem(
			AUTH_STORAGE_KEY,
			JSON.stringify({
				isAuthenticated: state.isAuthenticated
			})
		);
	} catch (error) {
		authLogger.error('Failed to save auth to storage:', error);
	}
}

function clearAuthFromStorage() {
	if (!browser) return;

	try {
		localStorage.removeItem(AUTH_STORAGE_KEY);
	} catch (error) {
		authLogger.error('Failed to clear auth from storage:', error);
	}
}

function createAuthStore() {
	const { subscribe, set, update } = writable<AuthState>(loadAuthFromStorage());

	/**
	 * Clear offline data (IndexedDB) and record who owns the cache from now on.
	 * Without `ownerId` the cache is left ownerless, so the next authenticated
	 * user wipes it again. The owner is only recorded after a successful wipe:
	 * a failed wipe must not hand the old data to the new user.
	 */
	async function clearOfflineData(ownerId?: string) {
		if (!browser) return;

		try {
			localStorage.removeItem(OFFLINE_OWNER_KEY);
		} catch (error) {
			authLogger.warn('Failed to reset offline cache owner:', error);
		}

		if ('indexedDB' in window) {
			try {
				await offlineDB.clearAll();
				authLogger.info('Cleared IndexedDB offline data');
			} catch (error) {
				authLogger.warn('Failed to clear IndexedDB:', error);
				return;
			}
		}

		if (ownerId) {
			try {
				localStorage.setItem(OFFLINE_OWNER_KEY, ownerId);
			} catch (error) {
				authLogger.warn('Failed to store offline cache owner:', error);
			}
		}
	}

	/**
	 * Wipe the offline cache unless it is known to belong to `userId`.
	 * Covers the sign-in paths that bypass login() (OAuth callback, a session
	 * picked up by /auth/me).
	 */
	async function claimOfflineData(userId: string) {
		if (!browser) return;

		let owner: string | null = null;
		try {
			owner = localStorage.getItem(OFFLINE_OWNER_KEY);
		} catch {
			// Unknown owner: treat as foreign
		}

		if (owner !== userId) {
			await clearOfflineData(userId);
		}
	}

	return {
		subscribe,

		async checkAuth(): Promise<void> {
			update((state) => ({ ...state, isLoading: true, error: null }));

			try {
				const { user } = await authApi.me();
				authLogger.info(`Auth check successful: ${user.email}`);

				// Sync language from backend to frontend
				if (user.language) {
					languageStore.setFromBackend(user.language);
				}

				// Keeps the cache for the same user (PWA), wipes it for another one
				await claimOfflineData(user.id);

				const newState: AuthState = {
					user,
					isAuthenticated: true,
					isLoading: false,
					error: null,
					requires2FA: false
				};
				set(newState);
				saveAuthToStorage(newState);
			} catch (error) {
				if (!navigator.onLine) {
					update((state) => ({ ...state, isLoading: false }));
					return;
				}

				// The server says the session is over. Other failures (5xx, flaky
				// network) keep the cache so the PWA stays usable.
				if (isAuthRejection(error)) {
					await clearOfflineData();
				}

				const newState: AuthState = {
					user: null,
					isAuthenticated: false,
					isLoading: false,
					error: null,
					requires2FA: false
				};
				set(newState);
				clearAuthFromStorage();
			}
		},

		async login(credentials: LoginRequest): Promise<void> {
			update((state) => ({
				...state,
				isLoading: true,
				error: null,
				requires2FA: false
			}));

			try {
				const response = await authApi.login(credentials);

				// Check if 2FA is required
				if ('requires_2fa' in response) {
					authLogger.info('Login requires 2FA verification');
					const newState: AuthState = {
						user: null,
						isAuthenticated: false,
						isLoading: false,
						error: null,
						requires2FA: true
					};
					set(newState);
					return;
				}

				const { user } = response;
				authLogger.info(`Login successful: ${user.email}`);

				// Sync language from backend to frontend
				if (user.language) {
					languageStore.setFromBackend(user.language);
				}

				// Clear offline data on login to prevent stale data from previous user
				await clearOfflineData(user.id);

				const newState: AuthState = {
					user,
					isAuthenticated: true,
					isLoading: false,
					error: null,
					requires2FA: false
				};
				set(newState);
				saveAuthToStorage(newState);
			} catch (error) {
				const errorMessage =
					error instanceof ApiError ? error.message : 'Login fehlgeschlagen';
				const newState: AuthState = {
					user: null,
					isAuthenticated: false,
					isLoading: false,
					error: errorMessage,
					requires2FA: false
				};
				set(newState);
				clearAuthFromStorage();
				throw error;
			}
		},

		async register(data: RegisterRequest): Promise<void> {
			update((state) => ({ ...state, isLoading: true, error: null }));

			try {
				const { user } = await authApi.register(data);

				// Clear offline data on register to ensure fresh start
				await clearOfflineData(user.id);

				const newState: AuthState = {
					user,
					isAuthenticated: true,
					isLoading: false,
					error: null,
					requires2FA: false
				};
				set(newState);
				saveAuthToStorage(newState);
			} catch (error) {
				const errorMessage =
					error instanceof ApiError
						? error.message
						: 'Registrierung fehlgeschlagen';
				const newState: AuthState = {
					user: null,
					isAuthenticated: false,
					isLoading: false,
					error: errorMessage,
					requires2FA: false
				};
				set(newState);
				clearAuthFromStorage();
				throw error;
			}
		},

		async logout(): Promise<void> {
			update((state) => ({ ...state, isLoading: true, error: null }));

			// Removing the push subscription on the server needs the session, so it
			// runs before the logout request. The browser subscription is only
			// dropped once the session has ended; if the logout fails, the server
			// gets its subscription back and the user keeps push. Offline the
			// logout below cannot succeed, so the subscription is left alone.
			const pushRelease = navigator.onLine
				? await pushStore.releaseDevice()
				: null;

			try {
				await authApi.logout();
				authLogger.info('Logout successful');
			} catch (error) {
				authLogger.error('Logout error:', error);

				// The request may never have reached the server (offline, no CSRF
				// cookie). Only report a logout once the server session is gone:
				// /auth/me tells whether it is, and as a GET it also renews the
				// CSRF cookie for one retry.
				let sessionEnded = false;
				try {
					await authApi.me();
				} catch (meError) {
					sessionEnded = meError instanceof ApiError && meError.status === 401;
				}

				if (!sessionEnded) {
					try {
						await authApi.logout();
					} catch (retryError) {
						await pushRelease?.undo();
						update((state) => ({ ...state, isLoading: false }));
						toastStore.error(get(t)('nav.logoutFailed'));
						throw retryError;
					}
				}
			}

			await pushRelease?.finish();

			// Clear offline data on logout
			await clearOfflineData();

			const newState: AuthState = {
				user: null,
				isAuthenticated: false,
				isLoading: false,
				error: null,
				requires2FA: false
			};
			set(newState);
			clearAuthFromStorage();
		},

		async verify2FA(data: {
			code?: string;
			backup_code?: string;
		}): Promise<void> {
			update((state) => ({ ...state, isLoading: true, error: null }));

			try {
				await authApi.verify2FA(data);
				authLogger.info('2FA verification successful');

				// After successful 2FA, fetch user data
				const { user } = await authApi.me();

				// Sync language from backend to frontend
				if (user.language) {
					languageStore.setFromBackend(user.language);
				}

				// Clear offline data on login to prevent stale data from previous user
				await clearOfflineData(user.id);

				const newState: AuthState = {
					user,
					isAuthenticated: true,
					isLoading: false,
					error: null,
					requires2FA: false
				};
				set(newState);
				saveAuthToStorage(newState);
			} catch (error) {
				const errorMessage =
					error instanceof ApiError ? error.message : '2FA verification failed';
				update((state) => ({
					...state,
					isLoading: false,
					error: errorMessage
				}));
				throw error;
			}
		},

		clearError(): void {
			update((state) => ({ ...state, error: null }));
		},

		setUser(user: UserDTO): void {
			const newState: AuthState = {
				user,
				isAuthenticated: true,
				isLoading: false,
				error: null,
				requires2FA: false
			};
			set(newState);
			saveAuthToStorage(newState);
		},

		/** Wipe the offline cache unless it belongs to `userId` (see +layout.ts) */
		claimOfflineData,

		/** Wipe the offline cache after the server rejected the session */
		clearOfflineData: () => clearOfflineData(),

		getCachedAuth(): AuthState | null {
			return loadAuthFromStorage();
		},

		async startImpersonation(userId: string): Promise<void> {
			update((state) => ({ ...state, isLoading: true, error: null }));

			try {
				await adminApi.startImpersonation(userId);

				// Clear offline data on impersonation to prevent data leakage
				await clearOfflineData();

				const { user } = await authApi.me();

				const newState: AuthState = {
					user,
					isAuthenticated: true,
					isLoading: false,
					error: null,
					requires2FA: false
				};
				set(newState);
				saveAuthToStorage(newState);

				window.location.href = '/dashboard';
			} catch (error) {
				const errorMessage =
					error instanceof ApiError ? error.message : 'Impersonation failed';
				update((state) => ({
					...state,
					error: errorMessage,
					isLoading: false
				}));
				throw error;
			}
		},

		async stopImpersonation(): Promise<void> {
			update((state) => ({ ...state, isLoading: true, error: null }));

			try {
				await adminApi.stopImpersonation();

				// Clear offline data when stopping impersonation
				await clearOfflineData();

				window.location.href = '/admin';
			} catch (error) {
				const errorMessage =
					error instanceof ApiError
						? error.message
						: 'Failed to stop impersonation';
				update((state) => ({
					...state,
					error: errorMessage,
					isLoading: false
				}));
				throw error;
			}
		}
	};
}

export const authStore = createAuthStore();

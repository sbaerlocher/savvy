import { writable, get } from 'svelte/store';
import { pushApi } from '#lib/api/push.js';
import { logger } from '#lib/utils/logger.js';

const pushLogger = logger.child('PushStore');

interface PushState {
	isSupported: boolean;
	isSubscribed: boolean;
	permission: NotificationPermission | 'default';
	isLoading: boolean;
}

/** Second step of `releaseDevice()`, chosen by the outcome of the logout. */
export interface PushRelease {
	/** The session has ended: drop the browser subscription. */
	finish(): Promise<void>;
	/** The logout failed: give the server its subscription back. */
	undo(): Promise<void>;
}

const noopRelease: PushRelease = {
	async finish() {},
	async undo() {}
};

function createPushStore() {
	const { subscribe, set, update } = writable<PushState>({
		isSupported: false,
		isSubscribed: false,
		permission: 'default',
		isLoading: false
	});

	async function getRegistration(): Promise<ServiceWorkerRegistration | null> {
		if (!('serviceWorker' in navigator)) return null;
		return navigator.serviceWorker.ready;
	}

	return {
		subscribe,

		async init(): Promise<void> {
			const isSupported =
				'serviceWorker' in navigator &&
				'PushManager' in window &&
				'Notification' in window;

			if (!isSupported) {
				set({
					isSupported: false,
					isSubscribed: false,
					permission: 'default',
					isLoading: false
				});
				return;
			}

			const permission = Notification.permission;
			let isSubscribed = false;

			try {
				const registration = await getRegistration();
				if (registration) {
					const sub = await registration.pushManager.getSubscription();
					isSubscribed = sub !== null;
				}
			} catch (error) {
				pushLogger.warn('Failed to check push subscription', { error });
			}

			set({ isSupported, isSubscribed, permission, isLoading: false });
		},

		async enablePush(): Promise<boolean> {
			update((s) => ({ ...s, isLoading: true }));

			try {
				// Get VAPID key from server
				const { public_key } = await pushApi.getVAPIDKey();
				if (!public_key) {
					pushLogger.warn('No VAPID key available');
					update((s) => ({ ...s, isLoading: false }));
					return false;
				}

				// Request notification permission
				const permission = await Notification.requestPermission();
				if (permission !== 'granted') {
					update((s) => ({ ...s, permission, isLoading: false }));
					return false;
				}

				// Subscribe to push
				const registration = await getRegistration();
				if (!registration) {
					update((s) => ({ ...s, isLoading: false }));
					return false;
				}

				const applicationServerKey = urlBase64ToUint8Array(public_key)
					.buffer as ArrayBuffer;
				const subscription = await registration.pushManager.subscribe({
					userVisibleOnly: true,
					applicationServerKey
				});

				// Send subscription to server
				await pushApi.subscribe(subscription);

				update((s) => ({
					...s,
					isSubscribed: true,
					permission: 'granted',
					isLoading: false
				}));
				pushLogger.info('Push notifications enabled');
				return true;
			} catch (error) {
				pushLogger.error('Failed to enable push notifications', { error });
				update((s) => ({ ...s, isLoading: false }));
				return false;
			}
		},

		async disablePush(): Promise<boolean> {
			update((s) => ({ ...s, isLoading: true }));

			try {
				const registration = await getRegistration();
				if (registration) {
					const subscription = await registration.pushManager.getSubscription();
					if (subscription) {
						await pushApi.unsubscribe(subscription.endpoint);
						await subscription.unsubscribe();
					}
				}

				update((s) => ({ ...s, isSubscribed: false, isLoading: false }));
				pushLogger.info('Push notifications disabled');
				return true;
			} catch (error) {
				pushLogger.error('Failed to disable push notifications', { error });
				update((s) => ({ ...s, isLoading: false }));
				return false;
			}
		},

		/**
		 * Detach this browser from the signed-in user on logout, so the next
		 * user of the device does not receive the previous user's notifications.
		 *
		 * Runs in two steps because the server call needs the session and the
		 * logout can still fail afterwards: this removes the subscription on the
		 * server only. The caller then calls `finish()` once the session has
		 * ended (drops the browser subscription) or `undo()` when the logout
		 * failed and the user stays signed in. Neither this nor the returned
		 * functions throw, and none waits for a service worker that does not exist.
		 */
		async releaseDevice(): Promise<PushRelease> {
			if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) {
				return noopRelease;
			}

			let subscription: PushSubscription | null | undefined;
			let removedOnServer = false;
			try {
				const registration = await navigator.serviceWorker.getRegistration();
				subscription = await registration?.pushManager?.getSubscription();
				if (!subscription) return noopRelease;

				await pushApi.unsubscribe(subscription.endpoint);
				removedOnServer = true;
			} catch (error) {
				pushLogger.warn('Failed to remove push subscription on server', {
					error
				});
			}
			if (!subscription) return noopRelease;
			const released = subscription;

			return {
				async finish() {
					try {
						// Dropping the browser subscription stops delivery even when
						// the server call failed; the server prunes the dead endpoint
						// on 410.
						await released.unsubscribe();
						update((s) => ({ ...s, isSubscribed: false }));
					} catch (error) {
						pushLogger.warn('Failed to release push subscription', { error });
					}
				},
				async undo() {
					if (!removedOnServer) return;
					try {
						// The browser subscription was never dropped; register it again.
						await pushApi.subscribe(released);
					} catch (error) {
						pushLogger.warn('Failed to restore push subscription on server', {
							error
						});
					}
				}
			};
		},

		async toggle(): Promise<boolean> {
			const state = get({ subscribe });
			if (state.isSubscribed) {
				return this.disablePush();
			}
			return this.enablePush();
		}
	};
}

// Convert VAPID key from base64url to Uint8Array
function urlBase64ToUint8Array(base64String: string): Uint8Array {
	const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
	const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');

	const rawData = window.atob(base64);
	const outputArray = new Uint8Array(rawData.length);

	for (let i = 0; i < rawData.length; ++i) {
		outputArray[i] = rawData.charCodeAt(i);
	}
	return outputArray;
}

export const pushStore = createPushStore();

import { precacheAndRoute, cleanupOutdatedCaches } from 'workbox-precaching';
import { NavigationRoute, registerRoute } from 'workbox-routing';
import { CacheFirst, StaleWhileRevalidate } from 'workbox-strategies';
import { ExpirationPlugin } from 'workbox-expiration';
import { CacheableResponsePlugin } from 'workbox-cacheable-response';
import { version } from '$app/env';
import { assets, immutable } from '$app/manifest';
import { handleNotificationClick } from '#lib/pwa/notification-click.js';

declare let self: ServiceWorkerGlobalScope;

// ========================================================================
// PRECACHE SETUP - Static Assets
// ========================================================================

// Precache the app code (js/css/wasm; fonts load via the immutable runtime cache)
// and static icons/manifest. Build files are content-hashed; static files are
// revisioned by the app version (version.name in vite.config.ts). Manifest paths
// are base-relative and SvelteKit serves this worker from the base root, so
// Workbox resolves both lists against the worker's URL. Large static WASM (zxing) is
// left to runtime fetches. index.html is not precached (see install handler).
precacheAndRoute([
	...immutable
		.filter(({ path }) => /\.(js|css|wasm)$/.test(path))
		.map(({ path }) => ({ url: path, revision: null })),
	...assets
		.filter(({ path }) => /\.(png|svg|webmanifest)$/.test(path))
		.map(({ path }) => ({ url: path, revision: version }))
]);

// Cleanup outdated caches from previous versions
cleanupOutdatedCaches();

// Browsers refuse a redirected response as the answer to a navigation
// (ERR_FAILED). The shell is often fetched through a redirect (e.g. `/` to
// `/login` while signed out), so cache a copy without the redirect flag.
async function withoutRedirect(response: Response): Promise<Response> {
	if (!response.redirected) return response;
	return new Response(await response.blob(), {
		status: response.status,
		statusText: response.statusText,
		headers: response.headers
	});
}

// ========================================================================
// NAVIGATION HANDLING - SPA Fallback (StaleWhileRevalidate)
// ========================================================================

// SPA navigation: serve index.html for all navigation requests.
// Uses StaleWhileRevalidate to serve the cached shell instantly while
// fetching an updated version in the background. Since this is an SPA,
// index.html is just a shell — the real content comes from API calls.
// The updated shell will be available on the next navigation.
registerRoute(
	new NavigationRoute(
		new StaleWhileRevalidate({
			cacheName: 'navigation-pages',
			plugins: [
				new CacheableResponsePlugin({ statuses: [200] }),
				{
					cacheWillUpdate: async ({ response }) => withoutRedirect(response)
				},
				{
					// Hard fallback: if StaleWhileRevalidate yields neither cache
					// nor network (e.g. cold Android homescreen-shortcut start, or
					// a deep-link navigation that misses its route-specific key),
					// serve the app shell (`/`) so the launch renders instead of a
					// white screen. `/` is warmed into this cache on install (see
					// the install handler below), so it is present even on a true
					// first cold launch before any navigation has been cached.
					handlerDidError: async () => {
						const cache = await caches.open('navigation-pages');
						return (await cache.match('/')) || Response.error();
					}
				}
			]
		}),
		{
			denylist: [
				/^\/api/, // Never handle API routes as navigation
				/^\/auth/,
				/^\/oauth\//, // Server redirects of the authorization flow
				/^\/reset/,
				/^\/health/,
				/^\/ready/,
				/^\/metrics/
			]
		}
	)
);

// ========================================================================
// RUNTIME CACHING - JS/CSS/WASM Chunks (safety net for offline navigation)
// ========================================================================
// Precaching covers production builds. Runtime caching adds:
// - Dev mode support (where the build list is empty)
// - Safety net for lazy-loaded or missed chunks in production

// Immutable SvelteKit chunks (content-hashed → safe to cache permanently)
registerRoute(
	({ url }) => url.pathname.startsWith('/_app/immutable/'),
	new CacheFirst({
		cacheName: 'svelte-immutable-chunks',
		plugins: [
			new CacheableResponsePlugin({ statuses: [0, 200] }),
			new ExpirationPlugin({
				maxEntries: 200,
				maxAgeSeconds: 365 * 24 * 60 * 60
			})
		]
	})
);

// Other SvelteKit app assets (e.g. version.json, non-immutable files)
registerRoute(
	({ url }) =>
		url.pathname.startsWith('/_app/') &&
		!url.pathname.startsWith('/_app/immutable/'),
	new StaleWhileRevalidate({
		cacheName: 'svelte-app-assets',
		plugins: [
			new CacheableResponsePlugin({ statuses: [0, 200] }),
			new ExpirationPlugin({ maxEntries: 50, maxAgeSeconds: 24 * 60 * 60 })
		]
	})
);

// Dev mode: Cache Vite module requests (/@fs/, /node_modules/.vite/, /src/)
// These are unbundled ES modules that Vite serves in development
registerRoute(
	({ url, request }) =>
		(request.destination === 'script' ||
			request.destination === 'style' ||
			url.pathname.endsWith('.js') ||
			url.pathname.endsWith('.ts') ||
			url.pathname.endsWith('.css')) &&
		(url.pathname.startsWith('/@') ||
			url.pathname.startsWith('/node_modules/') ||
			url.pathname.startsWith('/src/')),
	new StaleWhileRevalidate({
		cacheName: 'vite-dev-modules',
		plugins: [
			new CacheableResponsePlugin({ statuses: [0, 200] }),
			new ExpirationPlugin({ maxEntries: 500, maxAgeSeconds: 24 * 60 * 60 })
		]
	})
);

// ========================================================================
// DEBUG LOGGING - Fetch handler to trace cache hits/misses
// ========================================================================

self.addEventListener('fetch', (event) => {
	const url = new URL(event.request.url);

	// Only log relevant requests (skip noise like chrome-extension, data URIs)
	if (!url.protocol.startsWith('http')) return;

	// Skip API requests (handled by app layer, not SW)
	if (url.pathname.startsWith('/api/')) return;

	// Log navigation requests
	if (event.request.mode === 'navigate') {
		console.log(`[SW] Navigate: ${url.pathname}`);
		return;
	}

	// Log script/style requests (the ones that matter for offline navigation)
	if (
		event.request.destination === 'script' ||
		event.request.destination === 'style' ||
		url.pathname.endsWith('.js') ||
		url.pathname.endsWith('.ts') ||
		url.pathname.endsWith('.css')
	) {
		// Check if this request will be handled by a runtime cache
		const isImmutable = url.pathname.startsWith('/_app/immutable/');
		const isAppAsset = url.pathname.startsWith('/_app/') && !isImmutable;
		const isViteDev =
			url.pathname.startsWith('/@') ||
			url.pathname.startsWith('/node_modules/') ||
			url.pathname.startsWith('/src/');

		if (isImmutable || isAppAsset || isViteDev) {
			const cacheName = isImmutable
				? 'svelte-immutable-chunks'
				: isAppAsset
					? 'svelte-app-assets'
					: 'vite-dev-modules';
			// Async check — log whether it was a cache hit
			caches.open(cacheName).then((cache) =>
				cache.match(event.request).then((cached) => {
					const status = cached ? 'HIT' : 'MISS';
					const short =
						url.pathname.length > 60
							? '...' + url.pathname.slice(-57)
							: url.pathname;
					console.log(`[SW] ${status} [${cacheName}] ${short}`);
				})
			);
		}
	}
});

// ========================================================================
// SERVICE WORKER LIFECYCLE EVENTS
// ========================================================================

self.addEventListener('install', (event) => {
	console.log('[SW] Installing Service Worker...');
	// Warm the app shell (`/`) into the navigation cache so the very first cold
	// launch — e.g. an Android homescreen-shortcut start to start_url `/` before
	// any navigation has been cached — can serve the shell from the
	// handlerDidError fallback instead of showing a white screen. index.html is
	// not precached, so this network fetch is the only way
	// the shell reaches navigation-pages ahead of the first navigation. Best
	// effort: swallow failure (offline install) so it never blocks activation.
	event.waitUntil(
		fetch('/')
			.then(withoutRedirect)
			.then(async (response) => {
				if (!response.ok) throw new Error(`HTTP ${response.status}`);
				const cache = await caches.open('navigation-pages');
				await cache.put('/', response);
			})
			.catch((err) => console.warn('[SW] Shell warmup failed:', err))
	);
	// Skip waiting immediately so security/bug fixes reach users without delay
	self.skipWaiting();
});

self.addEventListener('activate', (event) => {
	console.log('[SW] Activating Service Worker...');
	// Log cache contents for debugging
	caches.keys().then((names) => {
		console.log(`[SW] Active caches: ${names.join(', ') || '(none)'}`);
		names.forEach((name) => {
			caches.open(name).then((cache) =>
				cache.keys().then((keys) => {
					console.log(`[SW] Cache "${name}": ${keys.length} entries`);
				})
			);
		});
	});
	// Take control of all clients immediately
	event.waitUntil(self.clients.claim());
});

// ========================================================================
// MESSAGE HANDLING - Communication with App
// ========================================================================

self.addEventListener('message', (event) => {
	// Only accept control messages from our own origin; reject cross-origin
	// senders (e.g. an embedded third-party frame) that could otherwise force
	// an early activation.
	if (event.origin && event.origin !== self.location.origin) return;
	if (event.data && event.data.type === 'SKIP_WAITING') {
		console.log(
			'[SW] Received SKIP_WAITING message - activating new Service Worker'
		);
		self.skipWaiting().then(() => {
			console.log(
				'[SW] skipWaiting() completed - new Service Worker will activate'
			);
		});
	}
});

// ========================================================================
// PUSH NOTIFICATION HANDLING
// ========================================================================

self.addEventListener('push', (event) => {
	if (!event.data) return;

	try {
		const data = event.data.json();
		const options: NotificationOptions = {
			body: data.body || '',
			icon: data.icon || '/favicon.png',
			badge: '/favicon.png',
			data: { url: data.url || '/' }
		};

		event.waitUntil(
			self.registration.showNotification(data.title || 'Savvy', options)
		);
	} catch {
		// Fallback for plain text push
		event.waitUntil(
			self.registration.showNotification('Savvy', {
				body: event.data.text(),
				icon: '/favicon.png'
			})
		);
	}
});

self.addEventListener('notificationclick', (event) => {
	event.notification.close();

	// Same-origin validation and the focus/navigate/openWindow decision live in
	// notification-click.ts so they can be unit tested (this module has
	// top-level side effects and is not importable from a test environment).
	event.waitUntil(
		handleNotificationClick(
			self.clients,
			event.notification.data?.url,
			self.location.origin
		)
	);
});

console.log(
	'[SW] Service Worker loaded - precache + runtime caching + push + debug logging'
);

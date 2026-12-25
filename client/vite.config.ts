import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	define: {
		__APP_VERSION__: JSON.stringify(process.env.npm_package_version || '1.8.1')
	},
	build: {
		chunkSizeWarningLimit: 1000,
		// Enable minification and tree-shaking optimizations
		minify: 'esbuild',
		// Reduce build time by disabling source maps in production
		sourcemap: false,
		// Target modern browsers for smaller output
		target: 'es2020'
	},
	// Include WASM files as assets (needed for barcode-detector WASM polyfill)
	assetsInclude: ['**/*.wasm'],
	optimizeDeps: {
		// Exclude WASM modules from optimization to preserve dynamic imports
		exclude: ['barcode-detector']
	},
	plugins: [
		tailwindcss(),
		sveltekit({
			preprocess: vitePreprocess(),
			adapter: adapter({
				pages: 'build',
				assets: 'build',
				fallback: 'index.html',
				precompress: false,
				strict: true
			}),
			// Deterministic per release (release-tool syncs package.json to the tag), so
			// the service worker only changes when the app does, not on every build.
			version: { name: process.env.npm_package_version },
			// Registered manually in #lib/pwa/register-sw.ts (availability check, update toast)
			serviceWorker: { register: false }
		})
	],
	server: {
		port: 5173,
		// Leading dot covers subdomains: dde >= v2.0.0-beta.2 serves git
		// worktrees on `<suffix>.savvy.test`.
		allowedHosts: ['.savvy.test'],
		proxy: {
			'/api': {
				target: 'http://api:8080', // Docker: api container on port 8080
				changeOrigin: true
			},
			'/auth': {
				target: 'http://api:8080', // OAuth routes
				changeOrigin: true
			},
			'/oauth': {
				target: 'http://api:8080', // Authorization server
				changeOrigin: true
			},
			'/mcp': {
				target: 'http://api:8080', // MCP endpoint
				changeOrigin: true
			},
			'/.well-known': {
				target: 'http://api:8080', // OAuth discovery metadata
				changeOrigin: true
			},
			'/health': {
				target: 'http://api:8080', // Health check
				changeOrigin: true
			},
			'/ready': {
				target: 'http://api:8080', // Readiness check
				changeOrigin: true
			},
			'/metrics': {
				target: 'http://api:8080', // Prometheus metrics
				changeOrigin: true
			}
		}
	}
});

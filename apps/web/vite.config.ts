import adapter from '@sveltejs/adapter-static';
import { sentrySvelteKit } from '@sentry/sveltekit/vite';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

const { VITE_SENTRY_DSN: dsn, VITE_SENTRY_RELEASE: release, SENTRY_AUTH_TOKEN: authToken } = process.env;

export default defineConfig({
	plugins: [
		sentrySvelteKit({
			org: 'matus-bursa',
			project: 'vyracom-frontend',
			authToken,
			release: { name: release || undefined },
			autoUploadSourceMaps: !!authToken,
			telemetry: false
		}),
		sveltekit({
			adapter: adapter({ fallback: '200.html' }),
			csp: {
				mode: 'hash',
				directives: {
					'default-src': ['self'],
					'script-src': ['self', 'wasm-unsafe-eval'],
					// SvelteKit's screen reader announcer uses a style attribute.
					'style-src': ['self', 'unsafe-inline'],
					'connect-src': ['self', ...(dsn ? [new URL(dsn).origin as `https://${string}.${string}`] : [])],
					'media-src': ['self', 'blob:'],
					'object-src': ['none'],
					'base-uri': ['none'],
					'form-action': ['self']
				}
			}
		})
	],
	// Inlined assets become data: URLs, which the policy above blocks.
	build: { assetsInlineLimit: 0 }
});

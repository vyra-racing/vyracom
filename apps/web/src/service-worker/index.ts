import { version } from '$app/env';
import { assets, immutable } from '$app/manifest';
import { self } from '$app/service-worker';

const cacheName = `vyracom-${version}`;
const files = new Set([...immutable, ...assets].map(({ path }) => new URL(path, self.location.origin).pathname));

self.addEventListener('install', (event) => {
	event.waitUntil(caches.open(cacheName).then((cache) => cache.addAll(['/', ...files])));
});

// The start page sends this when no ride is running. Until then the old version stays in charge.
self.addEventListener('message', (event) => {
	if (event.data === 'activate') void self.skipWaiting();
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		caches.keys().then((names) => Promise.all(names.filter((name) => name !== cacheName).map((name) => caches.delete(name))))
	);
});

self.addEventListener('fetch', (event) => {
	const url = new URL(event.request.url);
	if (event.request.method !== 'GET' || url.origin !== self.location.origin) return;
	if (files.has(url.pathname)) {
		event.respondWith(caches.match(event.request).then((hit) => hit ?? fetch(event.request)));
	} else if (event.request.mode === 'navigate') {
		event.respondWith(fetch(event.request).catch(async () => (await caches.match('/')) ?? Response.error()));
	}
	// Everything else, including every API response, always goes to the network and is never cached.
});

import { version } from '$app/env';
import { assets as files, immutable } from '$app/manifest';

const worker = self as unknown as ServiceWorkerGlobalScope;
const key = 'gleanleaf-' + version;
const assets = new Set(['/', ...[...immutable, ...files].map(file => '/' + file.path)]);

worker.addEventListener('install', event => {
  event.waitUntil(caches.open(key).then(cache => cache.addAll([...assets])));
});
worker.addEventListener('activate', event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(
    keys.filter(k => k.startsWith('gleanleaf-') && k !== key).map(k => caches.delete(k))
  )));
});
worker.addEventListener('fetch', event => {
  const { request } = event;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== worker.location.origin ||
      !assets.has(url.pathname) || url.search || request.headers.has('authorization')) return;
  event.respondWith(caches.open(key).then(async cache =>
    (await cache.match(url.pathname)) ?? fetch(request)
  ));
});

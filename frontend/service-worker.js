const CACHE_NAME = 'program-checker-swr-v2';
const urlsToCache = [
    '/',
    '/index.html',
    '/manifest.json',
    '/icon.svg',
    '/icon-192.png',
    '/icon-512.png'
];

self.addEventListener('install', event => {
    self.skipWaiting(); // 強制讓新的 Service Worker 立即進入 active 狀態
    event.waitUntil(
        caches.open(CACHE_NAME)
            .then(cache => cache.addAll(urlsToCache))
    );
});

self.addEventListener('activate', event => {
    // 清除舊版本的快取，確保使用者取得最新檔案
    event.waitUntil(
        caches.keys().then(cacheNames => {
            return Promise.all(
                cacheNames.map(cacheName => {
                    if (cacheName !== CACHE_NAME) {
                        return caches.delete(cacheName);
                    }
                })
            );
        }).then(() => self.clients.claim()) // 立即接管頁面控制權
    );
});

self.addEventListener('fetch', event => {
    const req = event.request;
    const url = new URL(req.url);

    // Never cache non-GET requests, API calls, or Vite dev modules (prevents stale UI/data)
    if (
        req.method !== 'GET' ||
        url.pathname.startsWith('/api/') ||
        url.pathname.startsWith('/@') ||
        url.pathname.startsWith('/src/') ||
        url.pathname.startsWith('/node_modules/')
    ) {
        return;
    }

    // Stale-While-Revalidate strategy for static shell assets
    event.respondWith(
        caches.match(req)
            .then(cachedResponse => {
                const fetchPromise = fetch(req).then(networkResponse => {
                    if (networkResponse && networkResponse.ok && networkResponse.type === 'basic') {
                        const responseToCache = networkResponse.clone();
                        caches.open(CACHE_NAME).then(cache => cache.put(req, responseToCache));
                    }
                    return networkResponse;
                });
                return cachedResponse || fetchPromise;
            })
    );
});
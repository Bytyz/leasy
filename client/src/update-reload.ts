// Force-reload helpers for an outdated client: clear Cache Storage and any
// service worker, then navigate to a cache-busted URL so the browser fetches a
// fresh document instead of serving a cached old build.

export const RELOAD_DELAY_MS = 1000;

/** Adds a unique query parameter while preserving the existing URL and hash. */
export function cacheBustedUrl(href: string, stamp: number): string {
  const url = new URL(href);
  url.searchParams.set('_reload', String(stamp));
  return url.toString();
}

export async function clearBrowserCaches(): Promise<void> {
  const tasks: Promise<unknown>[] = [];
  try {
    if (typeof caches !== 'undefined') {
      tasks.push(caches.keys().then((keys) => Promise.all(keys.map((key) => caches.delete(key)))));
    }
  } catch {
    // Cache Storage can be unavailable in private or older contexts.
  }
  try {
    if (typeof navigator !== 'undefined' && 'serviceWorker' in navigator) {
      tasks.push(
        navigator.serviceWorker
          .getRegistrations()
          .then((registrations) => Promise.all(registrations.map((registration) => registration.unregister()))),
      );
    }
  } catch {
    // Service workers may be unavailable; the cache-busted reload still runs.
  }
  await Promise.allSettled(tasks);
}

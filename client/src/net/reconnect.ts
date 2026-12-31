// Reconnect schedule after a dropped connection.
//
// A dropped snake stays in the arena for 5 seconds, so the first three
// attempts come fast enough to resume it. The later ones outlast a server
// restart or a short network outage (about 26 seconds in total). Random
// spread keeps a thousand clients dropped at the same moment from coming back
// at the same moment.

const RECONNECT_DELAYS_MS = [300, 1000, 2500, 4000, 5000, 6000, 7000];
const JITTER = 0.2;
// After an announced restart the snakes are gone and the server needs a
// moment: no reason to hurry, a good reason to spread out.
const RESTART_MIN_MS = 500;
const RESTART_SPREAD_MS = 2500;

/** A session this long counts as established: the next drop starts over. */
export const STABLE_SESSION_MS = 10_000;

/** Delay before reconnect attempt 0, 1, ...; null when out of attempts. */
export function reconnectDelay(attempt: number, serverRestart: boolean, random: () => number = Math.random): number | null {
  if (attempt >= RECONNECT_DELAYS_MS.length) return null;
  if (serverRestart && attempt === 0) return RESTART_MIN_MS + RESTART_SPREAD_MS * random();
  return RECONNECT_DELAYS_MS[attempt] * (1 - JITTER + 2 * JITTER * random());
}

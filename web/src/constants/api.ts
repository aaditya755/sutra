// The console is served by the sutra binary on the same origin as the API.
// The API is called under the console's own path (/sutra-con/api/v1), so a gateway
// only needs to route one prefix to Sutra. In dev, Vite forwards it (see vite.config.ts).
export const API_BASE_URL = `${import.meta.env.BASE_URL}api/v1`;

export const STORAGE_KEYS = {
  apiKey: "sutra-console-api-key",
  namespace: "sutra-console-namespace",
} as const;

/** How often live pages refresh. */
export const REFRESH_MS = {
  overview: 10_000,
  overviewStats: 20_000,
  overviewActivity: 30_000,
  list: 15_000,
  openRun: 5_000,
} as const;

# Sutra console

The web UI for Sutra: watch workflow runs, read their timelines, send signals, cancel or
terminate runs, manage schedules, queue limits, concurrency groups, retention and API keys.

It is built exactly like `../../other-project/other-console`: React 18 + Vite + TypeScript +
Tailwind v4 + shadcn/ui (new-york, neutral) + Radix + TanStack Query + react-router v7 +
lucide-react + sonner + react-hook-form + zod, with the same `src/` layout.

## Run in dev

1. Start the Sutra stack from the repo root (Postgres + fake GCS + sutra server on `:7233`):

   ```
   make dev
   ```

2. Start the console:

   ```
   cd web
   npm install
   npm run dev
   ```

3. Open http://localhost:5174/sutra-con/ for the public landing page. Choose **Open console**
   and paste an API key (the bootstrap key works). With auth off, console login is skipped.
   The public guide is at `/sutra-con/guide`; it needs no API connection.

Vite forwards every `/sutra-con/api/...` request to `http://localhost:7233` unchanged. To point at
another server, set `SUTRA_API_ORIGIN`, for example `SUTRA_API_ORIGIN=http://10.0.0.5:7233 npm run dev`.

## Build and how it is served

```
make web            # from the repo root, or: cd web && npm ci && npm run build
```

The output goes to `web/dist`. The `sutra` binary serves it at `/sutra-con/` on the same origin as
the API (`/sutra-con/api/v1`), so no CORS or proxy is needed in production. The app is built with
`base: "/sutra-con/"`, so the server must:

- serve files from `dist` under `/sutra-con/` (for example `/sutra-con/assets/index-*.js`), and
- return `dist/index.html` for any other `/sutra-con/...` path (the app does its own routing,
  e.g. `/sutra-con/console/workflows/order-42`).

## How it talks to the API

- Login asks for an API key and keeps it in `sessionStorage` (gone when the tab closes).
  Every request sends `Authorization: Bearer <key>`. Any 401 goes back to the login page.
- After login it calls `GET /sutra-con/api/v1/whoami`. `auth_off: true` skips login.
- Namespace: a key bound to one namespace is fixed to it. A key with namespace `*` gets a
  picker in the sidebar (filled from `GET /sutra-con/api/v1/namespaces`); the choice is kept in
  `localStorage`. All other calls go to `/sutra-con/api/v1/namespaces/{ns}/...`.
- Roles decide which buttons show (the server still checks every call). The map lives in
  `src/feature/auth/permissions.ts`:
  - `admin`: everything, including cancel/terminate/retry, queue and group limits, Settings.
  - `client`: start workflows, send signals, cancel/terminate runs, manage schedules.
  - `worker`: read only.
- Errors come back as `{code, message}`; the message is shown in a toast.

## Pages

| Page | Path |
| --- | --- |
| Public landing page (animated thread, crash simulation, name, features, Go sample) | `/sutra-con/` |
| Public console guide | `/sutra-con/guide` |
| Overview (stats, queue health, concurrency groups, recent failures; stats refresh every 20s) | `/sutra-con/console` |
| Workflows (filters, start dialog) | `/sutra-con/console/workflows` |
| Workflow detail (timeline, input/result/state, signals, runs, archived) | `/sutra-con/console/workflows/:id?run_id=` |
| Schedules list / new / detail / edit | `/sutra-con/console/schedules`, `/sutra-con/console/schedules/new`, `/sutra-con/console/schedules/:id`, `/sutra-con/console/schedules/:id/edit` |
| Workers with current task assignments | `/sutra-con/console/workers` |
| Queues & limits | `/sutra-con/console/queues` |
| Settings (retention, API keys; admin only) | `/sutra-con/console/settings` |

## Checks

```
npx tsc -b       # type check
npm run build    # type check + production build into dist/
```

## Design and motion

The saffron thread on indigo represents the Sanskrit name सूत्र (thread): saved steps
stay connected across a worker failure. Light and dark console themes share this brand.
The public landing page is always dark on purpose. All fonts are bundled locally.

**Logo.** `src/components/brand/Logo.tsx`: one saffron thread rising through three
beads (saved steps) on an indigo tile. `variant="mono"` draws it in `currentColor`;
`small` thickens it for 16-20px. `public/favicon.svg` is a static copy of the small
tile; change both together. Used by the landing nav and footer, login, sidebar and topbar.

**Libraries.** GSAP (`gsap`, `@gsap/react`; ScrollTrigger, DrawSVG, MotionPath,
registered in `src/feature/landing/gsap.ts`) drives the hero diagram, the
architecture traces and the scroll reveals. Motion (`motion/react`, through
`LazyMotion` + `m`) handles buttons, hovers and panel transitions. Both load only in
the lazy `LandingPage` chunk; the console never downloads them.

**Hero.** `HeroFlow.tsx` + `flowGeometry.ts` draw the real architecture: your
services (Go SDK / HTTP) -> Sutra server (2 replicas) with Postgres (journal, tasks,
timers) and GCS (payloads, archive) -> a worker pool that long-polls. One order's
thread runs to worker-2, worker-2 crashes, its lease expires and worker-3 continues
from the last saved step. Phones (under 640px) get a vertical layout. The loop has a
Pause button and stops when scrolled off screen.

**Reduced motion.** With `prefers-reduced-motion: reduce` the hero shows its finished
frame (worker-2 crashed, worker-3 done, all steps saved), scroll reveals are off and
Motion effects are instant. The crash demo runs only after Play and never calls the
backend; it retries interrupted work after a simulated three-second lease. Real
external effects must be idempotent because an activity can repeat.

**Guarantees.** `Guarantees.tsx` lists what Sutra promises and which test proves it,
from `docs/ARCHITECTURE.md` section 10, `docs/concepts/` and `docs/testing/results/`
(e2e: 36/36 in `test/e2e/last-run.log`; load: `2026-11-17-load-phase3.md`). The
"Tested" numbers are labelled as measured on a laptop in Docker. Update this file
when those results change.

Old `/sutra-con/workflows/...`, `/sutra-con/schedules/...`, `/sutra-con/queues` and `/sutra-con/settings` links
redirect under `/sutra-con/console`, preserving queries and fragments. Console pages require
a reachable API; failed reads show retry controls and 401 responses return to login.
The landing page and guide remain readable without a server connection.

The saved theme is applied before first paint by `public/theme.js` (no inline script).
`index.html` loads it as `/theme.js`; Vite adds the `/sutra-con/` base in both dev and build.

Screenshots: `screenshots/landing-hero.png`, `landing-phone.png`, (These older screenshots were removed on 2026-11-27; current ones are in `web/screenshots/diagnostics/`, `workflow-ops/` and `search-bulk/`.)
`landing-guarantees.png`, `landing-demo.png`, `logo.png` and others in that folder.

## Interactive product overview

The public landing page has three explorable sections (plus the guarantees table at `#guarantees`):

- `#how`: all four steps at once (start once, workers pull, every step is saved,
  crash → continue), each with a real line of code or SQL from the server. A small
  diagram beside them highlights the step in view (GSAP ScrollTrigger).
- `#demo` (Workflow lab, under 450px tall on a laptop): Start order, crash the worker
  while a step runs, wait for the simulated lease to expire, start worker-2. The one
  primary button always offers the next action (Send approve, Skip 3 days, Run again).
  A status line tells the recovery story; the Postgres journal shows saved rows and
  the counters (saved, crashes, saved steps re-run). It makes no API calls and never
  charges, ships or creates a real workflow.
- `#architecture`: select any of six components to inspect it. Choose task execution,
  crash recovery or large payload storage, then use Next hop to trace the path.
  On phones the controls become a component grid with the same inspector and trace.

Motion handles chapter/inspector transitions and lab progress. GSAP with `useGSAP`
handles the hero and scoped SVG path timelines, with `revertOnUpdate` and automatic
cleanup. Both respect reduced motion. The libraries remain in the lazy landing route.
The official Motion skill and GSAP core, React and timeline skills guided the work.

Run `npm test` on Node 24 (or Node 22.18+) for the browser model's recovery, waits,
pause and reset invariants. These tests exercise the teaching simulation, not the
server's execution guarantees. An activity whose result was not committed can retry;
the inspector shows a stable illustrative idempotency key for that reason.

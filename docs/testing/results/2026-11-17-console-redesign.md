# Console redesign verification — 2026-11-17

The previous provider session stopped during the redesign. Continued the saved source,
finished the public guide, hero pause, accessibility landmark and execution-guarantee
copy, and rebuilt the local Docker image. Both server replicas are healthy and serve
the new landing page at http://localhost:7233/ui/.

## Checks passed

- `npm run build` in `web/`: TypeScript and Vite production build.
- `go test ./internal/ui`: public routes respond and the CSP permits bundled fonts
  while keeping scripts restricted to same-origin resources.
- Docker image build and `docker compose ... up -d --no-build --wait`.
- Real local API, admin key, namespace `demo`: login and namespace switching.
- Overview, workflows, schedules, queues, settings and workflow timeline at 1440px
  in light and dark themes, with no error alerts or document horizontal overflow.
- Overview, workflow list/detail, schedule list/create/detail, queues, settings,
  landing and guide at 390px: no document horizontal overflow. Mobile navigation
  opens with namespace, theme, sign-out and page controls.
- Crash simulation: Play, crash during Reserve stock, three-second lease expiry,
  worker-b takeover, six completed journal entries, saved Charge result retained.
- Reduced-motion media emulation: static completed hero, all four beads saved.
- Production deep links: `/ui/workflows/order-1001?view=history#timeline` redirects
  to `/ui/console/workflows/order-1001?view=history#timeline`.
- Public guide and landing load from the embedded Docker build. The inline theme
  script was moved to `/ui/theme.js`; data fonts are allowed by `font-src`.

Screenshots are in `web/screenshots/`: landing desktop/mobile, overview light/dark, (These older screenshots were removed on 2026-11-27; current ones are in `web/screenshots/diagnostics/`, `workflow-ops/` and `search-bulk/`.)
timeline light/dark/mobile and completed crash demo on mobile.

The landing animation library remains in its lazy route chunk (about 215 KB raw).
The main app chunk is about 220 KB raw. These frontend changes do not change engine
execution behavior; the backend load and end-to-end suites were not rerun in this
continuation. Historical backend results remain in their separate reports.

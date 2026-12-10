# Overview desktop checks · 2026-12-10

## Result

Pass. `npm ci`, all 25 console tests, the TypeScript/Vite build, and the production Docker image succeeded.

Playwright Chromium at 1440×900 against a disposable Sutra/Postgres instance verified:

- Two seeded failures that started and failed in opposite order are displayed newest first.
- The failed-list link requests `closed_desc`.
- A real two-row quiet queue table measures 138px.
- A mocked nine-queue table caps at 288px. Scrolling and **Next** pagination work.
- Quiet and busy desktop screenshots were visually reviewed.

## Dev rollout verification

On `https://sutra.example.com GKE reported 2/2 pods updated and ready on image `ada7e8b4c2e7a7e7226d9ff2deb89bca55172d00`. The public root and console returned HTTP 200. An unauthenticated `whoami` request returned HTTP 401. Deployed console assets matched the locally verified build.

Chromium at 1440×900 used the deployed assets with mocked quiet and busy API data. It confirmed `status=FAILED&order=closed_desc&limit=5`, the same ordering through the failed-runs link, a 138px quiet two-row table, and a busy table capped at 288px with **Next** working.

# Overview desktop checks · 2026-12-10

## Result

Pass. `npm ci`, all 25 console tests, the TypeScript/Vite build, and the production Docker image succeeded.

Playwright Chromium at 1440×900 against a disposable Sutra/Postgres instance verified:

- Two seeded failures that started and failed in opposite order are displayed newest first.
- The failed-list link requests `closed_desc`.
- A real two-row quiet queue table measures 138px.
- A mocked nine-queue table caps at 288px; scrolling and **Next** pagination work.
- Quiet and busy desktop screenshots were visually reviewed.

No deployment or commit was made.

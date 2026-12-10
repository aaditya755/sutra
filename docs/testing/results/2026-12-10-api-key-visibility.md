# API-key visibility · 2026-12-10

## Result

Pass. `npm ci` from the lockfile, all 25 console tests, the TypeScript/Vite build, and the production Docker image succeeded.

Chromium/Playwright against a disposable Sutra container and PostgreSQL verified:

- Active rows stay visible when revoked rows are hidden. The checkbox works by keyboard and by clicking its label.
- The **Revoke** action appears on active rows only.
- Revoking the last active key and revealing revoked keys shows both retained records.
- Reloading resets the checkbox preference.
- An entirely empty mocked state still shows the create action.
- Both header controls fit on mobile. The dark layout was checked at desktop and mobile widths.

All key changes used disposable local test records.

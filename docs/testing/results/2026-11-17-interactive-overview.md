# Interactive overview verification — 2026-11-17

Expanded the public landing page, keeping backend execution and console routes unchanged.

## Validation

- `npm run build` in web: TypeScript and Vite passed. Motion and GSAP are in the
  lazy landing route (about 305 KB raw); main application remains about 220 KB raw.
- `npm test` in web: five simulation invariant tests passed. They cover committed
  results surviving a crash, lease fencing before replacement, interrupted retries,
  explicit approval/timer waits, pause, reset and out-of-order input guards.
- `go test ./internal/ui` passed.
- Docker image built and both local replicas restarted with `--wait`, healthy.
- Browser execution: crash during Reserve stock after saving Charge card; wait for
  lease expiry; start replacement; payment stays at attempt 1 and stock becomes
  attempt 2. Send approval, advance 3 days, finish with five saved results.
- Public production build at localhost:7233/ui/: complete an order at 4x with manual
  approval and timer advancement, five saved results, no console errors.
- All four journey chapters, six architecture components, flow selectors and Next
  hop exercised in the browser. Large-payload trace selects the server after its
  first hop and updates the caption/inspector.
- At 390px the journey, workflow lab and architecture fit with document scrollWidth
  equal to innerWidth. Screenshots inspected at desktop and phone widths. (These older screenshots were removed on 2026-11-27; current ones are in `web/screenshots/diagnostics/`, `workflow-ops/` and `search-bulk/`.)
- Reduced-motion browser emulation, followed by page reload: all GSAP trace paths
  are fully drawn (strokeDashoffset 0), keeping the explanation usable without motion.

## Interaction model

This is a browser-only simulation. It never calls real payment services or changes
real workflow state. Approval and the three-day clock advance are explicit actions.
Workers are free during signal/timer waits. A replacement can claim interrupted
work only after the simulated lease expires. Saved results are reused; external
side effects still require idempotency keys in a real application.

The architecture explorer is based on docs/ARCHITECTURE.md. Worker communication
passes through the server API; the drawing does not introduce a direct worker/DB
connection. GCS holds large blobs/archives; Postgres holds workflow state and references.

## Animation sources

Installed and read the official skill from motion.dev, and GreenSock's gsap-core,
gsap-react and gsap-timeline skills. GSAP uses scoped useGSAP with revertOnUpdate
and automatic cleanup for path timelines. Motion handles state transitions and
progress on different DOM nodes. Reduced motion is supported by both.

Screenshots: web/screenshots/how-interactive-{desktop,mobile}.png,
demo-interactive-{desktop,mobile}.png and architecture-interactive-{desktop,mobile}.png.
The backend load/e2e suites were not rerun for these browser-only changes.

## Second design pass: explain execution and recovery

Replaced the abstract hero bead loop with a five-chapter story. It separates worker execution from the Postgres journal and shows a committed payment being reused after a crash. Chapters can be selected directly; playback pauses and resumes using a scoped GSAP timeline. Motion animates worker replacement on separate elements. Reduced-motion users get a static completed overview with selectable chapters.

The lab now always shows the newest six execution events below the inspector, with full recent history still available in the Event log tab. Replacement runs through claiming a new lease, reading history and reusing saved results before dispatching the reducer's replacement action. Reset cancels pending recovery timers. Lease expiry now creates an explicit event.

Architecture now provides a playable, stoppable tour and selectable individual hops. Only the current exchange is highlighted, with a moving SVG packet. Worker-to-database interactions remain mediated by the server. Component selection remains independent of tour playback.

Research used the repository's `docs/architecture.html`, `internal/engine/tasks.go`, `internal/engine/background.go`, and `sdk/worker.go` to check journal replay, leases and fencing. Animation implementation follows the official GSAP React lifecycle and Motion presence guidance:
- https://gsap.com/resources/React/
- https://motion.dev/docs/react-animate-presence
- Local official gsap-react, gsap-timeline and motion skill guidance.

Validation: production frontend build, five reducer tests and `go test ./internal/ui` passed. Browser run crashed stock reservation after payment was saved, recovered on worker-2, confirmed payment attempt 1 and stock attempt 2, then completed approval, timer and shipping. Persistent logs included crash, lease expiry and replay; browser console had no errors. Phone layout checked at 390px with no horizontal overflow.

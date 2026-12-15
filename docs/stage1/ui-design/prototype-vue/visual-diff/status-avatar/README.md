# Status icons + secretary avatar — verification evidence

Scope: `src/components/Icon.vue`, `src/components/ui/Avatar.vue`, `src/components/leader/AgentRow.vue`,
`src/components/Onboarding.vue` (minimal secretary-preview edit, approved by lead), new
`src/assets/avatars/jelly-secretary.svg`. No `src/styles/app.css` edits.

## What changed

- **Leader rows**: the `● idle` dot + text is replaced by a single 15px status icon in the shared
  `AgentRow.vue` (so `SecretaryRow` gets it automatically). No visible text label; the row
  `aria-label` still contains the presence, the icon wrapper carries a `title` tooltip, and both the
  wrapper and the SVG are `aria-hidden="true"`.
  - `idle` → `status-idle` (coffee cup), `--green`
  - `working` → `status-working` (bolt), `--copper`
  - `meeting` → `status-meeting` (two people), `--amber`
  - `stopped` → `status-stopped` (stop square in ring), `--muted`
  - Wrapper exposes `data-presence` and `data-status-icon` for tests.
  - Room header / topbar status text untouched.
- **Secretary avatar**: new `src/assets/avatars/jelly-secretary.svg` — indigo jelly (`#5a6ea8`) with
  square glasses, light eyes, and a gold star; same 14×14 pixel grid / 64px canvas as the other
  jellies. `Avatar.vue` resolves `seed === 'secretary'` (plus `Old Humpy` / `Secretary` when there is
  no seed, or when a caller passes the name as both seed and name) to this asset before the hash
  pool, so leaders can never resolve to it. Removed the old per-instance `assigned` / `used` hash
  bookkeeping (it was declared inside `<script setup>`, so it never deduplicated across Avatar
  instances) — leader hashing is now deterministic.
- **Onboarding**: step 06 preview now uses `<Avatar :name="secretaryName || DEFAULT_SECRETARY_NAME" seed="secretary" />`
  (keeps the 38px `.ob-preview-agent .avatar` box); the old `S` placeholder is gone.

## Checks

- `cd docs/stage1/ui-design/prototype-vue && npm run check`:
  - spacing audit passed
  - `vue-tsc --noEmit` + `vite build` passed (180 modules, built in ~0.5s)
- Playwright audit (1440×1000 + 390×844, light + dark, 47/47 assertions, 0 page errors):
  - 5 list rows render; default list has idle ×2, working ×2, meeting ×1 with 3 distinct icon
    names/colours; `stopped` verified after stopping the secretary in Settings → Secretary.
  - No presence text in row `innerText`; no `.leader-presence .dot`; wrapper and svg `aria-hidden`;
    row `aria-label` contains the presence (e.g. `Old Humpy · secretary · idle · …`); tooltip
    `状态：空闲` etc.
  - All five list avatars are distinct; secretary decodes to the new `jelly-secretary` asset and
    no leader does. Same for meeting page, site panel, boss room messages + typing, settings
    identity, onboarding preview, and mobile contextbar.
  - No horizontal overflow and status icons stay inside the row at 1440 and 390.
  - Light status colours: idle `rgb(44,106,79)`, working `rgb(160,78,44)`, meeting
    `rgb(138,97,24)`, stopped `rgb(110,106,98)`; dark tokens are distinct too.
  - Accessible-name spot check: `getByRole('button', { name: /idle/ })` matches the 2 idle rows,
    `working` 2, `meeting` 1 (icon itself is not announced).
- Extra spot checks: 390 secretary route contextbar + message avatars use the secretary asset;
  meeting list secretary avatars use it; no leader avatar does.

## Evidence files

| File | Shows |
|---|---|
| `01-1440-leaders.png` | Desktop list + room; icon-only status, no dot+text, indigo secretary avatar |
| `02-1440-leaders-index@2x.png` | Close-up of the five rows incl. idle cup / working bolt / meeting people |
| `03-390-leaders.png` | Mobile leader list (390) — rows, icons, unique secretary avatar |
| `04-1440-leaders-stopped.png` | `stopped` state after stopping secretary (stop-ring icon, muted) |
| `05-1440-boss-room-typing.png` | Boss room header, messages and typing all use the secretary avatar |
| `06-1440-onboarding-secretary.png` | Onboarding step 06 secretary preview uses the avatar (38px) |
| `07-1440-site-panel.png` | Site panel secretary + leader avatars |
| `08-390-secretary.png` | Mobile secretary contextbar + messages use the secretary avatar |
| `09-1440-leaders-dark.png` | Dark theme icons/avatar |
| `audit-report.json` / `audit-run.log` | Full 47/47 Playwright assertions |
| `a11y-run.log` | Row accessible names keep the presence; tooltip; 5/5 icons aria-hidden |

Reproduce: serve the prototype at `http://127.0.0.1:5199` (port used during verification) and run
`node audit.cjs` (Playwright is resolved from `test/e2e/node_modules`) / `node a11y.cjs`.

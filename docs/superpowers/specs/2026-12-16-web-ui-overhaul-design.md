# Web UI overhaul: fast, keyboard-first, accessible

_16 Dec 2026. Replaces the web half of `2026-12-15-ui-help-ux-design.md`; the CLI and TUI parts of that spec stand._

## Why

The web UI worked, but it fought the user:

- Every live event re-fetched up to eleven endpoints and rebuilt every view with `replaceChildren`, so focus,
  scroll position and anything half-typed were lost each time the daemon spoke.
- Cards were clickable `<li>`s. A keyboard could not open a task, move it or act on it. The detail drawer was not a
  dialog: no focus trap, no focus return.
- Keyboard support was `/`, `?`, the view numbers and `Esc`. The TUI, the "main interface", has a full keymap the web
  UI ignored.
- `window.confirm` in places, an inline `style` attribute that the page's own CSP blocks (the churn bars never drew),
  and a 320 ms artificial delay on every load.

## Principles

1. **Fast is a feature.** One request (`GET /v1/snapshot`) per refresh, coalesced. Rendering is a diff, not a rebuild:
   focus, selection, scroll and inputs survive live updates. No artificial delays, no web fonts, no build step.
2. **The keyboard is the primary input.** The web keymap is the TUI keymap. Every action has a key, and every key is
   listed in `?`, generated from the same table that dispatches it, so the help can never drift.
3. **Accessible by construction.** Real buttons, roving `tabindex` on lists, `role="dialog"` with focus trap and
   return, a polite live region announcing what happened, visible focus rings, `prefers-reduced-motion` and
   `prefers-color-scheme` respected, colour never the only signal (every state keeps its glyph).
4. **Minimal and calm.** One accent colour, hairline borders, no shadows except on overlays, state colours from the
   plan (green moving, amber needs you, blue going cold, grey parked). Nothing red, nothing "overdue".
5. **No new product features.** The UI only exposes what the API already does. The two additions are interaction
   affordances the plan already describes: drag between columns (KB-1) and parking with a return date (lifecycle).

## Shape

Five static files, embedded, `default-src 'self'`:

| File | What |
| --- | --- |
| `index.html` | The shell: skip link, app root, live region, module script |
| `dom.js` | `h()` and a keyed patcher (about 150 lines) |
| `lib.js` | Pure helpers: paths, grouping, ages, fuzzy matching, key names, board moves, recap Markdown. Unit-tested with `node --test` |
| `app.js` | State, data, keymap, views |
| `app.css` | Tokens, light and dark, components |

### Data

- `refresh()` fetches `/v1/snapshot?space=&parked=` and re-renders. Live events coalesce into one refresh at most
  every 150 ms.
- Views that need more ask for it when shown: Plans (`/v1/graph`), Recap (`/v1/recap`), Settings (`/v1/config`,
  `/v1/debug`), the detail sheet (`/v1/items/{id}`, `/resume`), search (`/v1/search`).
- Items are addressed by full id, never short id, so an ambiguous short id can't fail a click.
- `item.started`, `item.finished` and `item.swept` show one toast with **Undo**; `item.returned` shows a calm notice.

### Keymap (shared with the TUI)

| Keys | Where | Does |
| --- | --- | --- |
| `⌘K` / `Ctrl+K`, `/` | anywhere | Command palette: go to, act, find any item |
| `1`–`6`, `,` | anywhere | Board, Plans, Notes, Loose ends, Noticed, Recap; Settings |
| `a`, `c` | anywhere | Add a task, capture a note |
| `s`, `P` | anywhere | Next space, show or hide parked |
| `n` | anywhere | Answer the nudge |
| `?`, `Esc` | anywhere | Keys, close |
| `h j k l`, arrows | lists | Move the selection |
| `Enter`, `o` | lists | Open (Noticed: keep) |
| `>` `<` | board | Move right or left |
| `!` `z` `D` `t` `u` `b` `r` `e` `y` | board, sheet | Needs you, park, drop, pin to Today, undo Herd's move, time box, resume, edit, copy plan |
| `x`, `p`, `f`, `e` | lists | Dismiss/clear, make task, file under, rename |

### Layout

- **Top bar:** wordmark and live dot, view tabs with counts, a palette trigger that doubles as search, time box pill,
  space switcher.
- **Board:** Today strip, three columns grouped by project, cards on one line (glyph, title, branch, age). A rail on
  wide screens holds only what needs you now: the nudge, conflicts, drift, this week. On a phone, one column with
  tabs and swipe.
- **Detail sheet:** right-hand dialog with actions, where-you-got-to, resume (commits, changes), body, notes.
- **Other views:** one consistent grouped list component with the same selection and keys.

## Testing

- `lib.js`: `node --test` unit tests, run from `go test ./internal/web/` when Node is installed (skipped otherwise).
- `internal/web`: Go tests for serving, CSP-safety (no inline scripts, styles or `style=` attributes) and that every
  endpoint the page calls exists on the API server.
- Browser: a Chrome-driven test module in `test/browser` (own `go.mod`, `task test:browser`) that boots a real daemon
  on a temp home and drives the board, palette, sheet and keymap with the keyboard alone.

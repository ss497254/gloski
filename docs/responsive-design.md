# Responsive Design Patterns

Guidelines for keeping the Gloski dashboard usable across phones, tablets and
desktops. Concrete CSS classes and component names are recorded in
[implementation-notes.md](implementation-notes.md) so this page stays about
design.

## Breakpoints

The dashboard is mobile-first: base styles target phones, and larger breakpoints
add complexity.

| Breakpoint | Min width | Typical devices |
|---|---|---|
| base | 0px | Phones |
| `sm` | 640px | Large phones |
| `md` | 768px | Tablets |
| `lg` | 1024px | Laptops |
| `xl` | 1280px | Desktops |

`md` is the primary switch point: most layouts change from stacked to side by
side there.

## Layout patterns

- **Spacing and type:** start compact on phones and step up padding, gaps and
  heading size at the primary breakpoint.
- **Navigation:** below `md`, the sidebar becomes a slide-over drawer opened
  from a compact header; it closes on route change or Escape.
- **Page structure:** titles and actions wrap on narrow screens and sit inline
  on desktop. Text truncates or clamps rather than pushing a page sideways.
- **Two-panel views:** on phones, switch between list and detail with a back
  button instead of squeezing both panels together.
- **Action labels:** secondary labels on toolbar buttons may hide on phones,
  leaving an icon with an accessible label; the full text returns on desktop.
- **Device workspace:** tabs stay in a single horizontally scrolling row, and
  the active tab scrolls into view; labels are never truncated or wrapped onto
  a second row.
- **Cards:** stack action buttons under text on phones, then switch to a row
  when space allows.
- **Tables:** scroll inside a bounded container with sticky headers rather than
  clipping cell content.
- **Tap targets:** small marks that are also buttons grow on touch screens;
  touch-only controls appear by pointer type, not by width.

## Phone pitfalls

- Use the dynamic viewport unit for full-height layouts so the browser's
  address bar does not hide the bottom of the app; let the layout shrink when
  the on-screen keyboard opens.
- Keep form controls at a readable size on phones; small focused fields make
  mobile Safari zoom the page.

## Checklist for new pages

- Uses the standard page layout with a responsive header and action bar
- Mobile-first spacing, typography and stacking
- Fixed-width panels expand to full width on phones
- Two-panel views support list/detail switching
- Text truncates or wraps without horizontal page overflow
- Wide tables scroll inside a bounded container with sticky headers
- Interactive marks have comfortable touch targets

## Testing

Check layouts at roughly 375px (small phone), 430px (large phone), 768px
(tablet), 1024px (small laptop) and 1440px (desktop). The automated UI check
walks every page at desktop and phone size in a headless browser and fails on
errors, unknown API routes or layout overflow.

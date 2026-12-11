# savvy: shared design theme

**Date**: 2026-12-11
**Status**: approved, in implementation

## Goal

savvy imports the shared theme `sbaerlocher/design` (tag `v0.5.0`) and looks the
same as before. The only visible changes allowed are the two the theme brings
deliberately:

- `btn-danger`: `red-600`/`red-700` becomes `danger-600`/`danger-800`.
- Focus ring only on `:focus-visible`, not on every `:focus`.

## Non-goals

- No dark mode. savvy opts out with `data-theme="light"` on `<html>`; without it
  `ConfirmModal.svelte` (`dark:bg-text-strong`) would flip.
- No markup changes to the new theme building blocks (`page`, `panel`, `chip` …).

## Approach

### Tokens (`client/src/tokens.css`)

Light tokens that `theme.css` defines with the same value are deleted from
`tokens.css`, `--font-sans` included. A token with a different value stays and
is reported. These stay because only savvy has them:

- `--text-screen-title`, `--text-code`
- `--color-ground-active`, `--color-paper`, `--color-surface-3`,
  `--color-accent-850`, `--color-merchant-default`, `--color-warn-alt`,
  `--color-success-alt`, `--color-chrome`, `--color-barcode*`, `--color-scanner-*`
- device and sheet radii
- shadows `fab`, `glass`, `device`, `sheet`, `modal`, `batch`
- spacing `screen`, `page`, `notif`, `empty-copy`
- M3, glass, transfer, gift card and scrim tokens

### Import order (`client/src/app.css`)

```css
@import "tailwindcss";
@import "@sbaerlocher/design/theme.css";
@import "@sbaerlocher/design/base.css";
@import "@sbaerlocher/design/components.css";
/* fonts */
@import "./tokens.css";
```

`tokens.css` comes last so savvy's own values win.

### Building blocks (`client/src/app.css`)

Deleted in savvy because the theme provides them: `.btn`, `.btn-sm`, `.btn-xs`,
`.btn-primary`, `.btn-ghost`, `.btn-danger`, `.input`, `.label`, `.control`,
`.title-action`, `.scrollbar-none`, the base styles for `html`, `body`, `select`
and the password field. `.card` is deleted as dead code (no use in
`client/src/**/*.svelte`).

Layer trap: the theme's `btn` is an `@utility`, savvy's variants sat in
`@layer components`. Utilities win over components, so the `px-0` of
`btn-text`/`btn-text-danger` would lose against the theme's `btn` padding. The
remaining variants (`btn-secondary`, `btn-success`, `btn-warning`,
`btn-transfer`, `btn-gray`, `btn-favorite`, `btn-text`, `btn-text-danger`)
therefore become `@utility`; sizes go through the theme's custom properties
(`--btn-px: 0`), `.btn-favorite.active` becomes `&.active`. The text buttons
set `--btn-px` on `&.btn`, so they also outrank `btn-sm`/`btn-xs`, which set
the same property and whose order Tailwind decides by property, not source.

Unchanged: the unlayered overrides `.ios-glass-form`, `.m3-filled-form`,
`.m3-outlined-form`, and `:root { --mobile-nav-offset }` with its standalone
media query.

### Build

`npm ci` needs `git` for the git dependency. It is added to the Dockerfile
stages `frontend-dev` and `frontend-builder`.

## Verification

- `client/tests/structure/baseline.spec.ts` (60 screenshots,
  `maxDiffPixelRatio` 0.002) before and after; only `btn-danger` diffs allowed,
  every changed image reviewed individually.
- `getComputedStyle(.btn-text-danger).paddingLeft == 0px` on
  `/admin/merchants/<id>/edit` and a resource detail page.
- Emulated `prefers-color-scheme: dark` on `/login` and the delete dialog: body
  ground stays `rgb(236, 234, 228)`.
- `npm run check`, `lint`, `format:check`, `build`, E2E suite green.

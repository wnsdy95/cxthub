# Third-party notices

cxthub is licensed under Apache License 2.0, but it depends on components under
their own licenses. This file is an attribution index, not a replacement for
those licenses. Exact versions are locked in `backend/go.sum` and
`frontend/web/package-lock.json`; the CLI module has no third-party Go
dependencies.

## Go binaries

The `cxt` binary contains only the Go runtime and standard library. The server
binaries (`cxtd`, `cxt-mcp`, `cxt-worker` and `cxt-admin`) include the Go
runtime and may include the following libraries:

| Component | License |
|---|---|
| The Go standard library | BSD-3-Clause |
| `github.com/klauspost/compress` | BSD-3-Clause |
| `github.com/jackc/pgx/v5` and `github.com/jackc/puddle/v2` | MIT |
| `github.com/jackc/pgpassfile` and `github.com/jackc/pgservicefile` | MIT |
| `github.com/beevik/etree` | BSD-2-Clause |
| `github.com/crewjam/saml` | BSD-2-Clause |
| `github.com/coreos/go-oidc/v3` | Apache-2.0 |
| `github.com/go-jose/go-jose/v4` | Apache-2.0 (its `json` subpackage: BSD-3-Clause) |
| `github.com/jonboulle/clockwork` | Apache-2.0 |
| `github.com/mattermost/xml-roundtrip-validator` | Apache-2.0 |
| `github.com/russellhaering/goxmldsig` | Apache-2.0 |
| `github.com/getsentry/sentry-go` | MIT |
| `golang.org/x/crypto`, `x/oauth2`, `x/sync`, `x/sys`, and `x/text` | BSD-3-Clause |

Test-only dependencies listed in the Go module files are not linked into the
release binaries.

## Web application

The web application directly uses these packages:

| Component | License |
|---|---|
| React and React DOM | MIT |
| TanStack Query | MIT |
| Zustand | MIT |
| Firebase JavaScript SDK | Apache-2.0 |
| Vite and `@vitejs/plugin-react` | MIT |
| Sentry JavaScript SDK (`@sentry/react`) and `@sentry/vite-plugin` | MIT |
| PostHog JavaScript SDK (`posthog-js`) | Apache-2.0 and MIT |
| TypeScript | Apache-2.0 |
| esbuild | MIT |
| Arimo (`@fontsource/arimo`), a typeface the site serves | OFL-1.1 |
| Roboto Mono (`@fontsource/roboto-mono`), a typeface the site serves | OFL-1.1 |
| Pretendard, Noto Sans Math and Noto Sans Symbols 2, cut into `frontend/web/src/fonts/` by `scripts/hangul-fonts.py` under other names | OFL-1.1 |
| [CXTHub design system](https://github.com/wnsdy95/cxthub-design-system), copied into `frontend/web/design-system/` | MIT |

The site serves the fonts' copyright notices and license at
`/font-licenses.txt` (`frontend/web/public/font-licenses.txt`). The design
system's license sits beside its files in `frontend/web/design-system/LICENSE`;
`pin.json` there names the commit they were copied from.

Transitive web dependencies use MIT, Apache-2.0, BSD-3-Clause, ISC, 0BSD, or
MPL-2.0 licenses as recorded in `frontend/web/package-lock.json`. In
particular, `lightningcss` and its platform packages are distributed under
MPL-2.0. Their unmodified source and license are available from the package
coordinates and exact version recorded in that lockfile.

When dependencies change, update this file and verify the lockfiles before a
release. Release archives include `LICENSE`, `NOTICE`, and this file.

## API and MCP native numeric conversion

The API/MCP legacy native binary64 converter adapts Go 1.26.10 standard-library
code and tables, distributed under the Go Authors' BSD-style license. Complete
original notices, license, disclaimer and source-profile provenance are retained
in `backend/internal/domain/legacy_native_float64/NOTICE.md` and `SOURCE.json`.
These files travel with the backend source export; the API/MCP Dockerfiles also
copy them into `/usr/share/doc/cxthub/legacy-native-float64/` in the runtime image.

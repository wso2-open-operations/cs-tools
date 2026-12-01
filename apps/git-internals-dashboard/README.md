# Git Internals Dashboard

[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](../../LICENSE)
[![GitHub last commit](https://img.shields.io/github/last-commit/wso2-open-operations/cs-tools/main?path=apps%2Fgit-internals-dashboard)](https://github.com/wso2-open-operations/cs-tools/commits/main/?path=apps/git-internals-dashboard)
[![GitHub issues](https://img.shields.io/github/issues/wso2-open-operations/cs-tools.svg)](https://github.com/wso2-open-operations/cs-tools/issues)

Git Internals Dashboard is an SLA dashboard for product team leads, built as a React single-page application. It covers the internal GitHub issues that CS raises as product discussions, and shows both the Acknowledgement SLA and the Resolution SLA for them.

## Why Git Internals Dashboard?

Product team leads need to see how quickly the issues CS raises with them are acknowledged and resolved, and whether those issues are on track against their SLA. Piecing this together by hand from GitHub's own UI does not scale once several repositories and projects are involved.

Git Internals Dashboard addresses this by reading SLA results that are already computed elsewhere:

- The CSM entity-service owns SLA calculation for product discussions and computes the dashboard's figures,
- The CSM Product Dashboard API exposes those figures through the Choreo gateway,
- A React SPA visualizes issue volume, SLA breach risk, and compliance trends over time.

## Features

- **Acknowledgement and Resolution SLA**
  The dashboard shows both SLAs for product discussions. Priority tiers come from the server; the app does not define them.
- **Metrics & Trends**
  An overview, a time series, and an item list are read from the CSM Product Dashboard API for the dashboard's charts and tables.
- **Privacy-Conscious by Design**
  The API returns no case, customer, account, or opener data. See [Privacy](#privacy) below.
- **Identity Integration**
  The app authenticates via an OIDC-compatible identity provider (Asgardeo).

## Project Structure

```bash
.
├── public                   # Static assets and config.js.example
├── src                      # React + TypeScript source
├── index.html
├── vite.config.ts           # Vite config and import aliases
├── eslint.config.js
├── tsconfig*.json
├── pnpm-workspace.yaml
└── README.md                # You're here
```

## Architecture

```
Browser (SPA, signed in with Asgardeo)
  │  Authorization: Bearer <access token>
  ▼
Choreo gateway
  ▼
CSM Product Dashboard API (integrations/csm-integration-service)
  ▼
CSM entity-service (SLA calculation)
```

- The app is a single-page application only. It has no backend, database, sync, or SLA engine of its own.
- The CSM Product Dashboard API has three read-only routes: `GET /product-dashboard/overview`, `GET /product-dashboard/timeseries`, and `GET /product-dashboard/items`.
- Data freshness is determined by CSM: issue data is updated by CSM's webhook and an hourly reconcile.

## Technologies Used

### Frontend

- **Framework**: React 19 + TypeScript (Vite)
- **UI**: WSO2 Oxygen UI (`@wso2/oxygen-ui`, MUI-based)
- **Routing**: react-router v7
- **Data Layer**: TanStack Query
- **Charts**: Recharts
- **Authentication**: Asgardeo (`@asgardeo/react` + `@asgardeo/react-router`)
- **Testing**: Vitest and React Testing Library

## Getting Started

### Prerequisites

- Node.js 24 (LTS)
- `pnpm` 10.26.0 or later (`allowBuilds` in `pnpm-workspace.yaml` requires it)
- The CSM Product Dashboard API reachable (a local `csm-integration-service`, or the Choreo gateway URL). The app has nothing to render without it.

### Installation

Run these from `apps/git-internals-dashboard`:

```bash
pnpm install
cp public/config.js.example public/config.js
```

Edit `public/config.js`. At minimum, point `GID_BACKEND_BASE_URL` at the CSM Product Dashboard API (`http://localhost:8080` for local development). The Asgardeo keys only matter once you have a real Asgardeo SPA application to sign in against.

### Development

```bash
pnpm dev     # :5173
```

### Build

```bash
pnpm build     # tsc -b && vite build, output to dist/
pnpm preview   # serve the production build locally
```

### Lint and test

```bash
pnpm lint    # eslint .
pnpm test    # vitest run
```

## Configuration

Runtime config is read from `window.config`, set by `public/config.js` (git-ignored; never commit your real one). `src/config/windowConfig.ts` is the single typed accessor; nothing else in the app reads `window.config` directly.

| Key | Description | Example |
|-----|-------------|---------|
| `GID_AUTH_BASE_URL` | OIDC IdP base URL for the configured Asgardeo organization | `https://api.asgardeo.io/t/<org>` |
| `GID_AUTH_CLIENT_ID` | OAuth2 client id (SPA/PKCE, no client secret) | `<client-id>` |
| `GID_AUTH_SIGN_IN_REDIRECT_URL` | Sign-in callback URL | `http://localhost:5173` |
| `GID_AUTH_SIGN_OUT_REDIRECT_URL` | Sign-out callback URL | `http://localhost:5173` |
| `GID_AUTH_SCOPES` | OIDC scopes, space-separated; `email` is required for the user menu's email display | `openid profile email` |
| `GID_BACKEND_BASE_URL` | Choreo gateway URL of the CSM Product Dashboard API, no trailing path | `http://localhost:8080` |
| `GID_LOG_LEVEL` | Reserved for future console log gating | `ERROR` |

### Import aliases

Use the `@`-prefixed aliases (`@api`, `@components`, `@config`, `@features`, `@lib`, `@layouts`, `@theme`) instead of relative imports beyond one level. They are defined in `vite.config.ts` and mirrored in `tsconfig.app.json`.

## Deploying

Hosted as a Web Application (no `.choreo/component.yaml` here; the app is a static bundle). Buildpack React, build command `pnpm install && pnpm build`, output directory `dist`, Node 24. `config.js` is supplied per-environment via a config-mount at `/config.js`, the same mechanism `public/config.js` fills locally, so the built bundle itself never changes between environments.

## Privacy

The three routes return aggregate figures and per-item SLA data for product discussions. They return no case, customer, account, or opener data, and the app stores nothing beyond what it receives from them.

## Reporting Issues

### 1. Opening an issue

Please use this repository's issue tracker and include reproduction steps, expected behavior, actual behavior, and relevant logs.

### 2. Reporting security issues

Please do not report security issues through public issues. Follow the [WSO2 Security Vulnerability Reporting Guidelines](https://security.docs.wso2.com/en/latest/security-reporting/vulnerability-reporting-guidelines/).

## Contributing

Contributions are welcome. Create a feature branch, keep changes focused, and submit a pull request with a clear description and verification steps.

## License

Git Internals Dashboard is licensed under Apache 2.0. See the [LICENSE](../../LICENSE) file for details.

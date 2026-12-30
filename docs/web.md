# Run the web reader

Use Node.js 22.12 or newer and npm for the site. From the repository root, run

```sh
cd web
npm ci
npm run check
npm run build
```

Serve `web/build` at the site root with `index.html` as the SPA entry point.
For development, `npm run dev` starts Vite and proxies `/api/v1` to local
port 8080.

The browser uses Gleanleaf on the same site by default. Enter the service
root for Google Reader or the full endpoint for Fever, such as
`https://example.org/fever/`. [Other origins need CORS](backends.md).
Always enter a server address in the [desktop app](tauri.md).

## Read offline

With a Gleanleaf server, select offline reading at first login and wait for
sync to finish. Select it again when you reopen the app. Use the same service,
account and password or device token. Signing out keeps the encrypted cache.
Before changing the password or revoking a token, sync online and clear
[offline data](offline.md) in settings.

## Browser tests

Build first and have Playwright Chromium available. From `web/`, run `npm test`
with mock data. It saves desktop and mobile screenshots in `web/screenshots/`.
To test a local Go binary, run `node tests/engine.mjs ../gleanleaf`. This uses
`127.0.0.1:19732`, a random password and a separate database under `.svelte-kit/`.

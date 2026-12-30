# Build the Tauri app

Tauri 2 packages the static SvelteKit site for desktop or mobile. Run the Go
server separately. Choose an address reachable from the device. On a phone,
`localhost` points to the phone itself.

## Build on the target platform

Install Node.js, npm, stable Rust and the [Tauri prerequisites](https://v2.tauri.app/start/prerequisites/).
Linux needs pkg-config and development packages for GTK 3 and WebKitGTK 4.1.
Windows needs MSVC and WebView2. macOS needs Xcode development tools.

Start at the repository root. Development mode runs `npm run build` and loads
`web/build`. Restart after frontend changes.

```sh
cd web
npm ci
npm run tauri -- dev
```

Stop development mode and run `npm run tauri -- build` from `web/` to create
desktop installers under `src-tauri/target/release/bundle/` by default.

For Android install Android Studio, the SDK and NDK. For iOS use macOS and
Xcode. Install the corresponding Rust targets. From `web/`, run `init` once
per platform, then generate icons.

```sh
npm run tauri -- android init
npm run tauri -- icon src-tauri/icons/leaf.svg
npm run tauri -- android dev
npm run tauri -- android build
```

Replace `android` with `ios` for iOS. Git ignores generated projects in
`src-tauri/gen/`. Arrange device signing, distribution certificates and store
settings yourself. Verify the bundle identifier `app.gleanleaf.reader` before distribution.

## Connect to a server

Use the service root for Gleanleaf or Google Reader, such as
`https://reader.example.org/rss`. Enter the full Fever endpoint, such as
`https://reader.example.org/fever/`, keeping any required trailing slash.
URLs allow up to 512 bytes. Omit credentials, percent-encoded paths, queries
and fragments.

Use HTTPS. HTTP works only for `localhost`, `127.0.0.1` and `[::1]`. The
native client uses rustls and bundled public CAs. It does not support
self-signed certificates, system proxies or redirects.

Check the service type and full URL in the native prompt on first connection,
after restart and when switching services. The app remembers only the last
approval in memory. Switching leaves requests in flight. The frontend supplies
credentials. This interface has no system keychain integration.

The local main WebView can call only `backend_request`. Rust checks the origin,
path, method and headers and sends HTTP directly, so CORS is unnecessary.
The page has no general HTTP, filesystem or shell access. The content security
policy blocks remote images and embedded pages.

Requests time out after 60 seconds. Request and response bodies each have a
16 MiB limit. IPC encodes byte arrays in JSON, increasing memory use for large
files.

[Offline sync](offline.md) starts each run with up to 500 changes per page.
If a response exceeds 16 MiB, the app halves the page size, rounds down and
retries at the same cursor. It keeps the smaller size for the rest of that
run. If a response with just one change still exceeds 16 MiB, sync stops
and shows `後端回應超過 16 MiB`. The cursor stays at the last saved page.

## Verify the app

From `web/src-tauri` run `cargo test --locked --no-default-features` to test
HTTP transport with temporary loopback servers, without a WebView or real credentials.

On each platform, start the app against a test backend. Cancel approval and
verify that no request arrives. Approve, read feeds, mark an article read,
import and export OPML, then switch to a second test service and check that
the app asks again.

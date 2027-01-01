# Lapak

A marketplace of small shops: Go API, Next.js web app, and a Flutter app for Android and iOS.

| Path | What it is |
|---|---|
| `api/openapi.yaml` | The API contract. Change it first, then run `make generate`. |
| `backend/` | Go API and worker (Gin, Uber Fx, sqlc, goose) |
| `web/` | Next.js, TypeScript, Tailwind, shadcn/ui |
| `mobile/` | Flutter, Riverpod, go_router, Dio |
| `docs/` | Requirements, architecture, design system and the build plan |

This is project setup only: the apps start and connect, and no features or UI components exist yet.
`docs/backend/08-implementation-plan.md` has the build order.

## Run it

Needs Docker, Go 1.27, Node 26, Flutter 3.50, sqlc 1.31.1 and golangci-lint 2.15.

```sh
make up                                   # API on :8090, PostgreSQL :5434, Redis :6380, storage :9102 (console :9101), payments :9300, email http://localhost:8026
curl localhost:8090/readyz

cd web && npm install && npm run dev      # http://localhost:3000
cd mobile && flutter run                  # iOS simulator or Android
```

An Android device or emulator reaches the API, images and the payment page after `adb reverse tcp:8090 tcp:8090`,
`adb reverse tcp:9102 tcp:9102` and `adb reverse tcp:9300 tcp:9300`. A physical iPhone needs your
computer's address and a published port: `flutter run --dart-define=API_URL=http://<address>:8090`, and the `api`
port in `docker-compose.yml` bound to `0.0.0.0`. For images, do the same with the `storage` port 9102 and set
`STORAGE_PUBLIC_URL=http://<address>:9102` in `.env`. For payments, do it with the `payments` port 9300 and
`PAYMENT_PUBLIC_URL`.

## Production

The API and worker images run with `APP_ENV=production` and do not start with the secrets of `.env.example`, without
`MIDTRANS_SERVER_KEY` (anyone can "pay" in the simulator) or with `RATE_LIMITS=off`. `docker-compose.yml` is for
development, so it sets `APP_ENV=development` unless `.env` says otherwise.

## Pay with Midtrans

Payments use a built-in simulator until `MIDTRANS_SERVER_KEY` and `MIDTRANS_SIGNATURE_KEY` are set in `.env`. Take
both from **Settings > Access Keys** in the sandbox dashboard of Midtrans, then run `make up`.

- **Webhooks:** Midtrans must reach the API, so locally you need an HTTPS tunnel to port 8090. Set
  `https://<address>/v1/webhooks/payments/midtrans` as the notification URL in the dashboard. Without it, no payment
  is ever confirmed.
- **E-wallet** means GoPay. The documentation of Midtrans is unclear on whether ShopeePay can refund only one order of
  a checkout with several stores.
- **Bank transfers** cannot be refunded through Midtrans. The refund stays pending and the worker logs `refund must be
  transferred by hand`. After the transfer, set the status of that row in `refunds` to `succeeded`.
- **Switching:** payments started with one provider are only confirmed and refunded while that provider is active.

## Send push notifications

Phones get push through Firebase when `FIREBASE_SERVICE_ACCOUNT` is set in `.env`. Without it, people still get
notifications in the app and by email. Create a key under **Project settings > Service accounts** in the Firebase
console, and keep the file outside this repository. Then add it in base64 and run `make up`:

```sh
echo "FIREBASE_SERVICE_ACCOUNT=$(base64 < ~/.config/lapak/firebase.json | tr -d '\n')" >> .env
```

The app registers a phone with `PUT /v1/me/device-tokens`. It gets push until its session ends.

## Connect an AI assistant

Assistants connect over MCP with a token from `POST /v1/me/agent-tokens`. They can search, fill the cart and draft a
checkout, depending on the scopes of the token. Only the user can order and pay. With Claude Code:

```sh
claude mcp add --transport http lapak http://localhost:8090/mcp --header "Authorization: Bearer <secret>"
```

## Work on it

```sh
make generate          # Go, TypeScript and Dart code; commit the result
make lint
make test
make test-integration  # after make up; uses its own database
make load-test         # about 2 minutes, with its own containers and data
make migrate           # apply new files in backend/db/migrations
make down
```

## Load test results

100 users at once, 100,000 products, measured with k6 on 30 December 2026. The table has the 95th percentile of the
response times. No request failed.

| | Target | A pause of about 1 s between requests | No pauses |
|---|---|---|---|
| Search | 500 ms | 61 ms | 184 ms |
| Create a checkout | 800 ms | 25 ms | 289 ms |
| Other reads | 300 ms | 11 ms | 65 ms |
| Requests per second | | 87 | 1,329 |

- The API, worker, PostgreSQL, Redis and the other services shared 2 cores and at most 4 GB. k6 had other cores.
- The cores were those of an Apple M4, in Docker. A small cloud server is slower, so measure again after deploying.
- Without pauses, PostgreSQL uses most of the 2 cores and the API very little.
- The 100 buyers order from the same 19 products, so checkouts wait for each other. Paying is not included.
- Each of the three phases lasts 20 seconds. Products had no reviews.

## Adding a backend feature

1. Add the operations to `api/openapi.yaml` under `/v1`, and queries to `backend/db/queries/<module>.sql`. Run `make generate-backend`.
2. Create `backend/internal/modules/<module>/` as described in `docs/backend/07-architecture.md`, section 4.2.
3. Embed the module's `*Handler` in `server` in `backend/cmd/api/main.go` and add its `Module`. The build fails until
   every operation in the contract is implemented, so modules do not register routes themselves.
   Routes need an access token by default. For a public one, set `security: []` in the contract and add it to
   `publicRoutes` in the same file.
4. Return `apperr` errors from services. `httpx.Fail` turns the code into a status; add new codes to its table.

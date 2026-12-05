# Trust-it frontend

React + Vite with MetaMask sign-in and producer, merchant, and administrator workspaces. The MetaMask browser extension signs a one-time login message; the Go backend verifies the signature and issues an HttpOnly session. No private key is requested or transmitted.

```sh
npm ci --prefix frontend
npm run dev --prefix frontend
```

Open http://localhost:5173. Vite proxies `/api` to http://localhost:8080. Override `API_PROXY_TARGET` when needed. Alternatively run `docker compose up -d --build api frontend` from the `backend` folder.

New wallets choose producer or merchant. Returning wallets keep their role. Operators can configure `ADMIN_WALLETS` for admin assignment on first sign-in. Legacy email/password and Google login are retired; the authorized account reset is in migration 007. Public passports at `/i/:item_id` do not require authentication.

A producer saves products without opening MetaMask. Products can be entered manually or imported as a JSON array of 1–1000 objects with `name`, optional `sku`, `description`, and `attributes`. Import is limited to 5 MiB and saves products individually with stable idempotency keys; retrying the same file after a lost response does not duplicate completed rows. If a row fails, preceding rows remain saved.

Open **Publish products** (`/publications`) and select up to 1000 products under **Awaiting publication**. Load more pages to select across them. **Publish selected** fixes the batch and opens a preview of its exact contents before MetaMask. One confirmation and one native network fee publishes the entire batch. **Resume batch** reopens an existing fixed batch, including after cancellation or reload. Products already assigned to a batch cannot be selected for a different one. **Confirming** refreshes every five seconds; **Published** lists confirmed products.

The wallet pays the native network fee. Changing the MetaMask account requires selecting the sign-in wallet again, or signing out and reconnecting. Public product records link owners to the publication workspace.

Configure the wallet registry v2 and start the read-only observer to obtain confirmations. See [blockchain setup](../docs/en/blockchain-config.md). The app does not add unknown networks automatically: add the configured network in MetaMask when prompted by the error message.

Product creation and history writes retain idempotency keys across uncertain HTTP responses. Attributes are entered as Parameter/Value string pairs. Product owner identity is derived from the authenticated account. QR images support printing, downloading, and copying where browser clipboard support permits it.

```sh
npm test --prefix frontend
npm run build --prefix frontend
npm run build:site --prefix frontend   # static deploy: writes ../site (see the root README, Deploying the frontend)
(cd backend && GOCACHE=/tmp/trustit-go-cache go test ./...)
```

# User flow

1. Open the frontend and choose **Connect MetaMask**. Select producer or merchant for a new wallet and sign the free login challenge. Existing wallets retain their role.
2. As a producer, save products manually or import a JSON array. Saving does not open MetaMask. Open **Publish products**, select up to 1000 products, review the fixed batch, then confirm its single transaction in MetaMask.
3. If you cancel or lack funds, open **Awaiting publication** and use **Resume batch** to retry the complete fixed package. The saved product and its QR code remain available.
4. The read-only observer discovers the transaction and checks confirmation requirements. The public passport shows blockchain verification separately from database persistence.
5. As a merchant, append history events. History and views do not change the committed producer data.

Public item, QR, and verification reads do not require a wallet or session. Write APIs require a matching frontend Origin and an authenticated session. `POST /api/v1/items` also requires `Idempotency-Key`. History requires an idempotency key or body event ID. POST bodies are limited to 1 MiB for product/history data.

The wallet endpoints are `POST /api/auth/wallet/challenge`, `POST /api/auth/wallet/login`, `GET /api/auth/me`, and `POST /api/auth/logout`. Publication preparation is `POST /api/v1/items/{item_id}/publication`; the returned transaction must be submitted through MetaMask. The API never requests a private key.

See [network and contract configuration](blockchain-config.md) and [OpenAPI](../../backend/openapi.yaml).

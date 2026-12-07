# MetaMask and blockchain configuration

Trust-it uses wallet authentication and producer-paid transactions. There is no backend signing wallet, publisher key, or automatic transaction sender. The worker only reads the chain.

## Configure the network

Set the root `.env`:

```dotenv
AUTHEO_RPC_URL=https://rpc.testnet.autheo.com
AUTHEO_CHAIN_ID=21270
AUTHEO_CONTRACT_ADDRESS=<new TrustItRegistry v2 address>
AUTHEO_CONFIRMATIONS=2
BLOCKCHAIN_BATCH_INTERVAL=5
FRONTEND_URL=http://localhost:5173
PUBLIC_BASE_URL=http://localhost:5173
ADMIN_WALLETS=
```

Do not put wallet private keys in backend settings. Producers need native tokens on the chosen chain to pay gas. Add the selected network to MetaMask before publication; the application requests a network switch and reports when the network has not been added.

## Deploy the wallet registry

The old administrator/publisher registry is incompatible. Deploy the current `backend/blockchain-deployer/src/TrustItRegistry.sol` as a **new contract** and set its address above. The API checks `REGISTRY_VERSION() == 2` before preparing a transaction and rejects an old registry. Existing proofs keep their original chain/contract addresses; they are never silently moved to a new registry.

Compile and test locally:

```sh
cd backend
docker compose -f blockchain-deployer/compose.yaml run --rm foundry test
```

For deployment entirely through MetaMask, compile the contract in [Remix](https://remix.ethereum.org/) using Solidity 0.8.24, optimizer enabled with 200 runs. Select the injected MetaMask provider and the intended chain, then deploy `TrustItRegistry`. Confirm the deployment fee in MetaMask. Copy the resulting contract address into `.env`. This deployment transaction is separate from product publication; private keys stay in the wallet.

```sh
cd backend
docker compose --profile blockchain up -d --build api frontend blockchain-worker
```

## Sign in and publish

1. Connect MetaMask, choose producer or merchant for a new account, and sign the server-issued message. Signing in does not spend gas. A challenge is cookie-bound, expires after five minutes, and can only be attempted once. At most 20 challenges per wallet are issued per 15 minutes.
2. Producers save products manually or import a JSON array (up to 1000 per file). Saving never requests a transaction. Open **Publish products**, select 1–1000 products under **Awaiting publication**, and choose **Publish selected**. Review the fixed package, then choose **Confirm in MetaMask**.
3. MetaMask submits `commitBatch(bytes32,bytes32,uint256)` from the producer wallet, paying the network fee. Rejection, insufficient funds, or an unavailable registry leaves the product saved and unconfirmed. Use **Resume batch** in the publication workspace to retry the same fixed package.
4. The observer discovers the indexed event even if the browser response is lost. It checks sender, recipient, calldata, receipt status, canonical block hash, root, and confirmation count. Reorgs and unavailable verification never return a confirmed result.

Publication preparation is authenticated, owner-only and idempotent for a product version. A retry reuses the same batch ID and calldata. The UI checks the on-chain root and remembers a pending transaction to avoid prompting for another transaction. The publication workspace has **Awaiting publication**, **Confirming**, and **Published** tabs. Prepared packages survive reloads and cancellation; their contents cannot be changed. New products go into another batch. The contract namespaces IDs by `keccak256(publisher address || batch ID)`, preventing another wallet from reserving the producer's ID.

The canonical product hash and Merkle proof algorithm remain protocol v1; the wallet registry is contract v2. Wallet publications contain 1–1000 leaves, with a separate membership proof for every product. No contract redeployment is required for batch publication. Public reads and cryptographic verification need no wallet connection.

## Account migration

Migration `007_wallet_only.sql` deletes legacy accounts without wallets and their sessions, as explicitly authorized for this project. Products and history remain immutable and publicly readable, but ownership is not transferred to a newly connected wallet. Existing wallet accounts retain their roles. `ADMIN_WALLETS` grants admin to matching addresses only on first sign-in; changing an existing role requires an operator database update.

Contract wallets requiring EIP-1271 and mobile wallet deep links are not supported by this implementation. Use the MetaMask browser extension with an externally owned account.

## Batch API

- `POST /api/v1/publications` with `{"item_ids":["uuid", "uuid"]}` prepares an owner-only batch. Duplicate IDs, empty selections, and selections over 1000 are rejected. Repeating the complete selection returns the same transaction regardless of input order.
- `POST /api/v1/publications/{batch_id}/prepare` resumes the entire fixed batch after cancellation or reload.
- `POST /api/v1/publications/{batch_id}/transaction` with `{"transaction_hash":"0x..."}` reports a sent transaction. The server checks its chain, sender, recipient, value, and calldata through RPC before marking the batch as confirming. The observer independently discovers mined transactions if the browser callback is lost.
- `GET /api/v1/items?mine=true&publication_status=awaiting|confirming|published` lists the signed-in producer's products by publication state. Responses include `batch_id` and `batch_count`. Preserve these filters when using `next_cursor`.

A prepared batch is immutable even before signing: publish it as a whole, or leave it awaiting publication. It cannot be merged with another prepared batch. Concurrent preparations are serialized per producer, and membership is unique per product version.

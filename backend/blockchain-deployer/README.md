# Trust-it wallet registry v2

Every producer publishes and pays through MetaMask. This contract has no administrator, publisher allowlist, or service wallet. Its immutable commitments are namespaced by the publishing address.

```sh
docker compose run --rm foundry test
```

Deploy the current source as a new contract using Remix's injected MetaMask provider, Solidity 0.8.24 and optimizer with 200 runs. Confirm the deployment in MetaMask, then put its address in the root `AUTHEO_CONTRACT_ADDRESS`. The old permissioned contract cannot be reused. See [configuration and migration](../docs/en/blockchain-config.md).

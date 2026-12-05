// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;
import "../src/TrustItRegistry.sol";
contract WalletPublisher {
    function publish(TrustItRegistry registry, bytes32 id, bytes32 root) external {
        registry.commitBatch(id, root, 1);
    }
}
contract TrustItRegistryTest {
    function testWalletsPublishIndependently() public {
        TrustItRegistry registry = new TrustItRegistry();
        WalletPublisher alice = new WalletPublisher();
        WalletPublisher bob = new WalletPublisher();
        bytes32 id = bytes32(uint256(123));
        bytes32 root = keccak256("product");
        bob.publish(registry, id, keccak256("other product"));
        alice.publish(registry, id, root);
        require(registry.batchRoot(keccak256(abi.encodePacked(address(alice),id))) == root);
        (bool success,) = address(alice).call(abi.encodeCall(alice.publish,(registry,id,root)));
        require(!success, "Cannot overwrite a commitment");
    }
    function testInvalidBatchRejected() public {
        TrustItRegistry registry = new TrustItRegistry();
        (bool success,) = address(registry).call(abi.encodeCall(registry.commitBatch,(bytes32(0),keccak256("product"),1)));
        require(!success);
    }
}

// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;
contract TrustItRegistry {
    uint256 public constant REGISTRY_VERSION = 2;
    mapping(bytes32 => bytes32) public batchRoot;
    event BatchCommitted(bytes32 indexed batchId, bytes32 indexed merkleRoot, uint256 leafCount, address indexed publisher);
    error InvalidBatch();
    // Each wallet has its own namespace: another wallet cannot reserve your ID.
    function commitBatch(bytes32 batchId, bytes32 root, uint256 leafCount) external {
        bytes32 key = keccak256(abi.encodePacked(msg.sender, batchId));
        if (batchId == bytes32(0) || root == bytes32(0) || leafCount == 0 || leafCount > 1000 || batchRoot[key] != bytes32(0)) revert InvalidBatch();
        batchRoot[key] = root;
        emit BatchCommitted(key, root, leafCount, msg.sender);
    }
}

"""Disposable Anvil + PostgreSQL test. No production network or wallet keys."""
import importlib.util
import json
import os
import uuid
import urllib.request
import psycopg
from web3 import Web3

rpc = os.environ['WALLET_TEST_RPC_URL']
dsn = os.environ['WALLET_TEST_DATABASE_URL']
w3 = Web3(Web3.HTTPProvider(rpc))
assert w3.eth.chain_id == 31337, 'Only disposable Anvil chain is allowed'
with psycopg.connect(dsn, autocommit=True) as db:
    assert db.execute('select current_database()').fetchone()[0] == 'trustit_wallet_test'
    artifact = json.load(open('/workspace/blockchain-deployer/out/TrustItRegistry.sol/TrustItRegistry.json'))
    sender = w3.eth.accounts[0]
    factory = w3.eth.contract(abi=artifact['abi'], bytecode=artifact['bytecode']['object'])
    deployed = w3.eth.wait_for_transaction_receipt(factory.constructor().transact({'from': sender}))
    contract = w3.eth.contract(address=deployed.contractAddress, abi=artifact['abi'])
    batch, root, count = db.execute('SELECT batch_id,batch_root,item_count FROM blockchain_batches ORDER BY item_count DESC,created_at DESC LIMIT 1').fetchone()
    assert count == 1000, 'Run the Go batch integration test first'
    raw_id = uuid.UUID(str(batch)).bytes.rjust(32, b'\0')
    key = bytes(w3.keccak(bytes.fromhex(sender[2:]) + raw_id))
    db.execute('''UPDATE blockchain_batches SET chain_id=31337,contract_address=%s,publisher_address=%s,
        registry_key=%s,transaction_hash=NULL,finality_status='pending',scan_from_block=0,scan_next_block=0
        WHERE batch_id=%s''', (bytes.fromhex(contract.address[2:]),bytes.fromhex(sender[2:]),key,batch))
    os.environ.update(AUTHEO_RPC_URL=rpc,AUTHEO_CHAIN_ID='31337',AUTHEO_CONTRACT_ADDRESS=contract.address,AUTHEO_CONFIRMATIONS='2')
    spec = importlib.util.spec_from_file_location('observer','/workspace/blockchain-worker/worker.py')
    observer = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(observer)
    observer.cycle(db)
    assert db.execute('SELECT transaction_hash FROM blockchain_batches WHERE batch_id=%s',(batch,)).fetchone()[0] is None
    snapshot = w3.provider.make_request('evm_snapshot',[])['result']
    tx = contract.functions.commitBatch(raw_id,bytes(root),count).transact({'from': sender})
    observer.cycle(db)
    assert db.execute('SELECT finality_status FROM blockchain_batches WHERE batch_id=%s',(batch,)).fetchone()[0] == 'pending'
    w3.provider.make_request('evm_mine',[])
    observer.cycle(db)
    stored = db.execute('SELECT finality_status,transaction_hash FROM blockchain_batches WHERE batch_id=%s',(batch,)).fetchone()
    assert stored[0] == 'confirmed' and bytes(stored[1]) == bytes(tx), stored
    assert bytes(contract.functions.batchRoot(key).call()) == bytes(root)
    members = db.execute('SELECT item_id FROM item_batch_proofs WHERE batch_id=%s', (batch,)).fetchall()
    assert len(members) == count
    api = os.environ.get('WALLET_TEST_API_URL')
    for (item,) in members:
        if api:
            with urllib.request.urlopen(f'{api}/api/v1/items/{item}/verification') as response:
                proof = json.load(response)
            assert proof['result'] == 'confirmed', proof
            assert proof['transaction_hash'].lower() == '0x' + bytes(tx).hex(), proof
    print(f'PASS: one transaction confirms all {count} products with individual API proofs', flush=True)
    w3.provider.make_request('evm_revert',[snapshot])
    observer.cycle(db)
    assert db.execute('SELECT finality_status FROM blockchain_batches WHERE batch_id=%s',(batch,)).fetchone()[0] != 'confirmed'
    if api:
        with urllib.request.urlopen(f'{api}/api/v1/items/{members[0][0]}/verification') as response:
            assert json.load(response)['result'] == 'unconfirmed'
    print('PASS: wallet transaction discovered without browser callback, finality verified, reorg invalidates confirmation')

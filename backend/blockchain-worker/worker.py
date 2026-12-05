"""Read-only chain observer. Never holds keys, signs or broadcasts transactions."""
import os, time, uuid
import psycopg
from web3 import Web3

w3 = Web3(Web3.HTTPProvider(os.environ['AUTHEO_RPC_URL'], request_kwargs={'timeout': 15}))
chain = int(os.environ['AUTHEO_CHAIN_ID'])
address = Web3.to_checksum_address(os.environ['AUTHEO_CONTRACT_ADDRESS'])
confirmations = max(1, int(os.getenv('AUTHEO_CONFIRMATIONS', '2')))
interval = max(1, int(os.getenv('BLOCKCHAIN_BATCH_INTERVAL', '5')))
event = Web3.keccak(text='BatchCommitted(bytes32,bytes32,uint256,address)')
selector = Web3.keccak(text='commitBatch(bytes32,bytes32,uint256)')[:4]
root_selector = Web3.keccak(text='batchRoot(bytes32)')[:4]

def cycle(db):
    if w3.eth.chain_id != chain:
        raise RuntimeError('RPC chain ID mismatch')
    if not w3.eth.get_code(address):
        raise RuntimeError('Contract bytecode missing')
    rows = db.execute('''SELECT batch_id,batch_root,registry_key,publisher_address,transaction_hash,scan_next_block,item_count
        FROM blockchain_batches WHERE chain_id=%s AND contract_address=%s AND registry_key IS NOT NULL''',
        (chain, bytes.fromhex(address[2:]))).fetchall()
    for batch, root, key, publisher, tx_hash, scan_next, count in rows:
        try:
            root, key, publisher = bytes(root), bytes(key), bytes(publisher)
            # Indexed namespace allows discovery after a lost browser response.
            if not tx_hash:
                scan_next = min(scan_next, w3.eth.block_number)
                end = min(scan_next + 1999, w3.eth.block_number)
                logs = w3.eth.get_logs({'address': address, 'fromBlock': scan_next, 'toBlock': end,
                                        'topics': [event, key]})
                if not logs:
                    # Overlap recent blocks so a short reorg cannot hide a publication.
                    next_block = max(scan_next, end + 1 if end < w3.eth.block_number else end - confirmations)
                    db.execute('UPDATE blockchain_batches SET scan_next_block=%s WHERE batch_id=%s', (next_block, batch))
                    continue
                tx_hash = logs[-1]['transactionHash']
            try:
                receipt = w3.eth.get_transaction_receipt(bytes(tx_hash))
            except Exception:
                try:
                    pending = w3.eth.get_transaction(bytes(tx_hash))
                except Exception:
                    pending = None
                if pending is not None and pending.get('blockNumber') is None:
                    db.execute("UPDATE blockchain_batches SET finality_status='pending',finalized_at=NULL,checked_at=now() WHERE batch_id=%s", (batch,))
                    continue
                db.execute("UPDATE blockchain_batches SET transaction_hash=NULL,scan_next_block=scan_from_block,finality_status='reorged',checked_at=now() WHERE batch_id=%s", (batch,))
                raise
            tx = w3.eth.get_transaction(bytes(tx_hash))
            expected = selector + uuid.UUID(str(batch)).bytes.rjust(32, b'\0') + root + count.to_bytes(32, 'big')
            stored = bytes(w3.eth.call({'to': address, 'data': root_selector + key}))
            block = w3.eth.get_block(receipt.blockNumber)
            valid = (receipt.status == 1 and tx['to'] and tx['to'].lower() == address.lower()
                     and bytes.fromhex(tx['from'][2:]) == publisher and bytes(tx['input']) == expected
                     and stored == root and block.hash == receipt.blockHash)
            confirmed = valid and w3.eth.block_number - receipt.blockNumber + 1 >= confirmations
            with db.transaction():
                db.execute('''UPDATE blockchain_batches SET transaction_hash=%s,submitted_at=COALESCE(submitted_at,now()),
                    finality_status=%s,checked_at=now(),block_number=%s,
                    finalized_at=CASE WHEN %s THEN COALESCE(finalized_at,now()) ELSE NULL END,last_error=NULL WHERE batch_id=%s''',
                    (bytes(tx_hash), 'confirmed' if confirmed else ('pending' if valid else 'failed'), receipt.blockNumber, confirmed, batch))
                if confirmed:
                    db.execute("""UPDATE outbox_deliveries d SET status='delivered',delivered_at=now()
                        FROM outbox_events e,item_batch_proofs p WHERE d.outbox_id=e.outbox_id
                        AND d.consumer_name='blockchain_batcher' AND e.aggregate_id=p.item_id::text AND p.batch_id=%s""", (batch,))
        except Exception as error:
            with db.transaction():
                db.execute("UPDATE blockchain_batches SET finality_status='reorged',checked_at=now(),last_error=%s WHERE batch_id=%s", (str(error)[:2000], batch))
            print('batch', batch, error, flush=True)

if __name__ == '__main__':
    while True:
        try:
            with psycopg.connect(os.environ['DATABASE_URL'], autocommit=True) as db:
                while True:
                    cycle(db)
                    time.sleep(interval)
        except Exception as error:
            print(error, flush=True)
            time.sleep(interval)

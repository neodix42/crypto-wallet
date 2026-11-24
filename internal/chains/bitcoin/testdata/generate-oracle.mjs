// Public BIP39 fixture only. Independent Bitcoin serialization/BIP143 hashing
// below uses Node's crypto and ethers' reviewed secp256k1 signing. Regenerate
// with the repository's locked tests/oracles/evm ethers dependency installed.
import { createHash } from 'node:crypto';
import { writeFileSync } from 'node:fs';
import { HDNodeWallet, SigningKey } from '../../../../tests/oracles/evm/node_modules/ethers/lib.esm/index.js';

const phrase = 'abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about';
const hash = value => createHash('sha256').update(value).digest();
const sha256d = value => hash(hash(value));
const hash160 = value => createHash('ripemd160').update(hash(value)).digest();
const concat = (...parts) => Buffer.concat(parts);
const u32 = value => { const out = Buffer.alloc(4); out.writeUInt32LE(value); return out; };
const u64 = value => { const out = Buffer.alloc(8); out.writeBigUInt64LE(BigInt(value)); return out; };
const vi = value => { if (value >= 253) throw Error('fixture bound'); return Buffer.of(value); };
const bytes = hex => Buffer.from(hex.replace(/^0x/, ''), 'hex');
const key = path => HDNodeWallet.fromPhrase(phrase, '', path);
const pub = node => bytes(SigningKey.computePublicKey(node.privateKey, true));
const script = node => concat(Buffer.of(0, 20), hash160(pub(node)));
const output = (amount, script) => concat(u64(amount), vi(script.length), script);
const derInteger = value => {
  let number = bytes(value);
  while (number.length > 1 && number[0] === 0) number = number.subarray(1);
  if (number[0] & 128) number = concat(Buffer.of(0), number);
  return concat(Buffer.of(2), vi(number.length), number);
};
const keys = [0, 1].map(branch => key(`m/84'/0'/0'/${branch}/0`));
const recipient = key("m/84'/0'/1'/0/0");
const funding = keys.map((node, branch) => {
  const previousHash = Buffer.alloc(32); previousHash[0] = branch + 1;
  const raw = concat(u32(2), vi(1), previousHash, u32(0), vi(0), u32(0xffffffff), vi(1), output(branch ? 600000 : 400000, script(node)), u32(0));
  return { raw, id: sha256d(raw), value: branch ? 600000 : 400000, node };
});
const outpoints = funding.map(input => concat(input.id, u32(0)));
const sequences = concat(...funding.map(() => u32(0xfffffffe)));
const inputs = funding.map((_, index) => concat(outpoints[index], vi(0), u32(0xfffffffe)));
const vectors = [];
for (const withChange of [false, true]) {
  const count = withChange ? 2 : 1;
  const strippedSize = 4 + 1 + 2 * 41 + 1 + count * 31 + 4;
  const witnessSize = 2 + 2 * (1 + 1 + 73 + 1 + 33);
  const vbytes = Math.ceil((strippedSize * 4 + witnessSize) / 4);
  const fee = vbytes * 5;
  const amount = withChange ? 100000 : 1000000 - fee;
  const change = withChange ? 1000000 - amount - fee : 0;
  const outputs = [output(amount, script(recipient)), ...(withChange ? [output(change, script(keys[1]))] : [])];
  const witnesses = funding.map((input, index) => {
    const code = concat(Buffer.from('76a914', 'hex'), hash160(pub(input.node)), Buffer.from('88ac', 'hex'));
    const preimage = concat(u32(2), sha256d(concat(...outpoints)), sha256d(sequences), outpoints[index], vi(code.length), code, u64(input.value), u32(0xfffffffe), sha256d(concat(...outputs)), u32(850000), u32(1));
    const sig = new SigningKey(input.node.privateKey).sign('0x' + sha256d(preimage).toString('hex'));
    const payload = concat(derInteger(sig.r), derInteger(sig.s));
    const signature = concat(Buffer.of(0x30), vi(payload.length), payload, Buffer.of(1));
    return concat(vi(2), vi(signature.length), signature, vi(pub(input.node).length), pub(input.node));
  });
  const noWitness = concat(u32(2), vi(inputs.length), ...inputs, vi(outputs.length), ...outputs, u32(850000));
  const signed = concat(u32(2), Buffer.of(0, 1), vi(inputs.length), ...inputs, vi(outputs.length), ...outputs, ...witnesses, u32(850000));
  vectors.push({ withChange, rate: 5, fee, amount, change, txid: Buffer.from(sha256d(noWitness)).reverse().toString('hex'), signed: signed.toString('hex') });
}
writeFileSync(new URL('./oracle.json', import.meta.url), JSON.stringify({ source: 'BIP84 public mnemonic; independent Node crypto BIP143/transaction codec; ethers 6.17.0 RFC6979 secp256k1 signatures', vectors }, null, 2) + '\n');

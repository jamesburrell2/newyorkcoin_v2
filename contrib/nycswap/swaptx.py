#!/usr/bin/env python3
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
"""Keys, scripts, contracts and transaction signing for nycswap.

Standard library only. Nothing here talks to a network.
"""

import hashlib
import hmac
import secrets
import struct

# --- hashes ---------------------------------------------------------------


def sha256(b):
    return hashlib.sha256(b).digest()


def hash256(b):
    return sha256(sha256(b))


def _rol(x, n):
    return ((x << n) | (x >> (32 - n))) & 0xffffffff


# Message word order for the two lines, one hex digit per step.
_RL = [int(c, 16) for c in "0123456789abcdef74d1a6f3c0952eb83ae49f812706db5c"
       "19ba08c4d37fe56240597c2ae138b6fd"]
_RR = [int(c, 16) for c in "5e7092b4d6f81a3c6b370d5aef8c4912f5137e69b8c2a04d"
       "86413bf05c2d97aecfa4158762de039b"]
_SL = [11, 14, 15, 12, 5, 8, 7, 9, 11, 13, 14, 15, 6, 7, 9, 8,
       7, 6, 8, 13, 11, 9, 7, 15, 7, 12, 15, 9, 11, 7, 13, 12,
       11, 13, 6, 7, 14, 9, 13, 15, 14, 8, 13, 6, 5, 12, 7, 5,
       11, 12, 14, 15, 14, 15, 9, 8, 9, 14, 5, 6, 8, 6, 5, 12,
       9, 15, 5, 11, 6, 8, 13, 12, 5, 12, 13, 14, 11, 8, 5, 6]
_SR = [8, 9, 9, 11, 13, 15, 15, 5, 7, 7, 8, 11, 14, 14, 12, 6,
       9, 13, 15, 7, 12, 8, 9, 11, 7, 7, 12, 7, 6, 15, 13, 11,
       9, 7, 15, 11, 8, 6, 6, 14, 12, 13, 5, 14, 13, 13, 7, 5,
       15, 5, 8, 11, 14, 14, 6, 14, 6, 9, 12, 9, 12, 5, 15, 8,
       8, 5, 12, 9, 12, 5, 14, 6, 8, 13, 6, 5, 15, 13, 11, 11]
_KL = [0, 0x5a827999, 0x6ed9eba1, 0x8f1bbcdc, 0xa953fd4e]
_KR = [0x50a28be6, 0x5c4dd124, 0x6d703ef3, 0x7a6d76e9, 0]
_F = [lambda x, y, z: x ^ y ^ z,
      lambda x, y, z: (x & y) | (~x & z),
      lambda x, y, z: (x | ~y) ^ z,
      lambda x, y, z: (x & z) | (y & ~z),
      lambda x, y, z: x ^ (y | ~z)]


def ripemd160(data):
    """RIPEMD-160 in Python, because OpenSSL 3 often leaves it out of hashlib."""
    h = [0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476, 0xc3d2e1f0]
    msg = data + b"\x80" + b"\0" * ((55 - len(data)) % 64) + struct.pack("<Q", 8 * len(data))
    for off in range(0, len(msg), 64):
        x = struct.unpack("<16I", msg[off:off + 64])
        a, b, c, d, e = h
        aa, bb, cc, dd, ee = h
        for j in range(80):
            r = j // 16
            t = (_rol((a + _F[r](b, c, d) + x[_RL[j]] + _KL[r]) & 0xffffffff, _SL[j]) + e) & 0xffffffff
            a, e, d, c, b = e, d, _rol(c, 10), b, t
            t = (_rol((aa + _F[4 - r](bb, cc, dd) + x[_RR[j]] + _KR[r]) & 0xffffffff, _SR[j]) + ee) & 0xffffffff
            aa, ee, dd, cc, bb = ee, dd, _rol(cc, 10), bb, t
        h = [(h[1] + c + dd) & 0xffffffff, (h[2] + d + ee) & 0xffffffff,
             (h[3] + e + aa) & 0xffffffff, (h[4] + a + bb) & 0xffffffff,
             (h[0] + b + cc) & 0xffffffff]
    return struct.pack("<5I", *h)


def hash160(b):
    return ripemd160(sha256(b))


# A wrong hash here would send coins to an address nobody can spend from.
if ripemd160(b"abc").hex() != "8eb208f7e05d987a9b044a8e98c6b087f15a0bfc":
    raise ImportError("RIPEMD-160 self-test failed")


# --- secp256k1 ------------------------------------------------------------

P = 2**256 - 2**32 - 977
N = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141
G = (0x79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798,
     0x483ADA7726A3C4655DA4FBFC0E1108A8FD17B448A68554199C47D08FFB10D4B8)


def _add(p, q):
    if p is None:
        return q
    if q is None:
        return p
    if p[0] == q[0]:
        if (p[1] + q[1]) % P == 0:
            return None
        m = 3 * p[0] * p[0] * pow(2 * p[1], -1, P) % P
    else:
        m = (q[1] - p[1]) * pow(q[0] - p[0], -1, P) % P
    x = (m * m - p[0] - q[0]) % P
    return x, (m * (p[0] - x) - p[1]) % P


def _mul(k, p):
    r = None
    while k:
        if k & 1:
            r = _add(r, p)
        p = _add(p, p)
        k >>= 1
    return r


def new_key():
    return (secrets.randbelow(N - 1) + 1).to_bytes(32, "big")


def pubkey(key):
    x, y = _mul(int.from_bytes(key, "big"), G)
    return bytes([2 + (y & 1)]) + x.to_bytes(32, "big")


def is_pubkey(b):
    """True only for a compressed point that is really on the curve."""
    if len(b) != 33 or b[0] not in (2, 3):
        return False
    x = int.from_bytes(b[1:], "big")
    if x >= P:
        return False
    y2 = (pow(x, 3, P) + 7) % P
    return pow(y2, (P - 1) // 2, P) == 1


def _rfc6979(key, digest):
    z = (int.from_bytes(digest, "big") % N).to_bytes(32, "big")
    k, v = b"\0" * 32, b"\1" * 32
    for tag in (b"\0", b"\1"):
        k = hmac.new(k, v + tag + key + z, hashlib.sha256).digest()
        v = hmac.new(k, v, hashlib.sha256).digest()
    while True:
        v = hmac.new(k, v, hashlib.sha256).digest()
        n = int.from_bytes(v, "big")
        if 0 < n < N:
            yield n
        k = hmac.new(k, v + b"\0", hashlib.sha256).digest()
        v = hmac.new(k, v, hashlib.sha256).digest()


def _der_int(n):
    b = n.to_bytes(n.bit_length() // 8 + 1, "big")
    return b"\x02" + bytes([len(b)]) + b


def sign(key, digest):
    """Deterministic (RFC 6979), low-S, DER-encoded ECDSA signature."""
    d, z = int.from_bytes(key, "big"), int.from_bytes(digest, "big")
    for k in _rfc6979(key, digest):
        r = _mul(k, G)[0] % N
        s = pow(k, -1, N) * (z + r * d) % N
        if r and s:
            body = _der_int(r) + _der_int(min(s, N - s))
            return b"\x30" + bytes([len(body)]) + body


def _point(pub):
    x = int.from_bytes(pub[1:], "big")
    y = pow(pow(x, 3, P) + 7, (P + 1) // 4, P)
    return x, y if y & 1 == pub[0] & 1 else P - y


def verify(pub, digest, sig):
    """Check a signature. Accepts only the strict, low-S form that sign makes."""
    try:
        r_len = sig[3]
        r, s = sig[4:4 + r_len], sig[6 + r_len:]
        r, s = int.from_bytes(r, "big"), int.from_bytes(s, "big")
        body = _der_int(r) + _der_int(s)
    except IndexError:
        return False
    if sig != b"\x30" + bytes([len(body)]) + body or not (0 < r < N and 0 < s <= N // 2) or not is_pubkey(pub):
        return False
    w = pow(s, -1, N)
    z = int.from_bytes(digest, "big")
    point = _add(_mul(z * w % N, G), _mul(r * w % N, _point(pub)))
    return point is not None and point[0] % N == r


# --- script and contracts -------------------------------------------------

LOCKTIME_THRESHOLD = 500000000  # below this, nLockTime is a height
TX_VERSION = 1                  # NYC v1.3 nodes don't relay version 2
SEQ_RBF = 0xfffffffd            # replaceable, and lets nLockTime apply


def compact(n):
    if n < 0xfd:
        return bytes([n])
    if n <= 0xffff:
        return b"\xfd" + struct.pack("<H", n)
    return b"\xfe" + struct.pack("<I", n)


def push(b):
    if len(b) < 0x4c:
        return bytes([len(b)]) + b
    if len(b) <= 0xff:
        return b"\x4c" + bytes([len(b)]) + b
    raise ValueError("push too long")


def script_num(n):
    """Minimal CScriptNum encoding of a positive number."""
    return n.to_bytes(n.bit_length() // 8 + 1, "little")


def _claim_branch(secret_hash, claim_pub, refund_pub):
    if len(secret_hash) != 32 or not is_pubkey(claim_pub) or not is_pubkey(refund_pub):
        raise ValueError("bad contract parameters")
    # SIZE pins the secret to 32 bytes. Without it, a secret that one chain accepts
    # and another rejects as too long would let its owner take both sides.
    return (b"\x63"                                  # IF
            + b"\x82\x01\x20\x88"                    # SIZE 32 EQUALVERIFY
            + b"\xa8" + push(secret_hash) + b"\x88"  # SHA256 <hash> EQUALVERIFY
            + push(claim_pub) + b"\xac"              # <claim> CHECKSIG
            + b"\x67")                               # ELSE


def coin_contract(secret_hash, claim_pub, refund_pub, deadline):
    """The other coin: claim with the secret, or refund alone after the deadline (CLTV)."""
    if not LOCKTIME_THRESHOLD <= deadline < 0xffffffff:
        raise ValueError("the deadline must be a time")
    return (_claim_branch(secret_hash, claim_pub, refund_pub)
            + push(script_num(deadline)) + b"\xb1\x75"  # <deadline> CHECKLOCKTIMEVERIFY DROP
            + push(refund_pub) + b"\xac\x68")           # <refund> CHECKSIG ENDIF


def nyc_contract(secret_hash, claim_pub, refund_pub):
    """NYC: claim with the secret, or refund with both signatures.

    There is no time lock in the script, because NYC miners run versions that
    disagree about which script time locks exist. The refund is a transaction
    both people sign before the deposit is made, and its nLockTime holds it back.
    Every version since the first has enforced nLockTime.
    """
    return (_claim_branch(secret_hash, claim_pub, refund_pub)
            + push(refund_pub) + b"\xad"                 # <refund> CHECKSIGVERIFY
            + push(claim_pub) + b"\xac\x68")            # <claim> CHECKSIG ENDIF


def p2sh_script(redeem):
    return b"\xa9\x14" + hash160(redeem) + b"\x87"


def secret_from_scriptsig(script_sig, secret_hash):
    """Return the revealed secret, or None when the spend was a refund."""
    i = 0
    while i < len(script_sig):
        op = script_sig[i]
        i += 1
        if op == 0x4c and i < len(script_sig):
            op = script_sig[i]
            i += 1
        elif op >= 0x4c:
            continue
        item = script_sig[i:i + op]
        i += op
        if len(item) == 32 and sha256(item) == secret_hash:
            return item
    return None


# --- transactions ---------------------------------------------------------

ZEC_V5 = 0x80000005
ZEC_V5_GROUP = 0x26A7270A


def _b2b(person, data):
    return hashlib.blake2b(data, digest_size=32, person=person).digest()


class Spend:
    """One contract (or test) input paid to one output.

    style is how the chain hashes a transaction for signing: "legacy",
    "forkid" (Bitcoin Cash) or "zip244" (Zcash version 5 transactions).
    """

    def __init__(self, style, txid, vout, value, spent_spk, script_code,
                 out_spk, out_value, sequence=SEQ_RBF, locktime=0, branch_id=None,
                 extra_outputs=()):
        self.style, self.value, self.branch_id = style, value, branch_id
        self.outpoint = bytes.fromhex(txid)[::-1] + struct.pack("<I", vout)
        self.spent_spk, self.script_code = spent_spk, script_code
        self.sequence, self.locktime = sequence, locktime
        self.outs = [(out_value, out_spk)] + list(extra_outputs)
        if style == "zip244" and branch_id is None:
            raise ValueError("Zcash needs a consensus branch id")

    def _outputs(self):
        return b"".join(struct.pack("<q", v) + compact(len(s)) + s for v, s in self.outs)

    def _header(self):
        return struct.pack("<IIIII", ZEC_V5, ZEC_V5_GROUP, self.branch_id, self.locktime, 0)

    def serialize(self, script_sig=b""):
        body = (b"\x01" + self.outpoint + compact(len(script_sig)) + script_sig
                + struct.pack("<I", self.sequence) + compact(len(self.outs)) + self._outputs())
        if self.style == "zip244":
            return self._header() + body + b"\0\0\0"  # no Sapling, no Orchard
        return struct.pack("<I", TX_VERSION) + body + struct.pack("<I", self.locktime)

    def digest(self):
        """The hash to sign and the hash type byte that goes with it."""
        seq = struct.pack("<I", self.sequence)
        code = compact(len(self.script_code)) + self.script_code
        if self.style == "legacy":
            return hash256(self.serialize(self.script_code) + struct.pack("<I", 1)), 0x01
        if self.style == "forkid":
            return hash256(struct.pack("<I", TX_VERSION) + hash256(self.outpoint) + hash256(seq)
                           + self.outpoint + code + struct.pack("<q", self.value) + seq
                           + hash256(self._outputs())
                           + struct.pack("<II", self.locktime, 0x41)), 0x41
        if self.style == "zip244":
            amount = struct.pack("<q", self.value)
            spk = compact(len(self.spent_spk)) + self.spent_spk
            transparent = _b2b(b"ZTxIdTranspaHash", b"\x01"
                               + _b2b(b"ZTxIdPrevoutHash", self.outpoint)
                               + _b2b(b"ZTxTrAmountsHash", amount)
                               + _b2b(b"ZTxTrScriptsHash", spk)
                               + _b2b(b"ZTxIdSequencHash", seq)
                               + _b2b(b"ZTxIdOutputsHash", self._outputs())
                               + _b2b(b"Zcash___TxInHash", self.outpoint + amount + spk + seq))
            return _b2b(b"ZcashTxHash_" + struct.pack("<I", self.branch_id),
                        _b2b(b"ZTxIdHeadersHash", self._header()) + transparent
                        + _b2b(b"ZTxIdSaplingHash", b"") + _b2b(b"ZTxIdOrchardHash", b"")), 0x01
        raise ValueError(self.style)

    def signature(self, key):
        digest, hash_type = self.digest()
        return sign(key, digest) + bytes([hash_type])

    def claim(self, key, secret):
        return self.serialize(push(self.signature(key)) + push(secret) + b"\x51"
                              + push(self.script_code))

    def refund(self, key):
        return self.serialize(push(self.signature(key)) + b"\x00" + push(self.script_code))

    def joint_refund(self, key, other_signature):
        return self.serialize(push(other_signature) + push(self.signature(key)) + b"\x00"
                              + push(self.script_code))

    def plain(self, key):
        """Spend an ordinary P2PKH output."""
        return self.serialize(push(self.signature(key)) + push(pubkey(key)))

"""Offline, framed AES-256-GCM stream. Consume only after checking the final frame."""
import hmac
import json
import os
from pathlib import Path
import struct

from cryptography.hazmat.primitives.ciphers.aead import AESGCM

MAGIC = b"INST1\x00"
MAX = 16 * 1024 * 1024


def keyfile(path: Path, *, create=False):
    if create:
        with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "wb") as f:
            f.write(os.urandom(32))
    if path.is_symlink() or not path.is_file() or path.stat().st_mode & 0o077:
        raise ValueError("expected private key file with mode 0600")
    key = path.read_bytes()
    if len(key) != 32:
        raise ValueError("expected a 32 byte key")
    return key


def pack(obj):
    return json.dumps(obj, ensure_ascii=True, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def ident(key, *parts):
    return hmac.digest(key, b"instantia/id/v1\0" + pack(parts), "sha256").hex()


def _cipher(key, header, purpose):
    return AESGCM(hmac.digest(key, b"instantia/frame/v1\0" + header + pack(purpose), "sha256"))


def seal(path, key, purpose, records):
    header = MAGIC + os.urandom(32)
    cipher = _cipher(key, header, purpose)
    with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "wb") as f:
        f.write(header)
        n = 0

        def frame(record):
            if len(record) + 16 > MAX:
                raise ValueError("oversize record")
            enc = cipher.encrypt(n.to_bytes(12, "big"), record, header)
            f.write(struct.pack(">I", len(enc)) + enc)

        for item in records:
            frame(pack(item))
            n += 1
        frame(b"")


def unseal(path, key, purpose):
    records = []
    with open(path, "rb") as f:
        header = f.read(len(MAGIC) + 32)
        if not header.startswith(MAGIC):
            raise ValueError("invalid header")
        cipher = _cipher(key, header, purpose)
        while True:
            size = int.from_bytes(f.read(4), "big")
            if not 16 <= size <= MAX:
                raise ValueError("invalid frame size or missing end marker")
            payload = f.read(size)
            if len(payload) != size:
                raise ValueError("truncated frame")
            data = cipher.decrypt(len(records).to_bytes(12, "big"), payload, header)
            if not data:
                if f.read(1):
                    raise ValueError("unexpected trailing data")
                return records
            records.append(json.loads(data))

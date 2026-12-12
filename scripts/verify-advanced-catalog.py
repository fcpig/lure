"""Author-only reference solvers and bounded release checks for 022-024.

Reads only the shipped ZIPs when solving; expected answers and asset metadata
are independently checked against the maintained Go catalog afterwards.
Run from any directory: python scripts/verify-advanced-catalog.py
"""

import hashlib
import json
import math
from pathlib import Path
import re
import struct
import zipfile

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / "deploy/challenge-assets/catalog/v1"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def read_json(bundle, name):
    return json.loads(bundle.read(name))


def bezout(a, b):
    if b == 0:
        return a, 1, 0
    gcd, x, y = bezout(b, a % b)
    return gcd, y, x - (a // b) * y


def solve_rsa(bundle):
    digest = read_json(bundle, "case.json")["body_sha256"]
    records = [row for row in read_json(bundle, "deliveries.json")
               if row["state"] == "delivered" and row["body_sha256"] == digest]
    require(len(records) == 2, "RSA: expected exactly two matching deliveries")
    keys = {key["key_id"]: key for key in read_json(bundle, "keys.json")}
    first, second = [keys[row["key_id"]] for row in records]
    n = int(first["n_hex"], 16)
    require(n == int(second["n_hex"], 16), "RSA: moduli do not match")
    gcd, a, b = bezout(first["e"], second["e"])
    require(gcd == 1, "RSA: exponents are not coprime")
    c1, c2 = [int(row["ciphertext_hex"], 16) for row in records]
    require(math.gcd(c1, n) == math.gcd(c2, n) == 1, "RSA: modular inverse unavailable")
    m = pow(c1, a, n) * pow(c2, b, n) % n
    value = m.to_bytes((m.bit_length() + 7) // 8, "big")
    require(hashlib.sha256(value).hexdigest() == digest, "RSA: plaintext digest mismatch")
    require(pow(m, first["e"], n) == c1 and pow(m, second["e"], n) == c2,
            "RSA: re-encryption mismatch")
    return value


def solve_vm(bundle):
    program = bundle.read("program.bin")
    magic, width, count = struct.unpack_from("<4sHH", program)
    target = bundle.read("target.bin")
    require(magic == b"LVM1" and len(program) == 8 + 4 * count and len(target) == width,
            "VM: invalid header")
    state = list(target)
    instructions = list(struct.iter_unpack("BBBB", program[8:]))
    for op, a, b, reserved in reversed(instructions):
        require(reserved == 0 and a < width, "VM: invalid operands")
        if op == 0x31:
            state[a] ^= b
        elif op == 0x42:
            state[a] = (state[a] - b) % 256
        elif op == 0x53:
            require(1 <= b <= 7, "VM: invalid rotation")
            state[a] = ((state[a] >> b) | (state[a] << (8 - b))) % 256
        elif op == 0x64:
            require(b < width and a != b, "VM: noninvertible XOR")
            state[a] ^= state[b]
        elif op == 0x75:
            require(b < width, "VM: invalid swap")
            state[a], state[b] = state[b], state[a]
        else:
            raise ValueError(f"VM: unsupported opcode {op}")
    value = bytes(state)
    # This is the shipped, authored local interpreter, not external code.
    namespace = {"__name__": "reference_check"}
    exec(compile(bundle.read("vm.py"), "vm.py", "exec"), namespace)
    require(namespace["execute"](value, program) == target, "VM: original verifier rejected solution")
    wrong = bytes([value[0] ^ 1]) + value[1:]
    require(namespace["execute"](wrong, program) != target, "VM: wrong input was accepted")
    return value


def apply_patch(state, row):
    data = bytes.fromhex(row["data_hex"])
    start = row["offset"]
    require(0 <= start and start + len(data) <= len(state), "journal: out-of-range patch")
    require(row["mode"] in ("set", "xor"), "journal: unknown patch mode")
    for i, value in enumerate(data, start):
        state[i] = value if row["mode"] == "set" else state[i] ^ value


def recover_page(snapshot, rows, cut):
    seen = {}
    for row in rows:
        require(row["lsn"] not in seen or seen[row["lsn"]] == row, "journal: conflicting duplicate")
        seen[row["lsn"]] = row
    state = bytearray(snapshot)
    active = {}
    committed = []
    for lsn, row in sorted(seen.items()):
        if not 100 < lsn <= cut:
            continue
        tx, op = row["tx"], row["op"]
        if op == "BEGIN":
            require(tx not in active, "journal: transaction reused")
            active[tx] = {"writes": {}, "closed": False}
            continue
        require(tx in active and not active[tx]["closed"], "journal: invalid transaction lifecycle")
        transaction = active[tx]
        if op == "PATCH":
            transaction["writes"][lsn] = row
        elif op == "ABORT":
            transaction["closed"] = True
        elif op == "COMMIT":
            require(row["writes"] == list(transaction["writes"]), "journal: incomplete commit")
            for patch in transaction["writes"].values():
                apply_patch(state, patch)
            transaction["closed"] = True
            committed.append(tx)
        else:
            raise ValueError("journal: unknown operation")
    return state, committed


def solve_journal(bundle):
    rows = [json.loads(line) for line in bundle.read("journal.jsonl").splitlines()]
    export = read_json(bundle, "export.json")
    snapshot = bundle.read("snapshot.bin")
    state, committed = recover_page(snapshot, rows, export["at_lsn"])
    require(committed == ["A", "B", "E"], "journal: incorrect visible transactions")
    require(hashlib.sha256(state).hexdigest() == export["key_sha256"], "journal: key digest mismatch")
    # Two plausible wrong routes must fail the checkpoint, not yield another answer.
    late_state, _ = recover_page(snapshot, rows, max(row["lsn"] for row in rows))
    require(late_state != state, "journal: export cutoff has no effect")
    early_state = bytearray(snapshot)
    unique = {row["lsn"]: row for row in rows}
    for lsn, row in sorted(unique.items()):
        if lsn <= export["at_lsn"] and row["op"] == "PATCH" and row["tx"] in committed:
            apply_patch(early_state, row)
    require(early_state != state, "journal: commit order has no effect")
    nonce = bytes.fromhex(export["nonce_hex"])
    cipher = bytes.fromhex(export["ciphertext_hex"])
    value = bytearray()
    for offset in range(0, len(cipher), 32):
        block = hashlib.sha256(state + nonce + struct.pack(">I", offset // 32)).digest()
        value.extend(a ^ b for a, b in zip(cipher[offset:offset + 32], block))
    require(hashlib.sha256(value).hexdigest() == export["plain_sha256"], "journal: plaintext digest mismatch")
    return bytes(value)


def main():
    catalog = (ROOT / "apps/server/internal/database/container_catalog_v3.go").read_text(encoding="utf-8")
    checklist = json.loads((ROOT / "docs/challenge-solution-steps.json").read_text(encoding="utf-8"))
    steps = {item["code"]: item for item in checklist["challenges"]}
    for code, name, solve in [("022", "relay-audit.zip", solve_rsa),
                              ("023", "bytecode-checker.zip", solve_vm),
                              ("024", "journal-recovery.zip", solve_journal)]:
        path = ASSETS / code / name
        raw = path.read_bytes()
        pattern = rf'"catalog/v1/{code}/{re.escape(name)}", (\d+), "([0-9a-f]+)", "(flag\{{[^}}]+\}})"'
        match = re.search(pattern, catalog)
        require(match is not None, f"{code}: catalog entry missing")
        size, digest, expected = match.groups()
        require(len(raw) == int(size) and hashlib.sha256(raw).hexdigest() == digest,
                f"{code}: attachment metadata mismatch")
        require(len(raw) <= 20 * 1024 * 1024, f"{code}: asset exceeds size limit")
        require(code in steps and 1 <= len(steps[code]["steps"]) <= 3, f"{code}: release steps missing")
        with zipfile.ZipFile(path) as bundle:
            require(bundle.testzip() is None, f"{code}: damaged ZIP")
            for filename in bundle.namelist():
                require(b"flag{" not in bundle.read(filename), f"{code}: plaintext answer leaked in {filename}")
            answer = solve(bundle).decode("utf-8")
        require(answer == expected, f"{code}: solution differs from judging answer")
        print(f"{code}: solution, metadata, release steps and answer isolation OK")


if __name__ == "__main__":
    main()

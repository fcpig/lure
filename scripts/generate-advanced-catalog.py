"""Rebuild the three maintained hard exercises using only Python 3.11 stdlib.

Author-only source: never put this script or reference solutions in student ZIPs.
ZIP timestamps and input data are fixed, making attachment hashes reproducible.
"""

import hashlib
import json
import math
from pathlib import Path
import random
import struct
import zipfile

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / "deploy/challenge-assets/catalog/v1"
ANSWERS = {
    "022": "flag{8c136fab0927e451d60aab349f25e780}",
    "023": "flag{9de470b1628fac503a71c08e4bf9256d}",
    "024": "flag{ab740d26f391805ec6b9e42a15d0378f}",
}


def json_bytes(value):
    return (json.dumps(value, ensure_ascii=False, indent=2) + "\n").encode()


def archive(code, name, files):
    path = ASSETS / code / name
    path.parent.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as bundle:
        for filename, content in sorted(files.items()):
            info = zipfile.ZipInfo(filename, (2026, 9, 19, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = 3
            info.external_attr = 0o100644 << 16
            bundle.writestr(info, content.encode() if isinstance(content, str) else content)
    raw = path.read_bytes()
    print(f"{code}: {path.name}, {len(raw)} bytes, sha256={hashlib.sha256(raw).hexdigest()}")


def teaching_prime(label):
    """Deterministic 512-bit probable primes for public, synthetic teaching data."""
    candidate = int.from_bytes(hashlib.sha512(label.encode()).digest(), "big") | (1 << 511) | 1
    while True:
        d, s = candidate - 1, 0
        while d % 2 == 0:
            d //= 2
            s += 1
        rng = random.Random(candidate)
        probable = True
        for _ in range(40):
            x = pow(rng.randrange(2, candidate - 1), d, candidate)
            if x in (1, candidate - 1):
                continue
            for _ in range(s - 1):
                x = pow(x, 2, candidate)
                if x == candidate - 1:
                    break
            else:
                probable = False
                break
        if probable and all(math.gcd(e, candidate - 1) == 1 for e in (65537, 65539)):
            return candidate
        candidate += 2


def rsa_exercise():
    n = teaching_prime("lure-022-p") * teaching_prime("lure-022-q")
    target = ANSWERS["022"].encode()
    records = []
    for rid, digest_source, payload, key, e, state in [
        ("r-71", target, target, "relay-a", 65537, "delivered"),
        ("r-72", b"diagnostic sample", b"diagnostic sample", "relay-b", 65539, "delivered"),
        ("r-73", target, b"truncated upstream packet", "relay-b", 65539, "rejected"),
        ("r-74", target, target, "relay-b", 65539, "delivered"),
    ]:
        records.append({"record_id": rid, "key_id": key, "state": state,
                        "body_sha256": hashlib.sha256(digest_source).hexdigest(),
                        "ciphertext_hex": format(pow(int.from_bytes(payload, "big"), e, n), "x")})
    random.Random(22).shuffle(records)
    archive("022", "relay-audit.zip", {
        "README.txt": """双钥同文 / 离线密码审计
旧版转发服务为两个接收端分别加密同一份回执。私钥已经销毁，审计员只保留了公钥和投递日志。
任务：恢复 case.json 指定回执的原始 UTF-8 内容，提交其中唯一的 Flag。
交付文件：keys.json 为公钥，deliveries.json 为投递记录，case.json 为目标回执的摘要。
协议：m = int.from_bytes(原始 UTF-8 字节, 'big')；c = m**e mod n；本教学协议没有填充。
整数 n、c 用十六进制记录（无 0x），e 用十进制。保证 0 < m < n，m 与 n 互素。
state=delivered 表示成功记录，body_sha256 此时可信；rejected 行只保留了请求声明，不能证明实际投递。
恢复整数后按最短大端字节串解码，原文无前导零。SHA-256 针对原始字节，不包含尾部换行。
所有材料均为合成数据，不需要联网、私钥搜索或大整数分解。可使用 Python 3.11 标准库。
""",
        "keys.json": json_bytes([{"key_id": key, "n_hex": format(n, "x"), "e": e}
                                  for key, e in [("relay-a", 65537), ("relay-b", 65539)]]),
        "deliveries.json": json_bytes(records),
        "case.json": json_bytes({"body_sha256": hashlib.sha256(target).hexdigest(), "encoding": "UTF-8"}),
    })


VM_SOURCE = '''"""Toy local bytecode verifier. No network, subprocesses, or file writes."""
from pathlib import Path
import struct
import sys


def execute(value, program):
    magic, width, count = struct.unpack_from("<4sHH", program)
    if magic != b"LVM1" or len(program) != 8 + 4 * count or len(value) != width:
        raise ValueError("invalid program or input length")
    state = bytearray(value)
    for op, a, b, reserved in struct.iter_unpack("4B", program[8:]):
        if reserved != 0 or a >= width:
            raise ValueError("invalid instruction")
        if op == 0x31:
            state[a] ^= b
        elif op == 0x42:
            state[a] = (state[a] + b) & 255
        elif op == 0x53 and 1 <= b <= 7:
            state[a] = ((state[a] << b) | (state[a] >> (8 - b))) & 255
        elif op == 0x64 and b < width and a != b:
            state[a] ^= state[b]
        elif op == 0x75 and b < width:
            state[a], state[b] = state[b], state[a]
        else:
            raise ValueError("unknown opcode")
    return bytes(state)


if __name__ == "__main__":
    root = Path(__file__).resolve().parent
    candidate = sys.argv[1] if len(sys.argv) == 2 else input("candidate: ")
    try:
        valid = execute(candidate.encode("utf-8"), (root / "program.bin").read_bytes()) == (root / "target.bin").read_bytes()
    except ValueError:
        valid = False
    print("accepted" if valid else "rejected")
    sys.exit(0 if valid else 1)
'''


def vm_exercise():
    value = ANSWERS["023"].encode()
    width = len(value)
    rng = random.Random(230923)
    instructions = []
    for _ in range(4):
        for a in range(width):
            instructions.extend([(0x31, a, rng.randrange(1, 256), 0),
                                 (0x42, a, rng.randrange(1, 256), 0),
                                 (0x53, a, rng.randrange(1, 8), 0)])
        for a in range(width):
            instructions.append((0x64, a, (a + 1) % width, 0))
        for a in range(width - 1, 0, -1):
            instructions.append((0x75, a, rng.randrange(a + 1), 0))
    program = struct.pack("<4sHH", b"LVM1", width, len(instructions))
    program += b"".join(bytes(instruction) for instruction in instructions)
    namespace = {"__name__": "author_build"}
    exec(VM_SOURCE, namespace)
    target = namespace["execute"](value, program)
    archive("023", "bytecode-checker.zip", {
        "README.txt": """字节迷航 / 静态逆向
一个旧版校验器只留下解释器、指令流和最终状态，没有保存原始输入。
任务：恢复能让原始校验器输出 accepted 的 UTF-8 输入，并提交该输入中的唯一 Flag。
vm.py 是完整且可读的解释器；program.bin 是指令流；target.bin 是最终状态。
program.bin 头部依次是 4 字节 LVM1、2 字节输入长度、2 字节指令数，整数均为小端无符号。
之后每条指令占 4 字节：opcode、a、b、保留字节 0。具体语义以 vm.py 为准。
解释器对状态原地修改，字节算术按模 256 处理；输入无尾部换行。
程序不存在网络访问、环境检查或随机行为。无需修改校验器或猜测输入。
可只做静态分析；如需自验，使用 Python 3.11：python vm.py '你的候选输入'。
""",
        "vm.py": VM_SOURCE, "program.bin": program, "target.bin": target,
    })


def journal_exercise():
    snapshot = hashlib.sha256(b"lure-024-checkpoint").digest()
    records = []
    lsn = 100

    def event(tx, op, **fields):
        nonlocal lsn
        lsn += 1
        row = {"lsn": lsn, "tx": tx, "op": op, **fields}
        records.append(row)
        return lsn

    def patch(tx, offset, label, length, mode="xor"):
        return event(tx, "PATCH", offset=offset, mode=mode,
                     data_hex=hashlib.sha256(label.encode()).digest()[:length].hex())

    # Interleaved transactions; B's patch precedes A's commit but B commits later.
    event("A", "BEGIN")
    a1 = patch("A", 0, "A1", 16)
    event("B", "BEGIN")
    b1 = patch("B", 8, "B1", 16, mode="set")
    a2 = patch("A", 16, "A2", 16)
    event("A", "COMMIT", writes=[a1, a2])
    event("C", "BEGIN")
    patch("C", 0, "aborted", 32)
    event("C", "ABORT")
    event("B", "COMMIT", writes=[b1])
    event("D", "BEGIN")
    patch("D", 0, "open", 32)
    event("E", "BEGIN")
    e1 = patch("E", 0, "E1", 12)
    e2 = patch("E", 20, "E2", 12)
    event("E", "COMMIT", writes=[e1, e2])
    cut = lsn
    event("D", "COMMIT", writes=[112])  # Valid, but after the export cut.
    event("F", "BEGIN")
    f1 = patch("F", 0, "after export", 32)
    event("F", "COMMIT", writes=[f1])
    state = bytearray(snapshot)
    by_lsn = {row["lsn"]: row for row in records}
    for row in records:
        if row["op"] == "COMMIT" and row["lsn"] <= cut:
            for write_lsn in row["writes"]:
                write = by_lsn[write_lsn]
                for i, value in enumerate(bytes.fromhex(write["data_hex"])):
                    offset = write["offset"] + i
                    state[offset] = value if write["mode"] == "set" else state[offset] ^ value
    nonce = hashlib.sha256(b"lure-024-export-nonce").digest()[:16]
    value = ANSWERS["024"].encode()
    stream = b"".join(hashlib.sha256(bytes(state) + nonce + i.to_bytes(4, "big")).digest()
                      for i in range((len(value) + 31) // 32))
    cipher = bytes(a ^ b for a, b in zip(value, stream))
    records.extend([dict(records[1]), dict(records[9]), dict(records[14])])
    random.Random(24).shuffle(records)
    archive("024", "journal-recovery.zip", {
        "README.txt": """提交之前 / 离线事务取证
一次崩溃后，运维导出了检查点、乱序采集的事务日志和一份加密回执。
任务：恢复回执生成时的有效密钥页，解开 export.json 的回执，提交唯一 Flag。
这是专门用于教学的逻辑日志格式，不是 SQLite/PostgreSQL 的真实 WAL；无需数据库软件。
snapshot.bin：32 字节密钥页，表示 LSN=100 时的完整已提交状态，当时没有未完成事务。
journal.jsonl：日志序号 lsn 唯一、全局递增；采集文件乱序且可能重复。相同 lsn 的副本完全一致，去重后处理。
每个事务 tx 只使用一次，BEGIN 开始；PATCH 为私有待提交修改，ABORT 丢弃整个事务。
PATCH.offset 是从 0 开始的字节偏移；data_hex 解码为补丁字节。mode=xor 表示逐字节异或；mode=set 表示覆盖对应字节。所有补丁均在页内。
COMMIT.writes 完整列出该事务的 PATCH 序号，顺序就是应用顺序。
仅当 BEGIN、全部 PATCH、COMMIT 都存在且序号先后合法时，事务才完整。
完整事务在 COMMIT 的 lsn 才原子生效：按提交序号把全部补丁应用到当时的已提交页。
export.json 的 at_lsn 是导出时刻，包含这个序号；之后的提交、已中止或当时尚未提交的修改均不可见。
先验证恢复页的 SHA-256 等于 key_sha256，然后再解封回执。
教学封装格式（不是生产加密方案）：块 K_i = SHA256(32 字节密钥页 || nonce_hex 解码字节 || i 的 4 字节大端表示)，i 从 0 开始。
连接 K_0、K_1……，截取到密文长度，与 ciphertext_hex 解码字节逐字节异或，得到 UTF-8 回执。
plain_sha256 为回执原始字节的摘要，不包含尾部换行。所有 SHA-256 输出为小写十六进制。
仅需 Python 3.11 标准库，全部数据为合成教学材料。
""",
        "snapshot.bin": snapshot,
        "journal.jsonl": "".join(json.dumps(row, sort_keys=True) + "\n" for row in records),
        "export.json": json_bytes({"at_lsn": cut, "key_sha256": hashlib.sha256(state).hexdigest(),
                                    "nonce_hex": nonce.hex(), "ciphertext_hex": cipher.hex(),
                                    "plain_sha256": hashlib.sha256(value).hexdigest()}),
    })


if __name__ == "__main__":
    rsa_exercise()
    vm_exercise()
    journal_exercise()

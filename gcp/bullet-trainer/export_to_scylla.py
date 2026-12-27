#!/usr/bin/env python3
"""Wrap bullet's raw quantized.bin with Scylla's SCYLLANN header (v1, v2, or v3).

Supported layouts:
  v1 (32B header): (768 -> 256)x2 -> 1
    body: 394,756 B (total: 394,788 B)
  v2 (36B header): (768 -> 256)x2 -> 8 output buckets
    body: 401,952 B (total: 401,988 B)
  v3 (44B header): (768*K -> H)x2 -> B (optional horizontal king mirroring)
    body: (K*768*H*2) + (H*2) + (B*2*H*2) + (B*4)
"""
import argparse
import struct

MAGIC_HEADER = b"SCYLLANN"
INPUT_SIZE = 768
HIDDEN_SIZE = 256
QA = 255
QB = 64
SCALE = 400
FLAG_MIRROR_KING = 1
EXPECTED_BODY_V1 = 394_756
EXPECTED_BODY_V2 = 401_952


def expected_body_v3(hidden_size: int, output_buckets: int, king_buckets: int) -> int:
    return (
        king_buckets * INPUT_SIZE * hidden_size * 2
        + hidden_size * 2
        + output_buckets * 2 * hidden_size * 2
        + output_buckets * 4
    )


def transpose_l1w(body: bytes, hidden_size: int, output_buckets: int, king_buckets: int) -> bytes:
    """Transpose bullet's column-major l1w [2*H][B] -> Scylla's row-major [B][2*H]."""
    if output_buckets <= 1:
        return body
    l1w_offset = king_buckets * INPUT_SIZE * hidden_size * 2 + hidden_size * 2
    n_in = 2 * hidden_size
    l1w_bytes = n_in * output_buckets * 2
    src = struct.unpack(f"<{n_in * output_buckets}h", body[l1w_offset : l1w_offset + l1w_bytes])
    dst = [0] * (output_buckets * n_in)
    for b in range(output_buckets):
        for i in range(n_in):
            dst[b * n_in + i] = src[i * output_buckets + b]
    return body[:l1w_offset] + struct.pack(f"<{len(dst)}h", *dst) + body[l1w_offset + l1w_bytes :]


def wrap(
    raw_path: str,
    out_path: str,
    version: int = 0,
    hidden_size: int = HIDDEN_SIZE,
    output_buckets: int = 8,
    king_buckets: int = 1,
    mirror_king: bool = False,
) -> None:
    with open(raw_path, "rb") as f:
        body = f.read()

    if version == 0:
        exp_v3 = expected_body_v3(hidden_size, output_buckets, king_buckets)
        if king_buckets > 1 or hidden_size != HIDDEN_SIZE or mirror_king:
            version = 3
        elif EXPECTED_BODY_V2 <= len(body) <= EXPECTED_BODY_V2 + 64:
            version = 2
        elif EXPECTED_BODY_V1 <= len(body) <= EXPECTED_BODY_V1 + 64:
            version = 1
        elif exp_v3 <= len(body) <= exp_v3 + 64:
            version = 3
        else:
            raise ValueError(
                f"Cannot auto-detect format from {len(body)} raw bytes "
                f"(expected ~{EXPECTED_BODY_V1} for v1, ~{EXPECTED_BODY_V2} for v2, or ~{exp_v3} for v3)."
            )

    if version == 1:
        expected_body = EXPECTED_BODY_V1
        if len(body) < expected_body or len(body) > expected_body + 64:
            raise ValueError(f"Expected ~{expected_body} bytes for v1, got {len(body)}")
        body = body[:expected_body]
        # v1 always has 1 output bucket; no L1/L2 transpose needed.
        header = struct.pack(
            "<8sIIIIII",
            MAGIC_HEADER,
            1,
            INPUT_SIZE,
            HIDDEN_SIZE,
            QA,
            QB,
            SCALE,
        )
    elif version == 2:
        if output_buckets != 8:
            raise ValueError(f"v2 currently requires output_buckets=8, got {output_buckets}")
        expected_body = EXPECTED_BODY_V2
        if len(body) < expected_body or len(body) > expected_body + 64:
            raise ValueError(f"Expected ~{expected_body} bytes for v2, got {len(body)}")
        body = body[:expected_body]
        body = transpose_l1w(body, HIDDEN_SIZE, output_buckets, 1)
        header = struct.pack(
            "<8sIIIIIII",
            MAGIC_HEADER,
            2,
            INPUT_SIZE,
            HIDDEN_SIZE,
            QA,
            QB,
            SCALE,
            output_buckets,
        )
    elif version == 3:
        if hidden_size not in (256, 512):
            raise ValueError(f"v3 hidden_size must be 256 or 512, got {hidden_size}")
        if output_buckets not in (1, 8):
            raise ValueError(f"v3 output_buckets must be 1 or 8, got {output_buckets}")
        if king_buckets not in (1, 4, 8):
            raise ValueError(f"v3 king_buckets must be 1, 4, or 8, got {king_buckets}")
        expected_body = expected_body_v3(hidden_size, output_buckets, king_buckets)
        if len(body) < expected_body or len(body) > expected_body + 64:
            raise ValueError(f"Expected ~{expected_body} bytes for v3, got {len(body)}")
        body = body[:expected_body]
        body = transpose_l1w(body, hidden_size, output_buckets, king_buckets)
        flags = FLAG_MIRROR_KING if mirror_king else 0
        header = struct.pack(
            "<8sIIIIIIIII",
            MAGIC_HEADER,
            3,
            INPUT_SIZE,
            hidden_size,
            QA,
            QB,
            SCALE,
            output_buckets,
            king_buckets,
            flags,
        )
    else:
        raise ValueError(f"Unsupported version {version} (expected 1, 2, or 3)")

    with open(out_path, "wb") as f:
        f.write(header + body)
    print(f"Wrote v{version} {out_path} ({len(header) + len(body)} bytes)")


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("raw_bin", help="bullet checkpoints/.../quantised.bin")
    p.add_argument("out_nnue", help="Output Scylla .nnue path")
    p.add_argument("--version", type=int, default=0, help="Format version (1, 2, 3, or 0=auto)")
    p.add_argument("--hidden-size", type=int, default=256, help="L1 hidden size for v3 (256 or 512)")
    p.add_argument("--output-buckets", type=int, default=8, help="Output buckets for v2/v3 (1 or 8)")
    p.add_argument("--king-buckets", type=int, default=1, help="King buckets for v3 (1, 4, or 8)")
    p.add_argument("--mirror-king", action="store_true", help="Enable horizontal king mirroring flag for v3")
    args = p.parse_args()
    wrap(
        args.raw_bin,
        args.out_nnue,
        version=args.version,
        hidden_size=args.hidden_size,
        output_buckets=args.output_buckets,
        king_buckets=args.king_buckets,
        mirror_king=args.mirror_king,
    )

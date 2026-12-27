#!/usr/bin/env python3
"""Convert Scylla 32-byte .bin shards into bullet-compatible 32-byte ChessBoard format.

Scylla SampleRecord (32 bytes, little-endian, White perspective):
  occupancy: u64 | pieces: [u8; 16] (nibbles 0..5=W, 6..11=B, 0x0F=empty) | stm: u8
  castling: u8 | white_score: i16 | white_result: u8 (0=L,1=D,2=W) | ply: u8 | ep_sq: u8 | rule50: u8

bulletformat ChessBoard (32 bytes, little-endian, Side-to-Move perspective):
  occ: u64 (vertically flipped if Black to move)
  pcs: [u8; 16] (ascending occ order; nibbles 0..5=STM, 8..13=NTM, 0=empty)
  score: i16 (STM) | result: u8 (0=L,1=D,2=W STM) | ksq: u8 (STM) | opp_ksq: u8 (flipped) | extra: [u8; 3]
"""
import argparse
import numpy as np

MAX_PIECES = 32

SCYLLA_DTYPE = np.dtype([
    ("occupancy", "<u8"),
    ("pieces", "u1", (16,)),
    ("stm", "u1"),
    ("castling", "u1"),
    ("white_score", "<i2"),
    ("white_result", "u1"),
    ("ply", "u1"),
    ("ep_sq", "u1"),
    ("rule50", "u1"),
])

BULLET_DTYPE = np.dtype([
    ("occupancy", "<u8"),
    ("pieces", "u1", (16,)),
    ("score", "<i2"),
    ("result", "u1"),
    ("ksq", "u1"),
    ("opp_ksq", "u1"),
    ("extra", "u1", (3,)),
])


def _unpack_squares(occ: np.ndarray) -> np.ndarray:
    """Return (B, 32) ascending occupied square indices (0..63), padded with 64."""
    b = len(occ)
    occ_bytes = np.ascontiguousarray(occ).view(np.uint8).reshape(b, 8)
    bits = np.unpackbits(occ_bytes, axis=1, bitorder="little")  # (B, 64)
    ranks = np.minimum(np.cumsum(bits, axis=1) - 1, MAX_PIECES - 1)
    slot = np.where(bits == 1, ranks, MAX_PIECES)
    squares = np.full((b, MAX_PIECES + 1), 64, dtype=np.uint8)
    squares[np.arange(b)[:, None], slot] = np.arange(64, dtype=np.uint8)[None, :]
    return squares[:, :MAX_PIECES]


def convert_chunk(rec: np.ndarray) -> np.ndarray:
    """Convert a chunk of Scylla SampleRecords into bulletformat ChessBoard records."""
    b = len(rec)
    out = np.zeros(b, dtype=BULLET_DTYPE)
    if b == 0:
        return out

    occ = np.ascontiguousarray(rec["occupancy"], dtype="<u8")
    squares = _unpack_squares(occ)  # (B, 32), ascending a1..h8, padded with 64
    valid = squares < 64

    # Unpack Scylla piece nibbles: 0..5 (W), 6..11 (B), 0x0F (empty)
    # -> bulletformat nibbles: 0..5 (W), 8..13 (B), 0 (empty)
    raw_p = rec["pieces"]
    nibbles = np.empty((b, MAX_PIECES), dtype=np.uint8)
    nibbles[:, 0::2] = raw_p & 0x0F
    nibbles[:, 1::2] = (raw_p >> 4) & 0x0F
    pc = np.where(
        valid & (nibbles != 0x0F),
        np.where(nibbles >= 6, (nibbles - 6) | 8, nibbles),
        0,
    ).astype(np.uint8)

    is_black = rec["stm"] == 1

    # Flip Black-to-move boards to Side-to-Move perspective:
    # 1. Vertically flip occupancy (byte-swap reverses ranks 0..7 while preserving files a..h)
    occ_stm = np.where(is_black, occ.byteswap(), occ)

    # 2. Flip squares (sq ^ 56) and swap piece colors (pc ^ 8) on Black-to-move rows
    sq_stm = np.where(is_black[:, None] & valid, squares ^ 56, squares)
    pc_stm = np.where(is_black[:, None] & valid, pc ^ 8, pc)

    # 3. Re-sort pieces into ascending square order of the flipped occupancy
    if np.any(is_black):
        b_idx = np.flatnonzero(is_black)
        order = np.argsort(sq_stm[b_idx], axis=1, kind="stable")
        sq_stm[b_idx] = np.take_along_axis(sq_stm[b_idx], order, axis=1)
        pc_stm[b_idx] = np.take_along_axis(pc_stm[b_idx], order, axis=1)

    # 4. Pack pieces back into 16 bytes (low nibble first)
    out["occupancy"] = occ_stm
    out["pieces"] = (pc_stm[:, 0::2] | (pc_stm[:, 1::2] << 4)).astype("u1")

    # 5. Flip evaluation score and game outcome to Side-to-Move perspective
    out["score"] = np.where(is_black, -rec["white_score"], rec["white_score"]).astype("<i2")
    out["result"] = np.where(is_black, 2 - rec["white_result"], rec["white_result"]).astype("u1")

    # 6. Populate STM king square (piece 5) and opponent king square (piece 13, flipped)
    stm_k_mask = valid & (pc_stm == 5)
    opp_k_mask = valid & (pc_stm == 13)
    out["ksq"] = (sq_stm * stm_k_mask).sum(axis=1).astype("u1")
    out["opp_ksq"] = ((sq_stm ^ 56) * opp_k_mask).sum(axis=1).astype("u1")

    return out


def convert(in_path: str, out_path: str, chunk_size: int = 500_000) -> int:
    src = np.memmap(in_path, dtype=SCYLLA_DTYPE, mode="r")
    n = len(src)
    with open(out_path, "wb") as fout:
        for start in range(0, n, chunk_size):
            rec = src[start:start + chunk_size]
            fout.write(convert_chunk(rec).tobytes())
    return n


def main() -> None:
    p = argparse.ArgumentParser()
    p.add_argument("input", help="Input Scylla .bin shard")
    p.add_argument("output", help="Output bullet .bin file")
    args = p.parse_args()
    count = convert(args.input, args.output)
    print(f"Converted {count:,} positions -> {args.output}")


if __name__ == "__main__":
    main()

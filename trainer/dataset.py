import glob
import os
from typing import Iterator, List, Optional, Sequence, Tuple, Union

import numpy as np
import torch

PADDING_INDEX = 768
MAX_PIECES = 32

KING_BUCKET_TABLE_8 = np.array([
    0, 1, 2, 3, 3, 2, 1, 0,
    4, 4, 5, 5, 5, 5, 4, 4,
    6, 6, 6, 6, 6, 6, 6, 6,
    6, 6, 6, 6, 6, 6, 6, 6,
    7, 7, 7, 7, 7, 7, 7, 7,
    7, 7, 7, 7, 7, 7, 7, 7,
    7, 7, 7, 7, 7, 7, 7, 7,
    7, 7, 7, 7, 7, 7, 7, 7,
], dtype=np.int64)

KING_BUCKET_TABLE_4 = np.array([
    0, 0, 1, 1, 1, 1, 0, 0,
    0, 0, 1, 1, 1, 1, 0, 0,
    2, 2, 2, 2, 2, 2, 2, 2,
    2, 2, 2, 2, 2, 2, 2, 2,
    3, 3, 3, 3, 3, 3, 3, 3,
    3, 3, 3, 3, 3, 3, 3, 3,
    3, 3, 3, 3, 3, 3, 3, 3,
    3, 3, 3, 3, 3, 3, 3, 3,
], dtype=np.int64)


def _king_buckets_for(p_king_sq: np.ndarray, num_king_buckets: int) -> np.ndarray:
    if num_king_buckets == 8:
        return KING_BUCKET_TABLE_8[p_king_sq & 63]
    if num_king_buckets == 4:
        return KING_BUCKET_TABLE_4[p_king_sq & 63]
    return np.zeros_like(p_king_sq)

SAMPLE_DTYPE = np.dtype([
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
assert SAMPLE_DTYPE.itemsize == 32, f"Expected SAMPLE_DTYPE itemsize 32, got {SAMPLE_DTYPE.itemsize}"


def expand_shard_paths(paths: Union[str, Sequence[str]]) -> List[str]:
    if isinstance(paths, str):
        raw_items = paths.split(",")
    else:
        raw_items = []
        for item in paths:
            raw_items.extend(str(item).split(","))

    resolved: List[str] = []
    for item in raw_items:
        p = item.strip()
        if not p:
            continue
        if glob.has_magic(p):
            matches = sorted(glob.glob(p))
            if not matches:
                raise FileNotFoundError(f"No shard files matched pattern: {p}")
            resolved.extend(matches)
        else:
            if not os.path.isfile(p):
                raise FileNotFoundError(f"Shard file not found: {p}")
            resolved.append(p)

    if not resolved:
        raise ValueError("No input .bin shard paths provided")
    return resolved


def decode_records(
    records: np.ndarray,
    king_buckets: int = 1,
    mirror_king: bool = False,
) -> Tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
    """Vectorized NumPy decoder from packed 32-byte SampleRecords to STM-oriented tensors."""
    if king_buckets not in (1, 4, 8):
        raise ValueError(f"king_buckets must be 1, 4, or 8, got {king_buckets}")
    padding_idx = PADDING_INDEX * king_buckets
    b = len(records)
    if b == 0:
        empty_idx = np.empty((0, MAX_PIECES), dtype=np.int64)
        empty_f = np.empty((0,), dtype=np.float32)
        return empty_idx, empty_idx.copy(), empty_f, empty_f.copy()

    # 1. Unpack occupancy bitboards into ascending square indices (B, 32), padded with 64.
    occ_bytes = np.ascontiguousarray(records["occupancy"]).view(np.uint8).reshape(b, 8)
    bits = np.unpackbits(occ_bytes, axis=1, bitorder="little")  # (B, 64)
    ranks = np.minimum(np.cumsum(bits, axis=1) - 1, MAX_PIECES - 1)
    slot = np.where(bits == 1, ranks, MAX_PIECES)
    squares = np.full((b, MAX_PIECES + 1), 64, dtype=np.int64)
    squares[np.arange(b)[:, None], slot] = np.arange(64, dtype=np.int64)[None, :]
    squares = squares[:, :MAX_PIECES]  # (B, 32)

    # 2. Unpack piece nibbles (ascending occupancy order; unused slots are 0x0F).
    nibbles = np.empty((b, MAX_PIECES), dtype=np.int64)
    nibbles[:, 0::2] = records["pieces"] & 0x0F
    nibbles[:, 1::2] = (records["pieces"] >> 4) & 0x0F
    valid = squares < 64

    if king_buckets > 1 or mirror_king:
        wk_mask = valid & (nibbles == 5)
        bk_mask = valid & (nibbles == 11)
        w_king_sq = np.where(wk_mask, squares, 0).max(axis=1)
        b_king_sq = np.where(bk_mask, squares, 0).max(axis=1) ^ 56

        w_sq = squares.copy()
        b_sq = squares ^ 56
        if mirror_king:
            w_mirror = (w_king_sq & 7) >= 4
            b_mirror = (b_king_sq & 7) >= 4
            w_sq = np.where(w_mirror[:, None], w_sq ^ 7, w_sq)
            b_sq = np.where(b_mirror[:, None], b_sq ^ 7, b_sq)
        w_bucket = _king_buckets_for(w_king_sq, king_buckets)[:, None] * PADDING_INDEX
        b_bucket = _king_buckets_for(b_king_sq, king_buckets)[:, None] * PADDING_INDEX
        w_feat = np.where(valid, w_bucket + nibbles * 64 + w_sq, padding_idx)
        b_feat = np.where(valid, b_bucket + ((nibbles + 6) % 12) * 64 + b_sq, padding_idx)
    else:
        w_feat = np.where(valid, nibbles * 64 + squares, padding_idx)
        b_feat = np.where(valid, ((nibbles + 6) % 12) * 64 + (squares ^ 56), padding_idx)

    # 3. Perspective orientation: flip both features and labels for Black-to-move (Doc 6 #11).
    is_black = records["stm"] == 1
    us_idx = np.where(is_black[:, None], b_feat, w_feat)
    them_idx = np.where(is_black[:, None], w_feat, b_feat)

    w_score = records["white_score"].astype(np.float32)
    w_wdl = records["white_result"].astype(np.float32) * 0.5
    stm_score = np.where(is_black, -w_score, w_score).astype(np.float32, copy=False)
    stm_wdl = np.where(is_black, 1.0 - w_wdl, w_wdl).astype(np.float32, copy=False)

    return us_idx, them_idx, stm_score, stm_wdl


class BinarySampleDataset:
    """Memory-mapped reader over one or more 32-byte packed Scylla self-play shards."""

    def __init__(
        self,
        paths: Union[str, Sequence[str]],
        king_buckets: int = 1,
        mirror_king: bool = False,
    ) -> None:
        self.king_buckets = king_buckets
        self.mirror_king = mirror_king
        self.paths: List[str] = expand_shard_paths(paths)
        self.shards: List[np.memmap] = []
        ends: List[int] = []
        total = 0

        for path in self.paths:
            file_size = os.path.getsize(path)
            if file_size == 0:
                continue
            if file_size % SAMPLE_DTYPE.itemsize != 0:
                raise ValueError(
                    f"Shard {path} size {file_size} is not a multiple of {SAMPLE_DTYPE.itemsize}"
                )
            count = file_size // SAMPLE_DTYPE.itemsize
            mm = np.memmap(path, dtype=SAMPLE_DTYPE, mode="r", shape=(count,))
            self.shards.append(mm)
            total += count
            ends.append(total)

        self.shard_ends = np.asarray(ends, dtype=np.int64)
        self.shard_starts = np.concatenate(
            [np.zeros(1, dtype=np.int64), self.shard_ends[:-1]]
        ) if len(ends) > 0 else np.empty((0,), dtype=np.int64)
        self.total_samples = total

    def __len__(self) -> int:
        return self.total_samples

    def _gather_records(self, indices: np.ndarray) -> np.ndarray:
        if len(indices) == 0:
            return np.empty((0,), dtype=SAMPLE_DTYPE)
        if len(self.shards) == 1:
            return self.shards[0][indices]

        out = np.empty(len(indices), dtype=SAMPLE_DTYPE)
        shard_ids = np.searchsorted(self.shard_ends, indices, side="right")
        for s_idx, mm in enumerate(self.shards):
            mask = shard_ids == s_idx
            if np.any(mask):
                out[mask] = mm[indices[mask] - self.shard_starts[s_idx]]
        return out

    def get_batch(
        self, indices: np.ndarray
    ) -> Tuple[torch.Tensor, torch.Tensor, torch.Tensor, torch.Tensor]:
        idx = np.asarray(indices, dtype=np.int64)
        records = self._gather_records(idx)
        us_idx, them_idx, stm_score, stm_wdl = decode_records(
            records,
            king_buckets=self.king_buckets,
            mirror_king=self.mirror_king,
        )
        return (
            torch.from_numpy(us_idx),
            torch.from_numpy(them_idx),
            torch.from_numpy(stm_score),
            torch.from_numpy(stm_wdl),
        )

    def iter_batches(
        self,
        batch_size: int,
        indices: Optional[np.ndarray] = None,
        shuffle: bool = True,
        rng: Optional[np.random.Generator] = None,
    ) -> Iterator[Tuple[torch.Tensor, torch.Tensor, torch.Tensor, torch.Tensor]]:
        if batch_size <= 0:
            raise ValueError(f"batch_size must be > 0, got {batch_size}")
        if indices is None:
            order = np.arange(self.total_samples, dtype=np.int64)
        else:
            order = np.array(indices, dtype=np.int64, copy=True)
        if shuffle and len(order) > 1:
            gen = rng if rng is not None else np.random.default_rng()
            gen.shuffle(order)

        for start in range(0, len(order), batch_size):
            yield self.get_batch(order[start : start + batch_size])

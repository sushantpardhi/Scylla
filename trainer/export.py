import os
import struct

import torch

from model import HIDDEN_SIZE, INPUT_SIZE, QA, QB, SCALE, ScyllaNNUE

MAGIC_HEADER = b"SCYLLANN"
FORMAT_VERSION = 1
FORMAT_VERSION_V2 = 2
FORMAT_VERSION_V3 = 3
FLAG_MIRROR_KING = 1
EXPECTED_FILE_SIZE = 394788     # 32 + (768*256*2) + (256*2) + (512*2) + 4
EXPECTED_FILE_SIZE_V2 = 401988  # 36 + (768*256*2) + (256*2) + (8*512*2) + (8*4)


def export_nnue(model: ScyllaNNUE, out_path: str) -> None:
    """Quantize and export a ScyllaNNUE model to Scylla v1, v2, or v3 .nnue format."""
    model.clamp_weights()
    hidden_size = model.hidden_size
    output_buckets = model.output_buckets
    king_buckets = getattr(model, "king_buckets", 1)
    mirror_king = bool(getattr(model, "mirror_king", False))
    num_features = INPUT_SIZE * king_buckets

    w1 = (
        torch.round(model.ft.weight.detach().cpu()[:num_features] * float(QA))
        .to(torch.int16)
        .numpy()
    )
    assert w1.shape == (num_features, hidden_size), (
        f"Expected w1 shape ({num_features}, {hidden_size}), got {w1.shape}"
    )

    b1 = (
        torch.round(model.ft_bias.detach().cpu() * float(QA))
        .to(torch.int16)
        .numpy()
    )
    assert b1.shape == (hidden_size,), f"Expected b1 shape ({hidden_size},), got {b1.shape}"

    w2 = (
        torch.round(model.l2.weight.detach().cpu() * float(QB))
        .to(torch.int16)
        .numpy()
    )
    assert w2.shape == (output_buckets, 2 * hidden_size), (
        f"Expected w2 shape ({output_buckets}, {2 * hidden_size}), got {w2.shape}"
    )

    b2 = (
        torch.round(model.l2.bias.detach().cpu() * float(QA * QB))
        .to(torch.int32)
        .numpy()
    )
    assert b2.shape == (output_buckets,), f"Expected b2 shape ({output_buckets},), got {b2.shape}"

    if output_buckets == 1 and hidden_size == HIDDEN_SIZE and king_buckets == 1 and not mirror_king:
        header = struct.pack(
            "<8sIIIIII",
            MAGIC_HEADER,
            FORMAT_VERSION,
            INPUT_SIZE,
            hidden_size,
            QA,
            QB,
            int(SCALE),
        )
        expected_size = EXPECTED_FILE_SIZE
    elif output_buckets == 8 and hidden_size == HIDDEN_SIZE and king_buckets == 1 and not mirror_king:
        header = struct.pack(
            "<8sIIIIIII",
            MAGIC_HEADER,
            FORMAT_VERSION_V2,
            INPUT_SIZE,
            hidden_size,
            QA,
            QB,
            int(SCALE),
            output_buckets,
        )
        expected_size = EXPECTED_FILE_SIZE_V2
    else:
        flags = FLAG_MIRROR_KING if mirror_king else 0
        header = struct.pack(
            "<8sIIIIIIIII",
            MAGIC_HEADER,
            FORMAT_VERSION_V3,
            INPUT_SIZE,
            hidden_size,
            QA,
            QB,
            int(SCALE),
            output_buckets,
            king_buckets,
            flags,
        )
        expected_size = (
            44
            + num_features * hidden_size * 2
            + hidden_size * 2
            + output_buckets * 2 * hidden_size * 2
            + output_buckets * 4
        )

    payload = (
        header
        + w1.astype("<i2", copy=False).tobytes(order="C")
        + b1.astype("<i2", copy=False).tobytes(order="C")
        + w2.astype("<i2", copy=False).tobytes(order="C")
        + b2.astype("<i4", copy=False).tobytes(order="C")
    )
    assert len(payload) == expected_size, (
        f"Expected {expected_size} bytes, got {len(payload)}"
    )

    parent = os.path.dirname(out_path)
    if parent:
        os.makedirs(parent, exist_ok=True)
    with open(out_path, "wb") as f:
        f.write(payload)

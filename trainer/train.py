import argparse
import math
import os
import random
from typing import Dict, List, Optional, Sequence, Tuple

import numpy as np
import torch

from dataset import BinarySampleDataset
from export import export_nnue
from model import ScyllaNNUE, wdl_mse_loss


def seed_everything(seed: int) -> None:
    random.seed(seed)
    np.random.seed(seed)
    torch.manual_seed(seed)
    if torch.cuda.is_available():
        torch.cuda.manual_seed_all(seed)


def select_device(requested: str = "auto") -> torch.device:
    req = requested.lower().strip()
    if req != "auto":
        return torch.device(req)
    if torch.cuda.is_available():
        return torch.device("cuda")
    if hasattr(torch.backends, "mps") and torch.backends.mps.is_available():
        return torch.device("mps")
    return torch.device("cpu")


def split_indices(
    num_samples: int, val_split: float, seed: int
) -> Tuple[np.ndarray, np.ndarray]:
    if num_samples <= 0:
        raise ValueError("Dataset is empty (0 positions)")
    if not (0.0 <= val_split < 1.0):
        raise ValueError(f"val_split must be in [0.0, 1.0), got {val_split}")

    if val_split == 0.0 or num_samples == 1:
        return np.random.default_rng(seed).permutation(num_samples), np.empty((0,), dtype=np.int64)

    # Split validation by contiguous tail block to avoid leaking same-game positions (E-8).
    val_count = int(round(num_samples * val_split))
    val_count = max(1, min(num_samples - 1, val_count))
    split_at = num_samples - val_count
    train_idx = np.random.default_rng(seed).permutation(split_at)
    val_idx = np.arange(split_at, num_samples, dtype=np.int64)
    return train_idx, val_idx


def load_checkpoint(model: ScyllaNNUE, path: str, device: torch.device) -> None:
    state = torch.load(path, map_location=device, weights_only=True)
    if isinstance(state, dict) and "model_state_dict" in state:
        state = state["model_state_dict"]
    model.load_state_dict(state)
    model.clamp_weights()


def evaluate_dataset(
    model: ScyllaNNUE,
    dataset: BinarySampleDataset,
    indices: np.ndarray,
    batch_size: int,
    lambda_eval: float,
    device: torch.device,
) -> float:
    if len(indices) == 0:
        return 0.0
    model.eval()
    total_loss = 0.0
    total_count = 0
    with torch.no_grad():
        for us_idx, them_idx, stm_score, stm_wdl in dataset.iter_batches(
            batch_size=batch_size, indices=indices, shuffle=False
        ):
            us_idx = us_idx.to(device)
            them_idx = them_idx.to(device)
            stm_score = stm_score.to(device)
            stm_wdl = stm_wdl.to(device)

            pred_cp = model(us_idx, them_idx)
            loss = wdl_mse_loss(pred_cp, stm_score, stm_wdl, lambda_eval=lambda_eval)
            bs = us_idx.shape[0]
            total_loss += float(loss.item()) * bs
            total_count += bs
    return total_loss / total_count


def train_model(
    data_paths: Sequence[str],
    out_path: str,
    checkpoint_out: Optional[str] = None,
    init_model: Optional[str] = None,
    epochs: int = 20,
    batch_size: int = 16384,
    lr: Optional[float] = None,
    lambda_eval: float = 0.75,
    val_split: float = 0.05,
    seed: int = 42,
    device_name: str = "auto",
    output_buckets: int = 1,
    hidden_size: int = 256,
    king_buckets: int = 1,
    mirror_king: bool = False,
) -> Dict[str, float]:
    if epochs <= 0:
        raise ValueError(f"epochs must be > 0, got {epochs}")
    if batch_size <= 0:
        raise ValueError(f"batch_size must be > 0, got {batch_size}")

    seed_everything(seed)
    device = select_device(device_name)

    dataset = BinarySampleDataset(
        data_paths,
        king_buckets=king_buckets,
        mirror_king=mirror_king,
    )
    n_total = len(dataset)
    if n_total == 0:
        raise ValueError("No training positions found in input shard(s)")

    train_idx, val_idx = split_indices(n_total, val_split=val_split, seed=seed)

    model = ScyllaNNUE(
        hidden_size=hidden_size,
        output_buckets=output_buckets,
        king_buckets=king_buckets,
        mirror_king=mirror_king,
    ).to(device)
    if init_model:
        load_checkpoint(model, init_model, device)

    effective_lr = lr if lr is not None else (3e-4 if init_model else 1e-3)
    optimizer = torch.optim.AdamW(model.parameters(), lr=effective_lr, weight_decay=1e-5)

    steps_per_epoch = math.ceil(len(train_idx) / batch_size)
    total_steps = max(1, epochs * steps_per_epoch)
    eta_min = min(1e-5, effective_lr)
    scheduler = torch.optim.lr_scheduler.CosineAnnealingLR(
        optimizer, T_max=total_steps, eta_min=eta_min
    )

    rng = np.random.default_rng(seed)
    train_loss = 0.0
    val_loss = 0.0

    for _epoch in range(epochs):
        model.train()
        epoch_loss_sum = 0.0
        epoch_count = 0

        for us_idx, them_idx, stm_score, stm_wdl in dataset.iter_batches(
            batch_size=batch_size, indices=train_idx, shuffle=True, rng=rng
        ):
            us_idx = us_idx.to(device)
            them_idx = them_idx.to(device)
            stm_score = stm_score.to(device)
            stm_wdl = stm_wdl.to(device)

            optimizer.zero_grad(set_to_none=True)
            pred_cp = model(us_idx, them_idx)
            loss = wdl_mse_loss(pred_cp, stm_score, stm_wdl, lambda_eval=lambda_eval)
            loss.backward()
            optimizer.step()
            model.clamp_weights()
            scheduler.step()

            bs = us_idx.shape[0]
            epoch_loss_sum += float(loss.item()) * bs
            epoch_count += bs

        train_loss = epoch_loss_sum / epoch_count
        if len(val_idx) > 0:
            val_loss = evaluate_dataset(
                model, dataset, val_idx, batch_size, lambda_eval, device
            )
        else:
            val_loss = train_loss

    export_nnue(model, out_path)

    if checkpoint_out:
        ckpt_parent = os.path.dirname(checkpoint_out)
        if ckpt_parent:
            os.makedirs(ckpt_parent, exist_ok=True)
        torch.save(model.state_dict(), checkpoint_out)

    return {
        "train_loss": train_loss,
        "val_loss": val_loss,
        "positions": n_total,
    }


def build_arg_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Train ScyllaNNUE with blended WDL sigmoid MSE loss and export .nnue weights."
    )
    parser.add_argument(
        "--data",
        nargs="+",
        required=True,
        help="One or more packed 32-byte .bin self-play shard paths.",
    )
    parser.add_argument(
        "--out",
        required=True,
        help="Output path for quantized .nnue weights (394,788 bytes).",
    )
    parser.add_argument(
        "--checkpoint-out",
        default=None,
        help="Optional output path for PyTorch .pt state_dict checkpoint.",
    )
    parser.add_argument(
        "--init-model",
        default=None,
        help="Optional .pt checkpoint path to initialize weights for RL fine-tuning.",
    )
    parser.add_argument("--epochs", type=int, default=20, help="Number of training epochs.")
    parser.add_argument("--batch-size", type=int, default=16384, help="Training batch size.")
    parser.add_argument(
        "--lr",
        type=float,
        default=None,
        help="Initial learning rate (default: 1e-3 scratch, 3e-4 with --init-model).",
    )
    parser.add_argument(
        "--lambda-eval",
        type=float,
        default=0.75,
        help="Blend factor for search eval WDL vs game outcome WDL.",
    )
    parser.add_argument(
        "--val-split",
        type=float,
        default=0.05,
        help="Fraction of positions reserved for validation.",
    )
    parser.add_argument("--seed", type=int, default=42, help="Random seed.")
    parser.add_argument(
        "--device",
        default="auto",
        help="Training device: auto, cuda, mps, or cpu.",
    )
    parser.add_argument(
        "--output-buckets",
        type=int,
        default=1,
        choices=(1, 8),
        help="Number of material output buckets (1=v1 legacy, 8=v2/v3).",
    )
    parser.add_argument(
        "--hidden-size",
        type=int,
        default=256,
        choices=(256, 512),
        help="Hidden layer size per perspective (256=v1/v2/v3, 512=v3).",
    )
    parser.add_argument(
        "--king-buckets",
        type=int,
        default=1,
        choices=(1, 4, 8),
        help="Number of king input buckets (1=v1/v2/v3, 4/8=v3).",
    )
    parser.add_argument(
        "--mirror-king",
        action="store_true",
        help="Mirror piece squares horizontally when own king is on files E-H (v3).",
    )
    return parser


def main(argv: Optional[List[str]] = None) -> int:
    parser = build_arg_parser()
    args = parser.parse_args(argv)

    metrics = train_model(
        data_paths=args.data,
        out_path=args.out,
        checkpoint_out=args.checkpoint_out,
        init_model=args.init_model,
        epochs=args.epochs,
        batch_size=args.batch_size,
        lr=args.lr,
        lambda_eval=args.lambda_eval,
        val_split=args.val_split,
        seed=args.seed,
        device_name=args.device,
        output_buckets=args.output_buckets,
        hidden_size=args.hidden_size,
        king_buckets=args.king_buckets,
        mirror_king=args.mirror_king,
    )
    print(
        f"METRICS train_loss={metrics['train_loss']:.6f} "
        f"val_loss={metrics['val_loss']:.6f} "
        f"positions={int(metrics['positions'])}"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

import torch
import torch.nn as nn

INPUT_SIZE = 768
HIDDEN_SIZE = 256
OUTPUT_BUCKETS_V2 = 8
QA = 255
QB = 64
SCALE = 400.0
WEIGHT_CLIP = 1.98


def compute_output_bucket(piece_counts: torch.Tensor, num_buckets: int = OUTPUT_BUCKETS_V2) -> torch.Tensor:
    if num_buckets <= 1:
        return torch.zeros_like(piece_counts, dtype=torch.long)
    divisor = (32 + num_buckets - 1) // num_buckets
    return torch.clamp((piece_counts.to(torch.long) - 2) // divisor, 0, num_buckets - 1)


KING_BUCKET_TABLE_8 = (
    0, 1, 2, 3, 3, 2, 1, 0,
    4, 4, 5, 5, 5, 5, 4, 4,
    6, 6, 6, 6, 6, 6, 6, 6,
    6, 6, 6, 6, 6, 6, 6, 6,
    7, 7, 7, 7, 7, 7, 7, 7,
    7, 7, 7, 7, 7, 7, 7, 7,
    7, 7, 7, 7, 7, 7, 7, 7,
    7, 7, 7, 7, 7, 7, 7, 7,
)


class ScyllaNNUE(nn.Module):
    """Quantization-ready (768*K -> H)x2 -> B SCReLU NNUE matching Go inference.

    - v1: hidden_size=256, output_buckets=1, king_buckets=1, mirror_king=False
    - v2: hidden_size=256, output_buckets=8, king_buckets=1, mirror_king=False
    - v3: hidden_size in {256, 512}, output_buckets in {1, 8}, king_buckets in {1, 4, 8}
    """

    def __init__(
        self,
        hidden_size: int = HIDDEN_SIZE,
        output_buckets: int = 1,
        king_buckets: int = 1,
        mirror_king: bool = False,
    ) -> None:
        super().__init__()
        self.hidden_size = hidden_size
        self.output_buckets = output_buckets
        self.king_buckets = king_buckets
        self.mirror_king = mirror_king
        self.num_features = INPUT_SIZE * king_buckets
        # Last row (num_features) is frozen zero padding for empty piece slots (< 32 pieces on board).
        self.ft = nn.EmbeddingBag(
            self.num_features + 1, hidden_size, mode="sum", padding_idx=self.num_features
        )
        self.ft_bias = nn.Parameter(torch.zeros(hidden_size))
        self.l2 = nn.Linear(2 * hidden_size, output_buckets, bias=True)

        nn.init.kaiming_normal_(self.ft.weight[: self.num_features], nonlinearity="relu")
        self.ft.weight.data[self.num_features].zero_()
        nn.init.zeros_(self.l2.bias)

    def forward(
        self,
        us_idx: torch.Tensor,
        them_idx: torch.Tensor,
        buckets: torch.Tensor | None = None,
    ) -> torch.Tensor:
        # us_idx, them_idx: shape (B, 32), dtype=torch.long, values in 0..num_features
        us_acc = torch.clamp(self.ft(us_idx) + self.ft_bias, 0.0, 1.0).pow(2)
        them_acc = torch.clamp(self.ft(them_idx) + self.ft_bias, 0.0, 1.0).pow(2)
        hidden = torch.cat([us_acc, them_acc], dim=1)
        out = self.l2(hidden)  # (B, output_buckets)
        if self.output_buckets == 1:
            return out.squeeze(-1) * SCALE
        if buckets is None:
            piece_counts = (us_idx < self.num_features).sum(dim=1)
            buckets = compute_output_bucket(piece_counts, self.output_buckets)
        return out.gather(1, buckets.unsqueeze(1)).squeeze(1) * SCALE

    @torch.no_grad()
    def clamp_weights(self) -> None:
        self.ft.weight.data[: self.num_features].clamp_(-WEIGHT_CLIP, WEIGHT_CLIP)
        self.ft.weight.data[self.num_features].zero_()
        self.ft_bias.data.clamp_(-WEIGHT_CLIP, WEIGHT_CLIP)
        self.l2.weight.data.clamp_(-WEIGHT_CLIP, WEIGHT_CLIP)


def wdl_mse_loss(
    pred_cp: torch.Tensor,
    target_cp: torch.Tensor,
    target_wdl: torch.Tensor,
    lambda_eval: float = 0.75,
) -> torch.Tensor:
    """Blended WDL sigmoid MSE loss combining search eval and game outcome."""
    pred_wdl = torch.sigmoid(pred_cp / SCALE)
    eval_wdl = torch.sigmoid(target_cp / SCALE)
    target = lambda_eval * eval_wdl + (1.0 - lambda_eval) * target_wdl
    return torch.mean((pred_wdl - target) ** 2)

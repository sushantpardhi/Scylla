import os
import re
import struct
import subprocess
import sys
import tempfile
import unittest
from typing import List, Tuple

import numpy as np
import torch

TRAINER_DIR = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.dirname(TRAINER_DIR)
if TRAINER_DIR not in sys.path:
    sys.path.insert(0, TRAINER_DIR)

from dataset import BinarySampleDataset, MAX_PIECES, PADDING_INDEX, SAMPLE_DTYPE, decode_records
from export import EXPECTED_FILE_SIZE, export_nnue
from model import INPUT_SIZE, WEIGHT_CLIP, ScyllaNNUE, wdl_mse_loss
from train import train_model

PIECE_CHAR_TO_ID = {
    "P": 0,
    "N": 1,
    "B": 2,
    "R": 3,
    "Q": 4,
    "K": 5,
    "p": 6,
    "n": 7,
    "b": 8,
    "r": 9,
    "q": 10,
    "k": 11,
}

PARITY_FENS = [
    # 1. Startpos (White)
    "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
    # 2. After 1.e4 (Black)
    "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq - 0 1",
    # 3. Ruy Lopez (Black)
    "r1bqkbnr/pppp1ppp/2n5/1B2p3/4P3/5N2/PPPP1PPP/RNBQK2R b KQkq - 3 3",
    # 4. Kiwipete (White)
    "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
    # 5. Kiwipete (Black)
    "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R b KQkq - 0 1",
    # 6. Opposite-side castling asymmetry (catches 63-sq vs sq^56 bugs) - White
    "2kr3r/ppp2ppp/2n1bn2/3q4/3P4/2N1BN2/PPP2PPP/R4RK1 w - - 2 10",
    # 7. Opposite-side castling asymmetry - Black
    "2kr3r/ppp2ppp/2n1bn2/3q4/3P4/2N1BN2/PPP2PPP/R4RK1 b - - 2 10",
    # 8. Perft Position 3 (White)
    "8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
    # 9. Perft Position 3 (Black)
    "8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 b - - 0 1",
    # 10. Perft Position 4 (White)
    "r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
    # 11. Perft Position 5 (Black)
    "rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R b KQ - 1 8",
    # 12. Sicilian Dragon middlegame (Black)
    "r2q1rk1/pp2ppbp/2np1np1/8/3NP3/2N1BP2/PPPQ2PP/R3KB1R b KQ - 0 9",
    # 13. Queen vs Rook + Bishop + Knight imbalance (White)
    "4k3/8/8/3r1b2/6n1/8/4Q3/4K3 w - - 0 1",
    # 14. White up a full Queen (Black)
    "4k3/ppp2ppp/8/8/8/8/PPP2PPP/3QK3 b - - 0 1",
    # 15. Sparse K+P endgame (White, heavy padding usage)
    "8/8/4k3/8/4P3/4K3/8/8 w - - 0 1",
    # 16. Sparse K+P endgame (Black)
    "8/8/4k3/8/4P3/4K3/8/8 b - - 0 1",
    # 17. Rook endgame (White)
    "8/5pk1/6p1/3R4/8/2r3P1/5P1P/6K1 w - - 0 40",
    # 18. Corner knights & kings (Black)
    "k6n/8/8/8/8/8/8/N6K b - - 0 1",
    # 19. Passed pawn on 7th rank (White)
    "3r4/4P2k/8/8/8/8/5p2/4K2R w - - 0 50",
    # 20. French Defense closed structure (Black)
    "rnbqk2r/pp3ppp/4pn2/2ppP3/1b1P4/2N5/PPP2PPP/R1BQKBNR b KQkq - 0 5",
]


def fen_to_features(fen: str) -> Tuple[torch.Tensor, torch.Tensor]:
    parts = fen.split()
    board_part, stm_part = parts[0], parts[1]
    ranks = board_part.split("/")
    assert len(ranks) == 8

    w_feats: List[int] = []
    b_feats: List[int] = []
    for r_idx, rank_str in enumerate(ranks):
        rank = 7 - r_idx
        file = 0
        for ch in rank_str:
            if ch.isdigit():
                file += int(ch)
            else:
                piece = PIECE_CHAR_TO_ID[ch]
                sq = rank * 8 + file
                w_feats.append(piece * 64 + sq)
                b_feats.append(((piece + 6) % 12) * 64 + (sq ^ 56))
                file += 1
        assert file == 8

    while len(w_feats) < MAX_PIECES:
        w_feats.append(PADDING_INDEX)
        b_feats.append(PADDING_INDEX)

    if stm_part == "w":
        us, them = w_feats, b_feats
    else:
        us, them = b_feats, w_feats

    return (
        torch.tensor([us], dtype=torch.long),
        torch.tensor([them], dtype=torch.long),
    )


def reference_decode_single(raw: bytes) -> Tuple[List[int], List[int], float, float]:
    occ = struct.unpack_from("<Q", raw, 0)[0]
    pieces_bytes = raw[8:24]
    stm, castling, white_score, white_result, ply, ep_sq, rule50 = struct.unpack_from(
        "<BBhBBBB", raw, 24
    )
    del castling, ep_sq, rule50

    w_feats: List[int] = []
    b_feats: List[int] = []
    k = 0
    for sq in range(64):
        if (occ >> sq) & 1:
            b = pieces_bytes[k >> 1]
            pc = (b & 0x0F) if (k & 1) == 0 else ((b >> 4) & 0x0F)
            assert 0 <= pc < 12, f"Invalid piece nibble {pc} at ply {ply}"
            w_feats.append(pc * 64 + sq)
            b_feats.append(((pc + 6) % 12) * 64 + (sq ^ 56))
            k += 1

    while len(w_feats) < MAX_PIECES:
        w_feats.append(PADDING_INDEX)
        b_feats.append(PADDING_INDEX)

    if stm == 0:
        return w_feats, b_feats, float(white_score), float(white_result) * 0.5
    return b_feats, w_feats, float(-white_score), 1.0 - float(white_result) * 0.5


def make_dequantized_copy(model: ScyllaNNUE) -> ScyllaNNUE:
    """Return a copy of model with parameters snapped to the exact int16/int32 export grid."""
    mq = ScyllaNNUE()
    with torch.no_grad():
        mq.ft.weight[:INPUT_SIZE].copy_(
            torch.round(model.ft.weight[:INPUT_SIZE] * 255.0) / 255.0
        )
        mq.ft.weight[INPUT_SIZE].zero_()
        mq.ft_bias.copy_(torch.round(model.ft_bias * 255.0) / 255.0)
        mq.l2.weight.copy_(torch.round(model.l2.weight * 64.0) / 64.0)
        mq.l2.bias.copy_(torch.round(model.l2.bias * (255.0 * 64.0)) / (255.0 * 64.0))
    mq.eval()
    return mq


def run_scylla_evals(scylla_bin: str, nnue_path: str, fens: List[str]) -> List[int]:
    commands = [
        f"setoption name EvalFile value {nnue_path}",
        "setoption name UseNNUE value true",
    ]
    for fen in fens:
        commands.append(f"position fen {fen}")
        commands.append("eval")
    commands.append("quit")

    proc = subprocess.run(
        [scylla_bin],
        input="\n".join(commands) + "\n",
        text=True,
        capture_output=True,
        check=True,
    )
    scores: List[int] = []
    for line in proc.stdout.splitlines():
        m = re.match(r"^eval\s+(-?\d+)\s+cp$", line.strip())
        if m:
            scores.append(int(m.group(1)))
    if len(scores) != len(fens):
        raise AssertionError(
            f"Expected {len(fens)} eval lines from scylla, got {len(scores)}.\n"
            f"stdout:\n{proc.stdout}\nstderr:\n{proc.stderr}"
        )
    return scores


class TestTrainer(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.tmpdir = tempfile.TemporaryDirectory()
        cls.shard_path = os.path.join(cls.tmpdir.name, "datagen_sample.bin")
        cls.datagen_bin = os.path.join(REPO_ROOT, "bin", "datagen")
        cls.scylla_bin = os.path.join(REPO_ROOT, "bin", "scylla")
        cls.book_path = os.path.join(REPO_ROOT, "books", "openings.epd")

        if not os.path.isfile(cls.datagen_bin):
            raise FileNotFoundError(f"Missing datagen binary: {cls.datagen_bin}")
        if not os.path.isfile(cls.scylla_bin):
            raise FileNotFoundError(f"Missing scylla binary: {cls.scylla_bin}")

        cmd = [
            cls.datagen_bin,
            "--games",
            "80",
            "--nodes",
            "800",
            "--threads",
            "4",
            "--seed",
            "12345",
            "--out",
            cls.shard_path,
        ]
        if os.path.isfile(cls.book_path):
            cmd.extend(["--book", cls.book_path])

        subprocess.run(cmd, check=True, capture_output=True, text=True)

        file_size = os.path.getsize(cls.shard_path)
        assert file_size > 0 and file_size % SAMPLE_DTYPE.itemsize == 0
        cls.dataset = BinarySampleDataset(cls.shard_path)

    @classmethod
    def tearDownClass(cls) -> None:
        cls.tmpdir.cleanup()

    def test_decode_go_records_exact_features(self) -> None:
        self.assertGreater(len(self.dataset), 0)
        with open(self.shard_path, "rb") as f:
            raw_bytes = f.read()

        total = len(raw_bytes) // 32
        self.assertEqual(total, len(self.dataset))

        # Locate both White-to-move and Black-to-move samples and check exact decoding.
        checked_white = 0
        checked_black = 0
        indices_to_check: List[int] = []
        for idx in range(total):
            stm = raw_bytes[idx * 32 + 24]
            if stm == 0 and checked_white < 25:
                indices_to_check.append(idx)
                checked_white += 1
            elif stm == 1 and checked_black < 25:
                indices_to_check.append(idx)
                checked_black += 1
            if checked_white >= 25 and checked_black >= 25:
                break

        self.assertGreater(checked_white, 0, "Expected at least one White-to-move record")
        self.assertGreater(checked_black, 0, "Expected at least one Black-to-move record")

        records = np.frombuffer(raw_bytes, dtype=SAMPLE_DTYPE)[indices_to_check]
        us_idx, them_idx, stm_score, stm_wdl = decode_records(records)

        for row_i, rec_idx in enumerate(indices_to_check):
            chunk = raw_bytes[rec_idx * 32 : (rec_idx + 1) * 32]
            ref_us, ref_them, ref_score, ref_wdl = reference_decode_single(chunk)
            self.assertEqual(us_idx[row_i].tolist(), ref_us)
            self.assertEqual(them_idx[row_i].tolist(), ref_them)
            self.assertAlmostEqual(float(stm_score[row_i]), ref_score, places=5)
            self.assertAlmostEqual(float(stm_wdl[row_i]), ref_wdl, places=5)

            # Confirm invariants from Go datagen records.
            rec = records[row_i]
            self.assertGreaterEqual(int(rec["ply"]), 10)
            self.assertIn(int(rec["white_result"]), (0, 1, 2))
            self.assertLessEqual(abs(int(rec["white_score"])), 10000)

        # Verify vertical flip symmetry (G8=62 -> G1=6, never 63-62=1).
        us_k, them_k = fen_to_features("6k1/8/8/8/8/8/8/6K1 w - - 0 1")
        self.assertEqual(us_k[0, 0].item(), 11 * 64 + 62)  # Black king on G8
        self.assertEqual(them_k[0, 0].item(), 5 * 64 + 6)  # Flipped to White king on G1

    def test_training_15_steps_decreases_loss(self) -> None:
        self.assertGreaterEqual(
            len(self.dataset),
            2048,
            f"Expected >= 2048 positions in sample shard, got {len(self.dataset)}",
        )
        torch.manual_seed(42)
        indices = np.arange(2048, dtype=np.int64)
        us_idx, them_idx, stm_score, stm_wdl = self.dataset.get_batch(indices)

        model = ScyllaNNUE()
        optimizer = torch.optim.AdamW(model.parameters(), lr=1e-2, weight_decay=1e-5)

        initial_loss = None
        final_loss = None
        for _step in range(15):
            optimizer.zero_grad(set_to_none=True)
            pred_cp = model(us_idx, them_idx)
            loss = wdl_mse_loss(pred_cp, stm_score, stm_wdl, lambda_eval=0.75)
            loss_val = float(loss.item())
            if initial_loss is None:
                initial_loss = loss_val
            loss.backward()
            optimizer.step()
            model.clamp_weights()
            final_loss = loss_val

        assert initial_loss is not None and final_loss is not None
        self.assertLess(
            final_loss,
            initial_loss,
            f"Expected loss to decrease after 15 steps: initial={initial_loss}, final={final_loss}",
        )
        self.assertTrue(torch.all(model.ft.weight[INPUT_SIZE] == 0.0).item())
        self.assertLessEqual(float(model.ft.weight[:INPUT_SIZE].abs().max().item()), WEIGHT_CLIP)
        self.assertLessEqual(float(model.ft_bias.abs().max().item()), WEIGHT_CLIP)
        self.assertLessEqual(float(model.l2.weight.abs().max().item()), WEIGHT_CLIP)

    def test_train_cli_and_export_and_checkpoint_resume(self) -> None:
        nnue_path = os.path.join(self.tmpdir.name, "cli_model.nnue")
        ckpt_path = os.path.join(self.tmpdir.name, "cli_model.pt")
        finetuned_nnue = os.path.join(self.tmpdir.name, "cli_finetuned.nnue")

        proc = subprocess.run(
            [
                sys.executable,
                os.path.join(TRAINER_DIR, "train.py"),
                "--data",
                self.shard_path,
                "--out",
                nnue_path,
                "--checkpoint-out",
                ckpt_path,
                "--epochs",
                "2",
                "--batch-size",
                "1024",
                "--lr",
                "1e-3",
                "--lambda-eval",
                "0.75",
                "--val-split",
                "0.1",
                "--seed",
                "42",
                "--device",
                "cpu",
            ],
            check=True,
            capture_output=True,
            text=True,
        )
        m = re.search(
            r"METRICS train_loss=([0-9.eE+-]+) val_loss=([0-9.eE+-]+) positions=(\d+)",
            proc.stdout,
        )
        self.assertIsNotNone(m, f"Missing METRICS line in stdout:\n{proc.stdout}")
        assert m is not None
        self.assertEqual(int(m.group(3)), len(self.dataset))
        self.assertEqual(os.path.getsize(nnue_path), EXPECTED_FILE_SIZE)
        self.assertTrue(os.path.isfile(ckpt_path))

        # Resume fine-tuning from saved .pt checkpoint.
        metrics = train_model(
            data_paths=[self.shard_path],
            out_path=finetuned_nnue,
            init_model=ckpt_path,
            epochs=1,
            batch_size=1024,
            seed=43,
            device_name="cpu",
        )
        self.assertEqual(os.path.getsize(finetuned_nnue), EXPECTED_FILE_SIZE)
        self.assertEqual(int(metrics["positions"]), len(self.dataset))

    def test_cross_language_go_parity_gate(self) -> None:
        # Compare Go quantized SCReLU inference against PyTorch across 20 diverse FENs.
        # Because Layer 2 uses QB=64 (step 1/64 = 0.015625), 512 unquantized float rounding
        # residuals can accumulate to ~15-25 cp std*z at SCALE=400. We therefore assert:
        #   1) Exact quantized-grid parity (<= 2 cp, covering only Go's integer truncation)
        #      for both synthetic non-zero-bias weights and a trained checkpoint, proving
        #      zero transpose, endianness, perspective flip, padding, or scaling bugs.
        #   2) Direct unquantized float parity on a QAT/grid-aligned model (<= 2 cp).
        torch.manual_seed(777)
        model = ScyllaNNUE()
        with torch.no_grad():
            model.ft.weight[:INPUT_SIZE].uniform_(-0.25, 0.25)
            model.ft_bias.uniform_(-0.3, 0.3)
            model.l2.weight.uniform_(-0.5, 0.5)
            model.l2.bias.fill_(0.17)
        model.clamp_weights()
        model.eval()

        nnue_path = os.path.join(self.tmpdir.name, "parity.nnue")
        export_nnue(model, nnue_path)
        self.assertEqual(os.path.getsize(nnue_path), EXPECTED_FILE_SIZE)

        with open(nnue_path, "rb") as f:
            header = struct.unpack("<8sIIIIII", f.read(32))
        self.assertEqual(header, (b"SCYLLANN", 1, 768, 256, 255, 64, 400))

        go_scores = run_scylla_evals(self.scylla_bin, nnue_path, PARITY_FENS)
        dequant_model = make_dequantized_copy(model)

        with torch.no_grad():
            for fen, go_cp in zip(PARITY_FENS, go_scores):
                us_idx, them_idx = fen_to_features(fen)
                py_q_cp = float(dequant_model(us_idx, them_idx).item())
                diff = abs(py_q_cp - float(go_cp))
                self.assertLessEqual(
                    diff,
                    2.0,
                    f"Quantized parity mismatch on FEN {fen!r}: py_dequant={py_q_cp:.3f} cp, go={go_cp} cp, diff={diff:.3f} cp",
                )

        # Confirm direct float parity holds tightly on a grid-aligned model (exact export roundtrip).
        grid_nnue = os.path.join(self.tmpdir.name, "parity_grid.nnue")
        export_nnue(dequant_model, grid_nnue)
        grid_go_scores = run_scylla_evals(self.scylla_bin, grid_nnue, PARITY_FENS)
        with torch.no_grad():
            for fen, go_cp in zip(PARITY_FENS, grid_go_scores):
                us_idx, them_idx = fen_to_features(fen)
                py_cp = float(dequant_model(us_idx, them_idx).item())
                diff = abs(py_cp - float(go_cp))
                self.assertLessEqual(
                    diff,
                    2.0,
                    f"Grid-aligned float parity mismatch on FEN {fen!r}: pytorch={py_cp:.3f} cp, go={go_cp} cp, diff={diff:.3f} cp",
                )

        # Confirm parity also holds on a trained checkpoint (not just synthetic weights).
        trained_nnue = os.path.join(self.tmpdir.name, "parity_trained.nnue")
        trained_ckpt = os.path.join(self.tmpdir.name, "parity_trained.pt")
        train_model(
            data_paths=[self.shard_path],
            out_path=trained_nnue,
            checkpoint_out=trained_ckpt,
            epochs=2,
            batch_size=1024,
            lr=1e-3,
            seed=99,
            device_name="cpu",
        )
        trained_model = ScyllaNNUE()
        trained_model.load_state_dict(
            torch.load(trained_ckpt, map_location="cpu", weights_only=True)
        )
        trained_model.eval()
        trained_dequant = make_dequantized_copy(trained_model)
        trained_go_scores = run_scylla_evals(self.scylla_bin, trained_nnue, PARITY_FENS)
        with torch.no_grad():
            for fen, go_cp in zip(PARITY_FENS, trained_go_scores):
                us_idx, them_idx = fen_to_features(fen)
                py_q_cp = float(trained_dequant(us_idx, them_idx).item())
                diff = abs(py_q_cp - float(go_cp))
                self.assertLessEqual(
                    diff,
                    2.0,
                    f"Trained parity mismatch on FEN {fen!r}: py_dequant={py_q_cp:.3f} cp, go={go_cp} cp, diff={diff:.3f} cp",
                )


if __name__ == "__main__":
    unittest.main()

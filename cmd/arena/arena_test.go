package main

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSPRTOutput(t *testing.T) {
	t.Run("H1Accepted", func(t *testing.T) {
		transcript := strings.Join([]string{
			"Score of Scylla_Candidate vs Scylla_Champion: 10 - 5 - 15  [0.583] 30",
			"Elo: 58.61 +/- 45.20, nElo: 95.12 +/- 70.00",
			"LLR: 0.42 (-2.94, 2.94) [0.00, 5.00]",
			"Games: 30, Wins: 10, Losses: 5, Draws: 15",
			"Score of Scylla_Candidate vs Scylla_Champion: 145 - 92 - 175  [0.564] 412",
			"Elo: 38.40 +/- 18.20, nElo: 62.10 +/- 29.00",
			"LLR: 2.96 (-2.94, 2.94) [0.00, 5.00]",
			"Games: 412, Wins: 145, Losses: 92, Draws: 175",
			"SPRT: H1 was accepted",
		}, "\n")

		res := parseSPRTOutput(transcript)
		if !res.H1Accepted || res.H0Accepted {
			t.Fatalf("expected H1 accepted only, got h1=%v h0=%v", res.H1Accepted, res.H0Accepted)
		}
		if res.Verdict != VerdictPromoted {
			t.Fatalf("got verdict %q, want %q", res.Verdict, VerdictPromoted)
		}
		if res.Games != 412 {
			t.Fatalf("got games=%d, want 412", res.Games)
		}
		if math.Abs(res.LLR-2.96) > 1e-6 || math.Abs(res.LLRLower-(-2.94)) > 1e-6 || math.Abs(res.LLRUpper-2.94) > 1e-6 {
			t.Fatalf("unexpected LLR parse: %+v", res)
		}
		if math.Abs(res.EloDelta-38.40) > 1e-6 || math.Abs(res.EloError-18.20) > 1e-6 {
			t.Fatalf("unexpected Elo parse: %+v", res)
		}
	})

	t.Run("H0Accepted", func(t *testing.T) {
		transcript := strings.Join([]string{
			"Elo: -1.80 +/- 10.40, nElo: -3.00 +/- 17.50",
			"LLR: -2.95 (-2.94, 2.94) [0.00, 5.00]",
			"Games: 1180, Wins: 300, Losses: 306, Draws: 574",
			"SPRT: H0 was accepted",
		}, "\n")

		res := parseSPRTOutput(transcript)
		if res.H1Accepted || !res.H0Accepted {
			t.Fatalf("expected H0 accepted only, got h1=%v h0=%v", res.H1Accepted, res.H0Accepted)
		}
		if res.Verdict != VerdictRejected {
			t.Fatalf("got verdict %q, want %q", res.Verdict, VerdictRejected)
		}
		if res.Games != 1180 || math.Abs(res.LLR-(-2.95)) > 1e-6 || math.Abs(res.EloDelta-(-1.80)) > 1e-6 {
			t.Fatalf("unexpected parsed result: %+v", res)
		}
	})

	t.Run("Incomplete", func(t *testing.T) {
		// Includes fastchess 1.8.3 percent field between LLR value and bounds.
		transcript := strings.Join([]string{
			"Elo: 12.50 +/- 40.00, nElo: 20.00 +/- 65.00",
			"LLR: -0.08 (-2.8%) (-2.94, 2.94) [0.00, 5.00]",
			"Games: 8, Wins: 3, Losses: 2, Draws: 3",
		}, "\n")

		res := parseSPRTOutput(transcript)
		if res.H1Accepted || res.H0Accepted {
			t.Fatalf("expected neither H1 nor H0 accepted, got %+v", res)
		}
		if res.Verdict != VerdictRejected {
			t.Fatalf("incomplete SPRT must default to REJECTED, got %q", res.Verdict)
		}
		if res.Games != 8 {
			t.Fatalf("got games=%d, want 8", res.Games)
		}
		if math.Abs(res.LLR-(-0.08)) > 1e-6 || math.Abs(res.LLRLower-(-2.94)) > 1e-6 || math.Abs(res.LLRUpper-2.94) > 1e-6 {
			t.Fatalf("unexpected LLR parse with fastchess 1.8.3 percent: %+v", res)
		}
		if math.Abs(res.EloDelta-12.50) > 1e-6 || math.Abs(res.EloError-40.00) > 1e-6 {
			t.Fatalf("unexpected Elo parse: %+v", res)
		}
	})
}

func TestApplySPRTVerdictAtomicTransitions(t *testing.T) {
	t.Run("PromotedOverwritesChampionAndArchives", func(t *testing.T) {
		dir := t.TempDir()
		netsDir := filepath.Join(dir, "nets")
		if err := os.MkdirAll(netsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		champPath := filepath.Join(netsDir, "champion.nnue")
		candPath := filepath.Join(netsDir, "candidate.nnue")
		oldChamp := []byte("OLD_CHAMPION_BYTES")
		newCand := []byte("NEW_CANDIDATE_BYTES")

		if err := os.WriteFile(champPath, oldChamp, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(candPath, newCand, 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := SPRTConfig{Candidate: candPath, Champion: champPath, NetsDir: netsDir, Gen: 1}
		res := SPRTResult{H1Accepted: true, ExitCode: 0}
		if err := applySPRTVerdict(cfg, &res); err != nil {
			t.Fatalf("applySPRTVerdict failed: %v", err)
		}
		if res.Verdict != VerdictPromoted {
			t.Fatalf("got verdict %q, want PROMOTED", res.Verdict)
		}

		gotChamp, err := os.ReadFile(champPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotChamp, newCand) {
			t.Fatalf("champion bytes mismatch: got %q, want %q", gotChamp, newCand)
		}

		wantArchive := filepath.Join(netsDir, "archive", "gen_0001_promoted.nnue")
		gotArchive, err := os.ReadFile(wantArchive)
		if err != nil {
			t.Fatalf("expected archive %s: %v", wantArchive, err)
		}
		if !bytes.Equal(gotArchive, newCand) {
			t.Fatalf("archive bytes mismatch: got %q, want %q", gotArchive, newCand)
		}
		if _, err := os.Stat(candPath); !os.IsNotExist(err) {
			t.Fatalf("expected candidate file to be removed after promotion")
		}
	})

	t.Run("RejectedNeverModifiesChampion", func(t *testing.T) {
		dir := t.TempDir()
		netsDir := filepath.Join(dir, "nets")
		if err := os.MkdirAll(netsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		champPath := filepath.Join(netsDir, "champion.nnue")
		candPath := filepath.Join(netsDir, "candidate.nnue")
		oldChamp := []byte("UNTOUCHED_CHAMPION_BYTES")
		badCand := []byte("REJECTED_CANDIDATE_BYTES")

		if err := os.WriteFile(champPath, oldChamp, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(candPath, badCand, 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := SPRTConfig{Candidate: candPath, Champion: champPath, NetsDir: netsDir, Gen: 2}
		res := SPRTResult{H0Accepted: true, ExitCode: 0}
		if err := applySPRTVerdict(cfg, &res); err != nil {
			t.Fatalf("applySPRTVerdict failed: %v", err)
		}
		if res.Verdict != VerdictRejected {
			t.Fatalf("got verdict %q, want REJECTED", res.Verdict)
		}

		gotChamp, err := os.ReadFile(champPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotChamp, oldChamp) {
			t.Fatalf("champion bytes were modified on rejection!")
		}

		wantArchive := filepath.Join(netsDir, "archive", "gen_0002_rejected.nnue")
		gotArchive, err := os.ReadFile(wantArchive)
		if err != nil {
			t.Fatalf("expected rejected archive %s: %v", wantArchive, err)
		}
		if !bytes.Equal(gotArchive, badCand) {
			t.Fatalf("rejected archive bytes mismatch")
		}
	})

	t.Run("NonZeroExitForcesRejectEvenWithH1Text", func(t *testing.T) {
		dir := t.TempDir()
		netsDir := filepath.Join(dir, "nets")
		if err := os.MkdirAll(netsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		champPath := filepath.Join(netsDir, "champion.nnue")
		candPath := filepath.Join(netsDir, "candidate.nnue")
		oldChamp := []byte("SAFE_CHAMPION")
		if err := os.WriteFile(champPath, oldChamp, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(candPath, []byte("BAD_EXIT_CAND"), 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := SPRTConfig{Candidate: candPath, Champion: champPath, NetsDir: netsDir, Gen: 3}
		res := SPRTResult{H1Accepted: true, ExitCode: 1}
		if err := applySPRTVerdict(cfg, &res); err != nil {
			t.Fatalf("applySPRTVerdict failed: %v", err)
		}
		if res.Verdict != VerdictRejected {
			t.Fatalf("expected REJECTED on non-zero exit, got %q", res.Verdict)
		}
		gotChamp, _ := os.ReadFile(champPath)
		if !bytes.Equal(gotChamp, oldChamp) {
			t.Fatalf("champion must remain untouched on non-zero exit")
		}
	})
}

func TestParseOrdoCSV(t *testing.T) {
	// Real format emitted by ordo 1.2.6 with -c.
	sample := strings.Join([]string{
		`"#","PLAYER","RATING","ERROR","POINTS","PLAYED","(%)"`,
		`1,"SF_2700",2700.0,"-",95.00,100,95.00`,
		`2,"Scylla_Current",2012.7,19.8,312.50,600,52.08`,
		`3,"SF_1500",1500.0,"-",10.00,100,10.00`,
	}, "\n")

	rating, errMargin, err := parseOrdoCSV(sample, "Scylla_Current")
	if err != nil {
		t.Fatalf("parseOrdoCSV failed: %v", err)
	}
	if math.Abs(rating-2012.7) > 1e-6 || math.Abs(errMargin-19.8) > 1e-6 {
		t.Fatalf("got rating=%.2f err=%.2f, want 2012.7 +/- 19.8", rating, errMargin)
	}

	if _, _, err := parseOrdoCSV(sample, "Missing_Engine"); err == nil {
		t.Fatalf("expected error for missing player")
	}
}

func TestBuildArgsAndAnchors(t *testing.T) {
	cfg := SPRTConfig{
		Engine:      "./bin/scylla",
		Candidate:   "nets/candidate.nnue",
		Champion:    "nets/champion.nnue",
		Book:        "books/openings.epd",
		TC:          "nodes=25000",
		Elo0:        0.0,
		Elo1:        5.0,
		Alpha:       0.05,
		Beta:        0.05,
		Concurrency: 4,
		MaxRounds:   100,
	}

	argsNNUE := strings.Join(buildSPRTArgs(cfg, true, "logs/pgn/sprt_gen_0001.pgn"), " ")
	if !strings.Contains(argsNNUE, "option.EvalFile=nets/champion.nnue") {
		t.Fatalf("expected champion EvalFile in Case A: %s", argsNNUE)
	}
	if !strings.Contains(argsNNUE, "-each st=60 nodes=25000") {
		t.Fatalf("expected nodes TC translation: %s", argsNNUE)
	}

	if !strings.Contains(argsNNUE, "option.OwnBook=false") {
		t.Fatalf("expected OwnBook=false in SPRT args: %s", argsNNUE)
	}
	for _, want := range []string{
		"model=normalized",
		"-resign movecount=3 score=500",
		"-draw movenumber=40 movecount=8 score=10",
		"-config outname=logs/pgn/sprt_gen_0001.pgn.config.json",
	} {
		if !strings.Contains(argsNNUE, want) {
			t.Fatalf("expected %q in SPRT args: %s", want, argsNNUE)
		}
	}
	argsHCE := strings.Join(buildSPRTArgs(cfg, false, "logs/pgn/sprt_gen_0001.pgn"), " ")
	if !strings.Contains(argsHCE, "name=Scylla_Champion option.Hash=32 option.Threads=1 option.OwnBook=false option.UseNNUE=false") {
		t.Fatalf("expected HCE bootstrap champion in Case B: %s", argsHCE)
	}

	gCfg := GauntletConfig{
		Engine:      "./bin/scylla",
		Stockfish:   "stockfish",
		NNUE:        "nets/champion.nnue",
		Book:        "books/openings.epd",
		TC:          "10+0.1",
		Rounds:      50,
		Concurrency: 4,
	}
	gArgs := strings.Join(buildGauntletArgs(gCfg, true, "logs/pgn/gauntlet_gen_0001.pgn"), " ")
	for _, name := range []string{"Scylla_Current", "Scylla_HCE", "SF_1320", "SF_1500", "SF_1700", "SF_1900", "SF_2100", "SF_2300", "SF_2500", "SF_2600", "SF_2700", "SF_2800", "SF_2900", "SF_3000", "SF_3100", "SF_3190", "SF_Nodes_50k", "SF_Nodes_200k", "SF_Full"} {
		if !strings.Contains(gArgs, "name="+name) {
			t.Fatalf("missing engine %s in gauntlet args: %s", name, gArgs)
		}
	}
	if !strings.Contains(gArgs, "option.OwnBook=false") {
		t.Fatalf("expected OwnBook=false in gauntlet args: %s", gArgs)
	}
	for _, want := range []string{
		"-resign movecount=3 score=500",
		"-draw movenumber=40 movecount=8 score=10",
		"-config outname=logs/pgn/gauntlet_gen_0001.pgn.config.json",
	} {
		if !strings.Contains(gArgs, want) {
			t.Fatalf("expected %q in gauntlet args: %s", want, gArgs)
		}
	}
	if !strings.Contains(gArgs, "-tournament gauntlet") {
		t.Fatalf("expected default gauntlet mode, got: %s", gArgs)
	}

	gCfgRR := gCfg
	gCfgRR.Mode = "round-robin"
	gArgsRR := strings.Join(buildGauntletArgs(gCfgRR, true, "logs/pgn/gauntlet_gen_0001.pgn"), " ")
	if !strings.Contains(gArgsRR, "-tournament roundrobin") {
		t.Fatalf("expected fastchess roundrobin mode for round-robin input, got: %s", gArgsRR)
	}
	gCfgRR2 := gCfg
	gCfgRR2.Mode = "roundrobin"
	gArgsRR2 := strings.Join(buildGauntletArgs(gCfgRR2, true, "logs/pgn/gauntlet_gen_0001.pgn"), " ")
	if !strings.Contains(gArgsRR2, "-tournament roundrobin") {
		t.Fatalf("expected fastchess roundrobin mode for roundrobin input, got: %s", gArgsRR2)
	}

	oArgs := buildOrdoArgs(gCfg, "in.pgn", "anchors.csv", "out.txt", "out.csv")
	oJoined := strings.Join(oArgs, " ")
	if !strings.Contains(oJoined, "-c out.csv") || strings.Contains(oJoined, "-C out.csv") {
		t.Fatalf("expected ordo -c CSV flag (not -C), got: %s", oJoined)
	}
	if !strings.Contains(oJoined, " -G ") {
		t.Fatalf("expected ordo -G flag to tolerate swept anchors, got: %s", oJoined)
	}

	anchorsPath := filepath.Join(t.TempDir(), "ordo_anchors.csv")
	if err := writeOrdoAnchors(anchorsPath, nil); err != nil {
		t.Fatalf("writeOrdoAnchors failed: %v", err)
	}
	data, err := os.ReadFile(anchorsPath)
	if err != nil {
		t.Fatal(err)
	}
	wantAnchors := strings.Join([]string{
		"\"SF_1320\",1320.0",
		"\"SF_1500\",1500.0",
		"\"SF_1700\",1700.0",
		"\"SF_1900\",1900.0",
		"\"SF_2100\",2100.0",
		"\"SF_2300\",2300.0",
		"\"SF_2500\",2500.0",
		"\"SF_2600\",2600.0",
		"\"SF_2700\",2700.0",
		"\"SF_2800\",2800.0",
		"\"SF_2900\",2900.0",
		"\"SF_3000\",3000.0",
		"\"SF_3100\",3100.0",
		"\"SF_3190\",3190.0",
		"",
	}, "\n")
	if string(data) != wantAnchors {
		t.Fatalf("anchors mismatch:\ngot:\n%s\nwant:\n%s", string(data), wantAnchors)
	}
}

func TestSelectReplayShards(t *testing.T) {
	dir := t.TempDir()
	for g := 1; g <= 6; g++ {
		p := filepath.Join(dir, "gen_000"+string(rune('0'+g))+".bin")
		if err := os.WriteFile(p, []byte{1, 2, 3}, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got6, err := selectReplayShards(dir, 6, 4)
	if err != nil {
		t.Fatalf("selectReplayShards(6, 4) failed: %v", err)
	}
	want6 := []string{
		filepath.Join(dir, "gen_0003.bin"),
		filepath.Join(dir, "gen_0004.bin"),
		filepath.Join(dir, "gen_0005.bin"),
		filepath.Join(dir, "gen_0006.bin"),
	}
	if strings.Join(got6, "|") != strings.Join(want6, "|") {
		t.Fatalf("got %v, want %v", got6, want6)
	}

	got2, err := selectReplayShards(dir, 2, 4)
	if err != nil {
		t.Fatalf("selectReplayShards(2, 4) failed: %v", err)
	}
	want2 := []string{
		filepath.Join(dir, "gen_0001.bin"),
		filepath.Join(dir, "gen_0002.bin"),
	}
	if strings.Join(got2, "|") != strings.Join(want2, "|") {
		t.Fatalf("got %v, want %v", got2, want2)
	}

	if err := os.Remove(filepath.Join(dir, "gen_0004.bin")); err != nil {
		t.Fatal(err)
	}
	gotGap, err := selectReplayShards(dir, 6, 4)
	if err != nil {
		t.Fatalf("selectReplayShards gap failed: %v", err)
	}
	wantGap := []string{
		filepath.Join(dir, "gen_0002.bin"),
		filepath.Join(dir, "gen_0003.bin"),
		filepath.Join(dir, "gen_0005.bin"),
		filepath.Join(dir, "gen_0006.bin"),
	}
	if strings.Join(gotGap, "|") != strings.Join(wantGap, "|") {
		t.Fatalf("gap got %v, want %v", gotGap, wantGap)
	}

	if _, err := selectReplayShards(t.TempDir(), 1, 4); err == nil {
		t.Fatalf("expected error when no shards exist")
	}
}

func TestEloHistoryCSVAndResumeState(t *testing.T) {
	csvPath := filepath.Join(t.TempDir(), "logs", "elo_history.csv")

	emptyState, err := loadLoopState(csvPath)
	if err != nil {
		t.Fatalf("loadLoopState missing file failed: %v", err)
	}
	if emptyState.hasBaseline || emptyState.nextGen != 1 || emptyState.promotedCount != 0 {
		t.Fatalf("unexpected empty state: %+v", emptyState)
	}

	rows := []EloHistoryRow{
		{
			Timestamp:    "2026-12-22T18:00:00Z",
			Generation:   0,
			NetworkID:    "hce_baseline",
			SPRTVerdict:  verdictBaseline,
			OrdoAbsElo:   1945.2,
			OrdoAbsError: 21.4,
		},
		{
			Timestamp:        "2026-12-22T19:12:34Z",
			Generation:       1,
			NetworkID:        "gen_0001_promoted.nnue",
			DatasetPositions: 642180,
			TrainLoss:        0.041820,
			ValLoss:          0.042110,
			SPRTVerdict:      VerdictPromoted,
			SPRTGames:        412,
			SPRTLLR:          2.96,
			SPRTEloDelta:     38.40,
			SPRTEloError:     18.20,
			OrdoAbsElo:       2012.7,
			OrdoAbsError:     19.8,
		},
		{
			Timestamp:        "2026-12-22T20:05:11Z",
			Generation:       2,
			NetworkID:        "gen_0002_rejected.nnue",
			DatasetPositions: 1290440,
			TrainLoss:        0.039410,
			ValLoss:          0.040950,
			SPRTVerdict:      VerdictRejected,
			SPRTGames:        1180,
			SPRTLLR:          -2.95,
			SPRTEloDelta:     -1.80,
			SPRTEloError:     10.40,
			OrdoAbsElo:       2012.7,
			OrdoAbsError:     19.8,
		},
		{
			Timestamp:        "2026-12-22T21:18:49Z",
			Generation:       3,
			NetworkID:        "gen_0003_promoted.nnue",
			DatasetPositions: 1938120,
			TrainLoss:        0.037105,
			ValLoss:          0.037640,
			SPRTVerdict:      VerdictPromoted,
			SPRTGames:        864,
			SPRTLLR:          2.95,
			SPRTEloDelta:     14.20,
			SPRTEloError:     12.10,
			OrdoAbsElo:       2041.5,
			OrdoAbsError:     18.9,
		},
	}

	for _, r := range rows {
		if err := appendEloHistoryRow(csvPath, r); err != nil {
			t.Fatalf("appendEloHistoryRow failed: %v", err)
		}
	}

	raw, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"timestamp,generation,network_id,dataset_positions,train_loss,val_loss,sprt_verdict,sprt_games,sprt_llr,sprt_elo_delta,sprt_elo_error,ordo_abs_elo,ordo_abs_error",
		"2026-12-22T18:00:00Z,0,hce_baseline,0,0.000000,0.000000,BASELINE,0,0.00,0.00,0.00,1945.2,21.4",
		"2026-12-22T19:12:34Z,1,gen_0001_promoted.nnue,642180,0.041820,0.042110,PROMOTED,412,2.96,38.40,18.20,2012.7,19.8",
		"2026-12-22T20:05:11Z,2,gen_0002_rejected.nnue,1290440,0.039410,0.040950,REJECTED,1180,-2.95,-1.80,10.40,2012.7,19.8",
		"2026-12-22T21:18:49Z,3,gen_0003_promoted.nnue,1938120,0.037105,0.037640,PROMOTED,864,2.95,14.20,12.10,2041.5,18.9",
		"",
	}, "\n")
	if string(raw) != want {
		t.Fatalf("CSV mismatch:\ngot:\n%s\nwant:\n%s", string(raw), want)
	}

	resumed, err := loadLoopState(csvPath)
	if err != nil {
		t.Fatalf("loadLoopState failed: %v", err)
	}
	if !resumed.hasBaseline || resumed.lastGen != 3 || resumed.nextGen != 4 || resumed.promotedCount != 2 {
		t.Fatalf("unexpected resumed state: %+v", resumed)
	}
	if math.Abs(resumed.lastOrdoElo-2041.5) > 1e-6 || math.Abs(resumed.lastOrdoError-18.9) > 1e-6 {
		t.Fatalf("unexpected resumed Ordo rating: %+v", resumed)
	}
}

func TestBuildTrainArgsAndParseMetrics(t *testing.T) {
	dir := t.TempDir()
	champPT := filepath.Join(dir, "champion.pt")
	cfg := LoopConfig{Trainer: "trainer/train.py"}
	shards := []string{"data/gen_0001.bin", "data/gen_0002.bin"}

	scratch := strings.Join(buildTrainArgs(cfg, shards, champPT, "nets/candidate.nnue", "nets/candidate.pt"), " ")
	if !strings.Contains(scratch, "--lr 1e-3") || !strings.Contains(scratch, "--epochs 30") || strings.Contains(scratch, "--init-model") {
		t.Fatalf("unexpected scratch train args: %s", scratch)
	}

	cfgExplicit := LoopConfig{Trainer: "trainer/train.py", Epochs: 3, EpochsExplicit: true}
	explicit := strings.Join(buildTrainArgs(cfgExplicit, shards, champPT, "nets/candidate.nnue", "nets/candidate.pt"), " ")
	if !strings.Contains(explicit, "--epochs 3") || !strings.Contains(explicit, "--lr 1e-3") {
		t.Fatalf("unexpected explicit epoch train args: %s", explicit)
	}

	if err := os.WriteFile(champPT, []byte("PT"), 0o644); err != nil {
		t.Fatal(err)
	}
	fineTune := strings.Join(buildTrainArgs(cfg, shards, champPT, "nets/candidate.nnue", "nets/candidate.pt"), " ")
	if !strings.Contains(fineTune, "--init-model "+champPT) || !strings.Contains(fineTune, "--lr 3e-4") || !strings.Contains(fineTune, "--epochs 15") {
		t.Fatalf("unexpected fine-tune train args: %s", fineTune)
	}

	metrics, err := parseTrainMetrics("epoch 1\nMETRICS train_loss=0.041820 val_loss=4.211e-2 positions=12345\n")
	if err != nil {
		t.Fatalf("parseTrainMetrics failed: %v", err)
	}
	if math.Abs(metrics.TrainLoss-0.041820) > 1e-9 || math.Abs(metrics.ValLoss-0.04211) > 1e-9 || metrics.Positions != 12345 {
		t.Fatalf("unexpected metrics: %+v", metrics)
	}

	if _, err := parseTrainMetrics("no metrics emitted"); err == nil {
		t.Fatalf("expected error on missing METRICS line")
	}
}

func TestApplyCheckpointVerdictAndGauntletSchedule(t *testing.T) {
	netsDir := filepath.Join(t.TempDir(), "nets")
	if err := os.MkdirAll(netsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	champPT := filepath.Join(netsDir, "champion.pt")
	candPT := filepath.Join(netsDir, "candidate.pt")

	if err := os.WriteFile(champPT, []byte("OLD_PT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(candPT, []byte("NEW_PT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := applyCheckpointVerdict(netsDir, 1, candPT, champPT, true); err != nil {
		t.Fatalf("promote checkpoint failed: %v", err)
	}
	gotChamp, _ := os.ReadFile(champPT)
	gotArch, _ := os.ReadFile(filepath.Join(netsDir, "archive", "gen_0001_promoted.pt"))
	if string(gotChamp) != "NEW_PT" || string(gotArch) != "NEW_PT" {
		t.Fatalf("promoted checkpoint mismatch: champ=%q arch=%q", gotChamp, gotArch)
	}
	if _, err := os.Stat(candPT); !os.IsNotExist(err) {
		t.Fatalf("expected candidate.pt removed after promotion")
	}

	if err := os.WriteFile(candPT, []byte("BAD_PT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := applyCheckpointVerdict(netsDir, 2, candPT, champPT, false); err != nil {
		t.Fatalf("reject checkpoint failed: %v", err)
	}
	gotChamp2, _ := os.ReadFile(champPT)
	gotRej, _ := os.ReadFile(filepath.Join(netsDir, "archive", "gen_0002_rejected.pt"))
	if string(gotChamp2) != "NEW_PT" || string(gotRej) != "BAD_PT" {
		t.Fatalf("rejected checkpoint mismatch: champ=%q rej=%q", gotChamp2, gotRej)
	}

	if !shouldRunOrdoGauntlet(true, 1, 2) || !shouldRunOrdoGauntlet(true, 2, 2) || shouldRunOrdoGauntlet(true, 3, 2) || !shouldRunOrdoGauntlet(true, 4, 2) {
		t.Fatalf("unexpected gauntlet schedule for gauntletEvery=2")
	}
	if shouldRunOrdoGauntlet(false, 1, 2) || shouldRunOrdoGauntlet(true, 1, 0) {
		t.Fatalf("gauntlet should not run on reject or when disabled")
	}
}

func TestPlayerNamingAndPGNPooledAnchors(t *testing.T) {
	if got := effectivePlayerName(GauntletConfig{Gen: 0}); got != "Scylla_Current" {
		t.Fatalf("Gen=0 got %q, want Scylla_Current", got)
	}
	if got := effectivePlayerName(GauntletConfig{Gen: 5}); got != "Scylla_Gen0005" {
		t.Fatalf("Gen=5 got %q, want Scylla_Gen0005", got)
	}
	if got := effectivePlayerName(GauntletConfig{Gen: 5, PlayerName: "Scylla_Custom"}); got != "Scylla_Custom" {
		t.Fatalf("explicit PlayerName got %q, want Scylla_Custom", got)
	}

	dir := t.TempDir()
	anchorsJSON := filepath.Join(dir, "anchors.json")
	if err := os.WriteFile(anchorsJSON, []byte(`[
		{"name":"Berserk_Dev","cmd":"./bin/berserk","elo":0},
		{"name":"Fixed_Engine","cmd":"./bin/fixed","elo":3200,"options":{"ZOpt":"2","AOpt":"1"}}
	]`), 0o644); err != nil {
		t.Fatal(err)
	}
	extras, err := loadExternalAnchors(anchorsJSON)
	if err != nil {
		t.Fatalf("loadExternalAnchors failed: %v", err)
	}
	if len(extras) != 2 || extras[0].Elo != 0 || extras[1].Elo != 3200 {
		t.Fatalf("unexpected extras: %+v", extras)
	}

	badJSON := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badJSON, []byte(`[{"name":"","cmd":"./bin/x","elo":0}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadExternalAnchors(badJSON); err == nil {
		t.Fatalf("expected error for empty anchor name")
	}

	anchorsCSV := filepath.Join(dir, "ordo_anchors.csv")
	if err := writeOrdoAnchors(anchorsCSV, extras); err != nil {
		t.Fatalf("writeOrdoAnchors failed: %v", err)
	}
	csvData, err := os.ReadFile(anchorsCSV)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(csvData), "Berserk_Dev") {
		t.Fatalf("elo=0 engine must NOT be written as fixed anchor:\n%s", csvData)
	}
	if !strings.Contains(string(csvData), "\"Fixed_Engine\",3200.0\n") {
		t.Fatalf("elo>0 engine must be written as fixed anchor:\n%s", csvData)
	}

	gCfg := GauntletConfig{
		Engine:       "./bin/scylla",
		Stockfish:    "stockfish",
		Book:         "books/openings.epd",
		TC:           "2+0.02",
		Mode:         "round-robin",
		Gen:          3,
		ExtraAnchors: extras,
		Rounds:       1,
		Concurrency:  2,
	}
	gArgs := strings.Join(buildGauntletArgs(gCfg, true, "run.pgn"), " ")
	if !strings.Contains(gArgs, "name=Scylla_Gen0003") {
		t.Fatalf("expected per-gen player name in args: %s", gArgs)
	}
	if !strings.Contains(gArgs, "name=Berserk_Dev option.Hash=32 option.Threads=1") {
		t.Fatalf("expected Berserk_Dev in args: %s", gArgs)
	}
	if !strings.Contains(gArgs, "option.AOpt=1 option.ZOpt=2") {
		t.Fatalf("expected deterministically sorted options in args: %s", gArgs)
	}

	poolPath := filepath.Join(dir, "pool", "pool.pgn")
	pgn1 := filepath.Join(dir, "r1.pgn")
	pgn2 := filepath.Join(dir, "r2.pgn")
	pgnEmpty := filepath.Join(dir, "empty.pgn")
	_ = os.WriteFile(pgn1, []byte("[Event \"R1\"]\n\n1. e4 e5 1/2-1/2\n"), 0o644)
	_ = os.WriteFile(pgnEmpty, []byte("  \n"), 0o644)
	_ = os.WriteFile(pgn2, []byte("[Event \"R2\"]\n\n1. d4 d5 1-0"), 0o644)

	if err := appendPGN(poolPath, pgn1); err != nil {
		t.Fatalf("appendPGN r1 failed: %v", err)
	}
	if err := appendPGN(poolPath, pgnEmpty); err != nil {
		t.Fatalf("appendPGN empty failed: %v", err)
	}
	if err := appendPGN(poolPath, pgn2); err != nil {
		t.Fatalf("appendPGN r2 failed: %v", err)
	}

	pooled, err := os.ReadFile(poolPath)
	if err != nil {
		t.Fatal(err)
	}
	wantPool := "[Event \"R1\"]\n\n1. e4 e5 1/2-1/2\n\n[Event \"R2\"]\n\n1. d4 d5 1-0\n"
	if string(pooled) != wantPool {
		t.Fatalf("pool pgn mismatch:\ngot:\n%q\nwant:\n%q", string(pooled), wantPool)
	}

	oArgs := strings.Join(buildOrdoArgs(gCfg, poolPath, anchorsCSV, "o.txt", "o.csv"), " ")
	if !strings.Contains(oArgs, "-p "+poolPath) {
		t.Fatalf("expected ordo to read pooled PGN %s, got: %s", poolPath, oArgs)
	}
	if !strings.Contains(oArgs, "-s 100") {
		t.Fatalf("expected default -s 100 in ordo args, got: %s", oArgs)
	}
	gCfgNoSims := gCfg
	gCfgNoSims.OrdoSims = -1
	oArgsNoSims := strings.Join(buildOrdoArgs(gCfgNoSims, poolPath, anchorsCSV, "o.txt", "o.csv"), " ")
	if strings.Contains(oArgsNoSims, " -s ") {
		t.Fatalf("expected no -s flag when OrdoSims < 0, got: %s", oArgsNoSims)
	}

	if _, err := runGauntlet(GauntletConfig{Mode: "invalid"}); err == nil {
		t.Fatalf("expected error for unsupported mode")
	}
}

func TestSmartDefaultsAndCloudLifecyclePlan(t *testing.T) {
	if got := defaultPoolPGNPath("logs", "2+0.02"); got != filepath.Join("logs", "pgn", "pool_2+0.02.pgn") {
		t.Fatalf("pool path for 2+0.02 = %q", got)
	}
	if got := defaultPoolPGNPath("logs", "nodes=25000"); got != filepath.Join("logs", "pgn", "pool_nodes_25000.pgn") {
		t.Fatalf("pool path for nodes=25000 = %q", got)
	}
	if got := defaultPoolPGNPath("", "10+0.1"); got != filepath.Join("logs", "pgn", "pool_10+0.1.pgn") {
		t.Fatalf("pool path with empty logsDir = %q", got)
	}

	// Explicit empty extra-anchors disables auto-loading.
	if got := resolveDefaultExtraAnchors("", true); got != "" {
		t.Fatalf("expected explicit empty extra-anchors to stay empty, got %q", got)
	}
	if got := resolveDefaultExtraAnchors("custom.json", true); got != "custom.json" {
		t.Fatalf("expected explicit extra-anchors custom.json, got %q", got)
	}

	cfg := LoopConfig{
		Cloud:             true,
		DryRun:            true,
		GamesPerGen:       25000,
		DatagenNodes:      4000,
		CloudPositions:    10_000_000,
		CloudSuperbatches: 20,
		GCPDir:            "gcp",
		GauntletMode:      "round-robin",
		GauntletTC:        "2+0.02",
		SPRTTC:            "2+0.02",
		GauntletRounds:    2,
		OrdoSims:          50,
		LogsDir:           t.TempDir(),
		NetsDir:           t.TempDir(),
		DataDir:           t.TempDir(),
	}

	steps, cleanup := buildCloudLifecyclePlan(cfg, 3, "nets/champion.nnue", "nets/candidate.nnue")
	wantScripts := []string{
		filepath.Join("gcp", "start-cpu.sh"),
		filepath.Join("gcp", "run-datagen-batch.sh"),
		filepath.Join("gcp", "create-gpu.sh"),
		filepath.Join("gcp", "run-gpu-train-remote.sh"),
		filepath.Join("gcp", "sync-down.sh"),
	}
	if len(steps) != len(wantScripts) {
		t.Fatalf("got %d cloud steps, want %d: %+v", len(steps), len(wantScripts), steps)
	}
	for i, want := range wantScripts {
		if steps[i].Script != want {
			t.Fatalf("step[%d].Script = %q, want %q", i, steps[i].Script, want)
		}
	}
	if len(cleanup) != 2 || cleanup[0].Script != filepath.Join("gcp", "delete-gpu.sh") || cleanup[1].Script != filepath.Join("gcp", "stop-cpu.sh") {
		t.Fatalf("unexpected cleanup steps: %+v", cleanup)
	}
	if len(cleanup[0].Args) != 1 || cleanup[0].Args[0] != "--force" {
		t.Fatalf("expected delete-gpu.sh --force, got args %v", cleanup[0].Args)
	}

	pipeArgs := strings.Join(buildCloudPipelineArgs(cfg, 3, "scylla-gen0003", "nets/champion.nnue", "nets/candidate.nnue"), " ")
	for _, want := range []string{
		"--run-id scylla-gen0003",
		"--target-positions 10000000",
		"--games-per-shard 25000",
		"--nodes 4000",
		"--superbatches 20",
		"--champion-net nets/champion.nnue",
		"--out-net nets/candidate.nnue",
	} {
		if !strings.Contains(pipeArgs, want) {
			t.Fatalf("missing %q in pipeline args: %s", want, pipeArgs)
		}
	}

	// Dry-run cloud loop must return nil without creating files or executing GCP scripts.
	if err := runLoop(cfg); err != nil {
		t.Fatalf("cloud dry-run failed: %v", err)
	}
	if fileExists(filepath.Join(cfg.LogsDir, "elo_history.csv")) {
		t.Fatalf("dry-run must not create elo_history.csv")
	}
}

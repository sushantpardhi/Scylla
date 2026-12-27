package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	eloHistoryHeader = "timestamp,generation,network_id,dataset_positions,train_loss,val_loss,sprt_verdict,sprt_games,sprt_llr,sprt_elo_delta,sprt_elo_error,ordo_abs_elo,ordo_abs_error"
	verdictBaseline  = "BASELINE"

	defaultScratchEpochs  = 30
	defaultFineTuneEpochs = 15
	defaultScratchLR      = "1e-3"
	defaultFineTuneLR     = "3e-4"
)

var reTrainMetrics = regexp.MustCompile(`METRICS\s+train_loss=([0-9.eE+-]+)\s+val_loss=([0-9.eE+-]+)\s+positions=(\d+)`)

// LoopConfig configures the autonomous self-play RL orchestrator (`arena loop`).
type LoopConfig struct {
	MaxGens            int
	GamesPerGen        int
	DatagenNodes       uint64
	DatagenThreads     int
	WindowShards       int
	Epochs             int
	EpochsExplicit     bool
	SPRTTC             string
	SPRTConcurrency    int
	SPRTMaxRounds      int
	Elo0               float64
	Elo1               float64
	GauntletEvery        int
	GauntletTC           string
	GauntletRounds       int
	GauntletMode         string
	ExtraAnchorsFile     string
	ExtraAnchorsExplicit bool
	PoolPGN              string
	PoolPGNExplicit      bool
	OrdoSims             int
	RunInitialGauntlet   bool

	Cloud             bool
	DryRun            bool
	CloudPositions    int64
	CloudSuperbatches int
	CloudWorkers      int
	GCPDir            string

	Engine    string
	Datagen   string
	Python    string
	Trainer   string
	Stockfish string
	Fastchess string
	Ordo      string
	Book      string
	DataDir   string
	NetsDir   string
	LogsDir   string
}

// TrainMetrics captures parsed training summary emitted by trainer/train.py.
type TrainMetrics struct {
	TrainLoss float64
	ValLoss   float64
	Positions int64
}

// EloHistoryRow represents one row in logs/elo_history.csv (13 columns).
type EloHistoryRow struct {
	Timestamp        string
	Generation       int
	NetworkID        string
	DatasetPositions int64
	TrainLoss        float64
	ValLoss          float64
	SPRTVerdict      string
	SPRTGames        int
	SPRTLLR          float64
	SPRTEloDelta     float64
	SPRTEloError     float64
	OrdoAbsElo       float64
	OrdoAbsError     float64
}

type loopState struct {
	hasBaseline   bool
	lastGen       int
	nextGen       int
	promotedCount int
	lastOrdoElo   float64
	lastOrdoError float64
}

func formatEloHistoryRow(row EloHistoryRow) string {
	return fmt.Sprintf(
		"%s,%d,%s,%d,%.6f,%.6f,%s,%d,%.2f,%.2f,%.2f,%.1f,%.1f",
		row.Timestamp,
		row.Generation,
		row.NetworkID,
		row.DatasetPositions,
		row.TrainLoss,
		row.ValLoss,
		row.SPRTVerdict,
		row.SPRTGames,
		row.SPRTLLR,
		row.SPRTEloDelta,
		row.SPRTEloError,
		row.OrdoAbsElo,
		row.OrdoAbsError,
	)
}

func ensureEloHistoryHeader(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err == nil && info.Size() > 0 {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, eloHistoryHeader); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func appendEloHistoryRow(path string, row EloHistoryRow) error {
	if err := ensureEloHistoryHeader(path); err != nil {
		return fmt.Errorf("init elo history header: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("open elo history %s: %w", path, err)
	}
	if _, err := fmt.Fprintln(f, formatEloHistoryRow(row)); err != nil {
		_ = f.Close()
		return fmt.Errorf("append elo history row: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync elo history: %w", err)
	}
	return f.Close()
}

func loadLoopState(csvPath string) (loopState, error) {
	state := loopState{nextGen: 1}
	data, err := os.ReadFile(csvPath)
	if err != nil {
		if os.IsNotExist(err) {
			return state, nil
		}
		return state, fmt.Errorf("read elo history %s: %w", csvPath, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return state, nil
	}

	r := csv.NewReader(strings.NewReader(string(data)))
	r.FieldsPerRecord = -1

	seenGen := false
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return state, fmt.Errorf("parse elo history %s: %w", csvPath, err)
		}
		if len(rec) < 13 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(rec[0]), "timestamp") {
			continue
		}

		gen, err := strconv.Atoi(strings.TrimSpace(rec[1]))
		if err != nil {
			return state, fmt.Errorf("invalid generation %q in %s: %w", rec[1], csvPath, err)
		}
		verdict := strings.TrimSpace(rec[6])
		ordoElo, err := strconv.ParseFloat(strings.TrimSpace(rec[11]), 64)
		if err != nil {
			return state, fmt.Errorf("invalid ordo_abs_elo %q in %s: %w", rec[11], csvPath, err)
		}
		ordoErr, err := strconv.ParseFloat(strings.TrimSpace(rec[12]), 64)
		if err != nil {
			return state, fmt.Errorf("invalid ordo_abs_error %q in %s: %w", rec[12], csvPath, err)
		}

		if gen == 0 {
			state.hasBaseline = true
		}
		if !seenGen || gen > state.lastGen {
			state.lastGen = gen
			seenGen = true
		}
		if verdict == VerdictPromoted {
			state.promotedCount++
		}
		if gen == 0 || verdict == VerdictPromoted || ordoElo != 0 {
			state.lastOrdoElo = ordoElo
			state.lastOrdoError = ordoErr
		}
	}

	if seenGen {
		state.nextGen = state.lastGen + 1
		if state.nextGen < 1 {
			state.nextGen = 1
		}
	}
	return state, nil
}

func selectReplayShards(dataDir string, gen int, windowShards int) ([]string, error) {
	if windowShards <= 0 {
		windowShards = 4
	}
	if gen < 1 {
		return nil, fmt.Errorf("generation must be >= 1, got %d", gen)
	}

	var reversed []string
	for g := gen; g >= 1 && len(reversed) < windowShards; g-- {
		p := filepath.Join(dataDir, fmt.Sprintf("gen_%04d.bin", g))
		if fileExists(p) {
			reversed = append(reversed, p)
		}
	}
	if len(reversed) == 0 {
		return nil, fmt.Errorf("no replay shards found in %s up to gen %04d", dataDir, gen)
	}

	shards := make([]string, len(reversed))
	for i := range reversed {
		shards[i] = reversed[len(reversed)-1-i]
	}
	return shards, nil
}

func parseTrainMetrics(output string) (TrainMetrics, error) {
	matches := reTrainMetrics.FindAllStringSubmatch(output, -1)
	if len(matches) == 0 {
		return TrainMetrics{}, fmt.Errorf("trainer output missing METRICS line")
	}
	last := matches[len(matches)-1]
	trainLoss, err := strconv.ParseFloat(last[1], 64)
	if err != nil {
		return TrainMetrics{}, fmt.Errorf("parse train_loss %q: %w", last[1], err)
	}
	valLoss, err := strconv.ParseFloat(last[2], 64)
	if err != nil {
		return TrainMetrics{}, fmt.Errorf("parse val_loss %q: %w", last[2], err)
	}
	positions, err := strconv.ParseInt(last[3], 10, 64)
	if err != nil {
		return TrainMetrics{}, fmt.Errorf("parse positions %q: %w", last[3], err)
	}
	return TrainMetrics{
		TrainLoss: trainLoss,
		ValLoss:   valLoss,
		Positions: positions,
	}, nil
}

func buildDatagenArgs(cfg LoopConfig, championNNUE string, outBin string) []string {
	args := []string{
		"--threads", strconv.Itoa(cfg.DatagenThreads),
		"--games", strconv.Itoa(cfg.GamesPerGen),
		"--nodes", strconv.FormatUint(cfg.DatagenNodes, 10),
		"--out", outBin,
	}
	if fileExists(championNNUE) {
		args = append(args, "--nnue", championNNUE)
	}
	if fileExists(cfg.Book) {
		args = append(args, "--book", cfg.Book)
	}
	return args
}

func buildTrainArgs(cfg LoopConfig, shards []string, championPT, candNNUE, candPT string) []string {
	hasChampionPT := fileExists(championPT)
	epochs := cfg.Epochs
	if !cfg.EpochsExplicit || epochs <= 0 {
		if hasChampionPT {
			epochs = defaultFineTuneEpochs
		} else {
			epochs = defaultScratchEpochs
		}
	}

	args := []string{cfg.Trainer, "--data"}
	args = append(args, shards...)
	args = append(args,
		"--out", candNNUE,
		"--checkpoint-out", candPT,
		"--epochs", strconv.Itoa(epochs),
	)
	if hasChampionPT {
		args = append(args, "--init-model", championPT, "--lr", defaultFineTuneLR)
	} else {
		args = append(args, "--lr", defaultScratchLR)
	}
	return args
}

func applyCheckpointVerdict(netsDir string, gen int, candPT, champPT string, promoted bool) error {
	if !fileExists(candPT) {
		return nil
	}
	archiveDir := filepath.Join(netsDir, "archive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return err
	}

	if promoted {
		archivePT := filepath.Join(archiveDir, fmt.Sprintf("gen_%04d_promoted.pt", gen))
		if err := copyFile(candPT, archivePT); err != nil {
			return fmt.Errorf("archive promoted checkpoint: %w", err)
		}
		tmpPT := filepath.Join(filepath.Dir(champPT), "candidate.pt.tmp")
		if err := copyFile(candPT, tmpPT); err != nil {
			return fmt.Errorf("stage atomic champion checkpoint: %w", err)
		}
		if err := os.Rename(tmpPT, champPT); err != nil {
			_ = os.Remove(tmpPT)
			return fmt.Errorf("atomic champion checkpoint rename: %w", err)
		}
		if err := os.Remove(candPT); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove promoted candidate checkpoint: %w", err)
		}
		return nil
	}

	archivePT := filepath.Join(archiveDir, fmt.Sprintf("gen_%04d_rejected.pt", gen))
	if err := moveFile(candPT, archivePT); err != nil {
		return fmt.Errorf("archive rejected checkpoint: %w", err)
	}
	return nil
}

func normalizeLoopConfig(cfg *LoopConfig) {
	if cfg.DataDir == "" {
		cfg.DataDir = "data"
	}
	if cfg.NetsDir == "" {
		cfg.NetsDir = "nets"
	}
	if cfg.LogsDir == "" {
		cfg.LogsDir = "logs"
	}
	if cfg.GamesPerGen <= 0 {
		cfg.GamesPerGen = 10000
	}
	if cfg.DatagenNodes == 0 {
		cfg.DatagenNodes = 5000
	}
	if cfg.DatagenThreads <= 0 {
		cfg.DatagenThreads = runtime.NumCPU()
	}
	if cfg.WindowShards <= 0 {
		cfg.WindowShards = 4
	}
	if cfg.SPRTTC == "" {
		cfg.SPRTTC = "10+0.1"
	}
	if cfg.SPRTConcurrency <= 0 {
		cfg.SPRTConcurrency = 4
	}
	if cfg.SPRTMaxRounds <= 0 {
		cfg.SPRTMaxRounds = 5000
	}
	if cfg.Elo0 == 0 && cfg.Elo1 == 0 {
		cfg.Elo1 = 5.0
	}
	if cfg.GauntletTC == "" {
		cfg.GauntletTC = cfg.SPRTTC
	}
	if cfg.GauntletRounds <= 0 {
		cfg.GauntletRounds = 50
	}
	if cfg.Engine == "" {
		cfg.Engine = "./bin/scylla"
	}
	if cfg.Datagen == "" {
		cfg.Datagen = "./bin/datagen"
	}
	if cfg.Python == "" {
		cfg.Python = "trainer/.venv/bin/python"
	}
	if cfg.Trainer == "" {
		cfg.Trainer = "trainer/train.py"
	}
	if cfg.Stockfish == "" {
		cfg.Stockfish = "stockfish"
	}
	if cfg.Fastchess == "" {
		cfg.Fastchess = "fastchess"
	}
	if cfg.Ordo == "" {
		cfg.Ordo = "ordo"
	}
	if cfg.Book == "" {
		cfg.Book = "books/openings.epd"
	}
}

func shouldRunOrdoGauntlet(promoted bool, promotedCount, gauntletEvery int) bool {
	if !promoted || gauntletEvery <= 0 {
		return false
	}
	return promotedCount == 1 || promotedCount%gauntletEvery == 0
}

// runLoop orchestrates self-play datagen, sliding-window NNUE training, SPRT gating,
// periodic Ordo calibration, and elo_history.csv telemetry.
func runLoop(cfg LoopConfig) error {
	normalizeLoopConfig(&cfg)
	if cfg.GauntletMode == "" {
		cfg.GauntletMode = "gauntlet"
	}
	if _, err := normalizeTournamentMode(cfg.GauntletMode); err != nil {
		return fmt.Errorf("loop: %w", err)
	}
	if cfg.GCPDir == "" {
		cfg.GCPDir = defaultGCPDir
	}

	csvPath := filepath.Join(cfg.LogsDir, "elo_history.csv")
	championNNUE := filepath.Join(cfg.NetsDir, "champion.nnue")
	championPT := filepath.Join(cfg.NetsDir, "champion.pt")
	candNNUE := filepath.Join(cfg.NetsDir, "candidate.nnue")
	candPT := filepath.Join(cfg.NetsDir, "candidate.pt")

	if cfg.DryRun {
		state := loopState{nextGen: 1}
		if loaded, err := loadLoopState(csvPath); err == nil {
			state = loaded
		}
		printLoopDryRun(cfg, state.nextGen, championNNUE, championPT, candNNUE, candPT)
		return nil
	}

	for _, dir := range []string{cfg.DataDir, cfg.NetsDir, filepath.Join(cfg.NetsDir, "archive"), cfg.LogsDir, filepath.Join(cfg.LogsDir, "pgn")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	var datagenBin, pythonBin string
	if !cfg.Cloud {
		var err error
		datagenBin, err = resolveBinary(cfg.Datagen, "./bin/datagen")
		if err != nil {
			return fmt.Errorf("loop: %w", err)
		}
		pythonBin, err = resolveBinary(cfg.Python, "python3")
		if err != nil {
			return fmt.Errorf("loop: %w", err)
		}
		if !fileExists(cfg.Trainer) {
			return fmt.Errorf("loop: trainer script not found: %s", cfg.Trainer)
		}
	}
	if !fileExists(cfg.Book) {
		return fmt.Errorf("loop: opening book not found: %s", cfg.Book)
	}

	if cfg.Cloud {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		stopSig := make(chan struct{})
		defer func() {
			signal.Stop(sigCh)
			close(stopSig)
		}()
		go func() {
			select {
			case sig := <-sigCh:
				fmt.Fprintf(os.Stderr, "\n[loop] received %v — running cloud VM cleanup before exit\n", sig)
				runCloudCleanup(cfg.GCPDir, filepath.Join(cfg.LogsDir, "cloud_cleanup_signal.log"), os.Stderr)
				os.Exit(130)
			case <-stopSig:
			}
		}()
	}

	if err := ensureEloHistoryHeader(csvPath); err != nil {
		return fmt.Errorf("loop: %w", err)
	}

	state, err := loadLoopState(csvPath)
	if err != nil {
		return fmt.Errorf("loop: %w", err)
	}

	if !state.hasBaseline && cfg.RunInitialGauntlet {
		fmt.Printf("[loop] running generation 0 HCE baseline gauntlet\n")
		gRes, err := runGauntlet(GauntletConfig{
			Engine:               cfg.Engine,
			Stockfish:            cfg.Stockfish,
			Fastchess:            cfg.Fastchess,
			Ordo:                 cfg.Ordo,
			NNUE:                 "",
			Book:                 cfg.Book,
			TC:                   cfg.GauntletTC,
			Mode:                 cfg.GauntletMode,
			ExtraAnchorsFile:     cfg.ExtraAnchorsFile,
			ExtraAnchorsExplicit: cfg.ExtraAnchorsExplicit,
			PoolPGN:              cfg.PoolPGN,
			PoolPGNExplicit:      cfg.PoolPGNExplicit,
			OrdoSims:             cfg.OrdoSims,
			Rounds:               cfg.GauntletRounds,
			Concurrency:          cfg.SPRTConcurrency,
			Gen:                  0,
			LogsDir:              cfg.LogsDir,
		})
		if err != nil {
			return fmt.Errorf("loop: generation 0 baseline gauntlet failed: %w", err)
		}
		state.hasBaseline = true
		state.lastOrdoElo = gRes.AbsElo
		state.lastOrdoError = gRes.AbsError

		if err := appendEloHistoryRow(csvPath, EloHistoryRow{
			Timestamp:    time.Now().UTC().Format(time.RFC3339),
			Generation:   0,
			NetworkID:    "hce_baseline",
			SPRTVerdict:  verdictBaseline,
			OrdoAbsElo:   gRes.AbsElo,
			OrdoAbsError: gRes.AbsError,
		}); err != nil {
			return fmt.Errorf("loop: %w", err)
		}
	}

	startGen := state.nextGen
	for i := 0; cfg.MaxGens == 0 || i < cfg.MaxGens; i++ {
		gen := startGen + i
		fmt.Printf("[loop] === generation %d starting (cloud=%v) ===\n", gen, cfg.Cloud)

		var metrics TrainMetrics
		if cfg.Cloud {
			// 1+2. Cloud CPU datagen + ephemeral T4 GPU training + download + guaranteed VM cleanup
			metrics, err = runCloudIteration(cfg, gen, championNNUE, candNNUE)
			if err != nil {
				return fmt.Errorf("loop: gen %d %w", gen, err)
			}
		} else {
			// 1. Self-play datagen
			outBin := filepath.Join(cfg.DataDir, fmt.Sprintf("gen_%04d.bin", gen))
			dgLog := filepath.Join(cfg.LogsDir, fmt.Sprintf("datagen_gen_%04d.log", gen))
			dgArgs := buildDatagenArgs(cfg, championNNUE, outBin)
			fmt.Printf("[loop] gen %d step 1/4: datagen -> %s\n", gen, outBin)
			_, dgCode, err := runCommandWithLog(datagenBin, dgArgs, dgLog, os.Stdout)
			if err != nil {
				return fmt.Errorf("loop: gen %d datagen failed: %w", gen, err)
			}
			if dgCode != 0 {
				return fmt.Errorf("loop: gen %d datagen exited with code %d (see %s)", gen, dgCode, dgLog)
			}

			// 2. Sliding replay window training
			shards, err := selectReplayShards(cfg.DataDir, gen, cfg.WindowShards)
			if err != nil {
				return fmt.Errorf("loop: gen %d shard selection failed: %w", gen, err)
			}
			trainLog := filepath.Join(cfg.LogsDir, fmt.Sprintf("train_gen_%04d.log", gen))
			trainArgs := buildTrainArgs(cfg, shards, championPT, candNNUE, candPT)
			fmt.Printf("[loop] gen %d step 2/4: train on %d shard(s) -> %s\n", gen, len(shards), strings.Join(shards, ", "))
			trainOut, trainCode, err := runCommandWithLog(pythonBin, trainArgs, trainLog, os.Stdout)
			if err != nil {
				return fmt.Errorf("loop: gen %d trainer failed: %w", gen, err)
			}
			if trainCode != 0 {
				return fmt.Errorf("loop: gen %d trainer exited with code %d (see %s)", gen, trainCode, trainLog)
			}
			metrics, err = parseTrainMetrics(trainOut)
			if err != nil {
				return fmt.Errorf("loop: gen %d parse trainer metrics failed: %w (see %s)", gen, err, trainLog)
			}
		}

		// 3. SPRT gate
		fmt.Printf("[loop] gen %d step 3/4: SPRT gate\n", gen)
		sprtRes, err := runSPRT(SPRTConfig{
			Engine:      cfg.Engine,
			Fastchess:   cfg.Fastchess,
			Candidate:   candNNUE,
			Champion:    championNNUE,
			Book:        cfg.Book,
			TC:          cfg.SPRTTC,
			Elo0:        cfg.Elo0,
			Elo1:        cfg.Elo1,
			Alpha:       0.05,
			Beta:        0.05,
			Concurrency: cfg.SPRTConcurrency,
			MaxRounds:   cfg.SPRTMaxRounds,
			Gen:         gen,
			NetsDir:     cfg.NetsDir,
			LogsDir:     cfg.LogsDir,
		})
		if err != nil {
			return fmt.Errorf("loop: gen %d SPRT failed: %w", gen, err)
		}

		promoted := sprtRes.Verdict == VerdictPromoted
		if !cfg.Cloud {
			if err := applyCheckpointVerdict(cfg.NetsDir, gen, candPT, championPT, promoted); err != nil {
				return fmt.Errorf("loop: gen %d checkpoint verdict failed: %w", gen, err)
			}
		}

		// 4. Periodic Ordo calibration
		if promoted {
			state.promotedCount++
		}
		if shouldRunOrdoGauntlet(promoted, state.promotedCount, cfg.GauntletEvery) {
			fmt.Printf("[loop] gen %d step 4/4: Ordo calibration (%s, promoted #%d)\n", gen, cfg.GauntletMode, state.promotedCount)
			gRes, err := runGauntlet(GauntletConfig{
				Engine:               cfg.Engine,
				Stockfish:            cfg.Stockfish,
				Fastchess:            cfg.Fastchess,
				Ordo:                 cfg.Ordo,
				NNUE:                 championNNUE,
				Book:                 cfg.Book,
				TC:                   cfg.GauntletTC,
				Mode:                 cfg.GauntletMode,
				ExtraAnchorsFile:     cfg.ExtraAnchorsFile,
				ExtraAnchorsExplicit: cfg.ExtraAnchorsExplicit,
				PoolPGN:              cfg.PoolPGN,
				PoolPGNExplicit:      cfg.PoolPGNExplicit,
				OrdoSims:             cfg.OrdoSims,
				Rounds:               cfg.GauntletRounds,
				Concurrency:          cfg.SPRTConcurrency,
				Gen:                  gen,
				LogsDir:              cfg.LogsDir,
			})
			if err != nil {
				return fmt.Errorf("loop: gen %d gauntlet failed: %w", gen, err)
			}
			state.lastOrdoElo = gRes.AbsElo
			state.lastOrdoError = gRes.AbsError
		}

		// 5. Telemetry
		networkID := filepath.Base(sprtRes.ArchivePath)
		row := EloHistoryRow{
			Timestamp:        time.Now().UTC().Format(time.RFC3339),
			Generation:       gen,
			NetworkID:        networkID,
			DatasetPositions: metrics.Positions,
			TrainLoss:        metrics.TrainLoss,
			ValLoss:          metrics.ValLoss,
			SPRTVerdict:      sprtRes.Verdict,
			SPRTGames:        sprtRes.Games,
			SPRTLLR:          sprtRes.LLR,
			SPRTEloDelta:     sprtRes.EloDelta,
			SPRTEloError:     sprtRes.EloError,
			OrdoAbsElo:       state.lastOrdoElo,
			OrdoAbsError:     state.lastOrdoError,
		}
		if err := appendEloHistoryRow(csvPath, row); err != nil {
			return fmt.Errorf("loop: gen %d append telemetry failed: %w", gen, err)
		}
		fmt.Printf("[loop] === generation %d done: verdict=%s games=%d llr=%.2f elo=%.2f+/-%.2f ordo=%.1f+/-%.1f ===\n",
			gen, row.SPRTVerdict, row.SPRTGames, row.SPRTLLR, row.SPRTEloDelta, row.SPRTEloError, row.OrdoAbsElo, row.OrdoAbsError)
	}

	return nil
}

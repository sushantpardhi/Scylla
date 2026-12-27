package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "sprt":
		fs := flag.NewFlagSet("sprt", flag.ExitOnError)
		cfg := SPRTConfig{
			Alpha:   0.05,
			Beta:    0.05,
			NetsDir: "nets",
			LogsDir: "logs",
		}
		fs.StringVar(&cfg.Engine, "engine", "./bin/scylla", "path to Scylla UCI engine binary")
		fs.StringVar(&cfg.Fastchess, "fastchess", "fastchess", "path to fastchess binary (fallback ./bin/fastchess)")
		fs.StringVar(&cfg.Candidate, "candidate", "", "path to candidate .nnue file (required)")
		fs.StringVar(&cfg.Champion, "champion", "nets/champion.nnue", "path to champion .nnue file (missing => HCE baseline)")
		fs.StringVar(&cfg.Book, "book", "books/openings.epd", "path to EPD opening book")
		fs.StringVar(&cfg.TC, "tc", "10+0.1", "time control (e.g. 10+0.1 or nodes=25000)")
		fs.Float64Var(&cfg.Elo0, "elo0", 0.0, "SPRT null hypothesis Elo delta")
		fs.Float64Var(&cfg.Elo1, "elo1", 5.0, "SPRT alternative hypothesis Elo delta")
		fs.IntVar(&cfg.Concurrency, "concurrency", 4, "number of concurrent games")
		fs.IntVar(&cfg.MaxRounds, "max-rounds", 5000, "maximum number of paired rounds")
		fs.IntVar(&cfg.Gen, "gen", 1, "generation number")
		_ = fs.Parse(os.Args[2:])
		if cfg.Concurrency >= runtime.NumCPU() {
			fmt.Fprintf(os.Stderr, "WARNING: concurrency=%d >= NumCPU=%d may cause CPU oversubscription and time forfeits\n", cfg.Concurrency, runtime.NumCPU())
		}

		res, err := runSPRT(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arena sprt error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf(
			"SPRT verdict=%s games=%d llr=%.2f elo=%.2f+/-%.2f archive=%s\n",
			res.Verdict, res.Games, res.LLR, res.EloDelta, res.EloError, res.ArchivePath,
		)

	case "gauntlet":
		fs := flag.NewFlagSet("gauntlet", flag.ExitOnError)
		cfg := GauntletConfig{
			LogsDir: "logs",
		}
		fs.StringVar(&cfg.Engine, "engine", "./bin/scylla", "path to Scylla UCI engine binary")
		fs.StringVar(&cfg.Stockfish, "stockfish", "stockfish", "path to Stockfish binary")
		fs.StringVar(&cfg.Fastchess, "fastchess", "fastchess", "path to fastchess binary (fallback ./bin/fastchess)")
		fs.StringVar(&cfg.Ordo, "ordo", "ordo", "path to ordo binary (fallback ./bin/ordo)")
		fs.StringVar(&cfg.NNUE, "nnue", "nets/champion.nnue", "path to .nnue file (empty/missing => UseNNUE=false)")
		fs.StringVar(&cfg.Book, "book", "books/openings.epd", "path to EPD opening book")
		fs.StringVar(&cfg.TC, "tc", "10+0.1", "time control (e.g. 10+0.1 or nodes=25000)")
		fs.StringVar(&cfg.Mode, "mode", "gauntlet", "tournament mode: gauntlet or round-robin (fastchess roundrobin)")
		fs.StringVar(&cfg.PlayerName, "player-name", "", "override player name for Scylla (defaults to Scylla_GenXXXX when -gen > 0)")
		fs.StringVar(&cfg.PoolPGN, "pool-pgn", "", "optional cumulative PGN pool path to append games to and rate with Ordo")
		fs.StringVar(&cfg.ExtraAnchorsFile, "extra-anchors", "", "optional JSON file of external anchor engines")
		fs.IntVar(&cfg.OrdoSims, "ordo-sims", 100, "Ordo bootstrap simulations for error bars (<0 disables -s)")
		fs.IntVar(&cfg.Rounds, "rounds", 50, "paired rounds per opponent (2 games per round)")
		fs.IntVar(&cfg.Concurrency, "concurrency", 4, "number of concurrent games")
		fs.IntVar(&cfg.Gen, "gen", 0, "generation number (defaults to next generation from logs/elo_history.csv)")
		_ = fs.Parse(os.Args[2:])
		if cfg.Concurrency >= runtime.NumCPU() {
			fmt.Fprintf(os.Stderr, "WARNING: concurrency=%d >= NumCPU=%d may cause CPU oversubscription and time forfeits\n", cfg.Concurrency, runtime.NumCPU())
		}
		genExplicit := false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "gen":
				genExplicit = true
			case "extra-anchors":
				cfg.ExtraAnchorsExplicit = true
			case "pool-pgn":
				cfg.PoolPGNExplicit = true
			}
		})
		if !genExplicit {
			csvPath := filepath.Join(cfg.LogsDir, "elo_history.csv")
			if state, err := loadLoopState(csvPath); err == nil {
				cfg.Gen = state.nextGen
			} else {
				cfg.Gen = 1
			}
		}

		res, err := runGauntlet(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arena gauntlet error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf(
			"GAUNTLET gen=%d player=%s ordo_abs_elo=%.1f ordo_abs_error=%.1f csv=%s\n",
			cfg.Gen, res.PlayerName, res.AbsElo, res.AbsError, res.OrdoCSVPath,
		)

	case "loop":
		fs := flag.NewFlagSet("loop", flag.ExitOnError)
		cfg := LoopConfig{
			DataDir: "data",
			NetsDir: "nets",
			LogsDir: "logs",
			Elo0:    0.0,
			Elo1:    5.0,
		}
		fs.IntVar(&cfg.MaxGens, "max-gens", 100, "maximum generations to run (0 = infinite)")
		fs.IntVar(&cfg.GamesPerGen, "games-per-gen", 10000, "self-play games generated per generation")
		fs.Uint64Var(&cfg.DatagenNodes, "datagen-nodes", 5000, "hard node limit per move during datagen")
		fs.IntVar(&cfg.DatagenThreads, "datagen-threads", runtime.NumCPU(), "parallel worker threads for datagen")
		fs.IntVar(&cfg.WindowShards, "window-shards", 4, "sliding replay window size in generation shards")
		fs.IntVar(&cfg.Epochs, "epochs", defaultFineTuneEpochs, "training epochs (defaults to 30 scratch, 15 fine-tune if unset)")
		fs.StringVar(&cfg.SPRTTC, "sprt-tc", "10+0.1", "SPRT match time control (e.g. 10+0.1 or nodes=25000)")
		fs.IntVar(&cfg.SPRTConcurrency, "sprt-concurrency", 4, "number of concurrent games in SPRT and gauntlet")
		fs.IntVar(&cfg.SPRTMaxRounds, "max-rounds", 5000, "maximum paired rounds per SPRT match")
		fs.Float64Var(&cfg.Elo0, "elo0", 0.0, "SPRT null hypothesis Elo delta")
		fs.Float64Var(&cfg.Elo1, "elo1", 5.0, "SPRT alternative hypothesis Elo delta")
		fs.IntVar(&cfg.GauntletEvery, "gauntlet-every", 2, "run Ordo gauntlet every N promoted nets (0 disables)")
		fs.StringVar(&cfg.GauntletTC, "gauntlet-tc", "", "gauntlet time control (defaults to --sprt-tc)")
		fs.IntVar(&cfg.GauntletRounds, "gauntlet-rounds", 50, "paired rounds per opponent in Ordo gauntlet")
		fs.StringVar(&cfg.GauntletMode, "mode", "gauntlet", "calibration tournament mode: gauntlet or round-robin (fastchess roundrobin)")
		fs.StringVar(&cfg.ExtraAnchorsFile, "extra-anchors", "", "optional JSON file of external anchor engines (auto-loads anchors.json if present)")
		fs.StringVar(&cfg.PoolPGN, "pool-pgn", "", "optional cumulative PGN pool path (defaults to logs/pgn/pool_<tc>.pgn)")
		fs.IntVar(&cfg.OrdoSims, "ordo-sims", 100, "Ordo bootstrap simulations for error bars (<0 disables -s)")
		fs.BoolVar(&cfg.Cloud, "cloud", false, "run datagen and GPU training on GCP VMs via gcp/ scripts with automatic teardown")
		fs.BoolVar(&cfg.DryRun, "dry-run", false, "print planned execution steps (including cloud VM lifecycle) without running commands")
		fs.Int64Var(&cfg.CloudPositions, "cloud-positions", defaultCloudPositions, "target positions per generation in cloud mode")
		fs.IntVar(&cfg.CloudSuperbatches, "cloud-superbatches", defaultCloudSuperbatches, "bullet training superbatches in cloud mode")
		fs.IntVar(&cfg.CloudWorkers, "cloud-workers", 1, "number of parallel CPU workers for cloud datagen")
		fs.StringVar(&cfg.GCPDir, "gcp-dir", defaultGCPDir, "path to GCP lifecycle scripts directory")
		fs.BoolVar(&cfg.RunInitialGauntlet, "run-initial-gauntlet", false, "run Generation 0 HCE baseline gauntlet if absent")
		fs.StringVar(&cfg.Engine, "engine", "./bin/scylla", "path to Scylla UCI engine binary")
		fs.StringVar(&cfg.Datagen, "datagen", "./bin/datagen", "path to datagen binary")
		fs.StringVar(&cfg.Python, "python", "trainer/.venv/bin/python", "path to trainer Python executable")
		fs.StringVar(&cfg.Trainer, "trainer", "trainer/train.py", "path to trainer script")
		fs.StringVar(&cfg.Stockfish, "stockfish", "stockfish", "path to Stockfish binary")
		fs.StringVar(&cfg.Fastchess, "fastchess", "fastchess", "path to fastchess binary (fallback ./bin/fastchess)")
		fs.StringVar(&cfg.Ordo, "ordo", "ordo", "path to ordo binary (fallback ./bin/ordo)")
		fs.StringVar(&cfg.Book, "book", "books/openings.epd", "path to EPD opening book")
		_ = fs.Parse(os.Args[2:])
		if cfg.SPRTConcurrency >= runtime.NumCPU() {
			fmt.Fprintf(os.Stderr, "WARNING: sprt-concurrency=%d >= NumCPU=%d may cause CPU oversubscription and time forfeits\n", cfg.SPRTConcurrency, runtime.NumCPU())
		}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "epochs":
				cfg.EpochsExplicit = true
			case "extra-anchors":
				cfg.ExtraAnchorsExplicit = true
			case "pool-pgn":
				cfg.PoolPGNExplicit = true
			}
		})

		if err := runLoop(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "arena loop error: %v\n", err)
			os.Exit(1)
		}

	case "-h", "--help", "help":
		printUsage()

	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: arena <sprt|gauntlet|loop> [flags]")
}

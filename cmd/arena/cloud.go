package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	defaultCloudPositions    int64 = 50_000_000
	defaultCloudSuperbatches       = 30
	defaultGCPDir                  = "gcp"
	defaultGCPBucket               = "gs://scylla-datagen-fleet-acumen-518509-c8"
)

// cloudStep describes one shell script invocation in the GCP cloud training lifecycle.
type cloudStep struct {
	Name   string
	Script string
	Args   []string
}

func (s cloudStep) String() string {
	if len(s.Args) == 0 {
		return s.Script
	}
	return s.Script + " " + strings.Join(s.Args, " ")
}

func cloudRunID(gen int) string {
	return fmt.Sprintf("scylla-gen%04d", gen)
}

func resolveGCPDir(gcpDir string) string {
	if gcpDir == "" {
		return defaultGCPDir
	}
	return gcpDir
}

func resolveCloudPositions(pos int64) int64 {
	if pos <= 0 {
		return defaultCloudPositions
	}
	return pos
}

func resolveCloudSuperbatches(sb int) int {
	if sb <= 0 {
		return defaultCloudSuperbatches
	}
	return sb
}

func buildCloudCleanupSteps(gcpDir string) []cloudStep {
	dir := resolveGCPDir(gcpDir)
	return []cloudStep{
		{
			Name:   "delete-gpu",
			Script: filepath.Join(dir, "delete-gpu.sh"),
			Args:   []string{"--force"},
		},
		{
			Name:   "stop-cpu",
			Script: filepath.Join(dir, "stop-cpu.sh"),
		},
	}
}

// buildCloudLifecyclePlan returns the full ordered VM lifecycle for one cloud generation,
// including the guaranteed teardown steps executed on exit/error/SIGINT/SIGTERM.
func buildCloudLifecyclePlan(cfg LoopConfig, gen int, championNNUE, candNNUE string) ([]cloudStep, []cloudStep) {
	dir := resolveGCPDir(cfg.GCPDir)
	runID := cloudRunID(gen)
	targetPos := resolveCloudPositions(cfg.CloudPositions)
	gamesPerShard := cfg.GamesPerGen
	if gamesPerShard <= 0 {
		gamesPerShard = 100000
	}
	nodes := cfg.DatagenNodes
	if nodes == 0 {
		nodes = 5000
	}
	sb := resolveCloudSuperbatches(cfg.CloudSuperbatches)
	outName := filepath.Base(candNNUE)
	if outName == "" || outName == "." {
		outName = "candidate.nnue"
	}

	steps := []cloudStep{
		{
			Name:   "start-cpu",
			Script: filepath.Join(dir, "start-cpu.sh"),
		},
		{
			Name:   "datagen-batch",
			Script: filepath.Join(dir, "run-datagen-batch.sh"),
			Args: []string{
				runID,
				strconv.FormatInt(targetPos, 10),
				strconv.Itoa(gamesPerShard),
				strconv.FormatUint(nodes, 10),
				"1",
				championNNUE,
			},
		},
		{
			Name:   "create-gpu",
			Script: filepath.Join(dir, "create-gpu.sh"),
		},
		{
			Name:   "gpu-train",
			Script: filepath.Join(dir, "run-gpu-train-remote.sh"),
			Args: []string{
				runID,
				outName,
				strconv.Itoa(sb),
				"1",
			},
		},
		{
			Name:   "sync-down",
			Script: filepath.Join(dir, "sync-down.sh"),
			Args: []string{
				fmt.Sprintf("%s/weights/%s/%s", defaultGCPBucket, runID, outName),
				candNNUE,
			},
		},
	}

	return steps, buildCloudCleanupSteps(dir)
}

// buildCloudPipelineArgs constructs args for gcp/pipeline.sh, which handles SSH,
// GCS transfers, resumable datagen, T4 training, and guaranteed GPU deletion.
func buildCloudPipelineArgs(cfg LoopConfig, gen int, runID, championNNUE, candNNUE string) []string {
	targetPos := resolveCloudPositions(cfg.CloudPositions)
	gamesPerShard := cfg.GamesPerGen
	if gamesPerShard <= 0 {
		gamesPerShard = 100000
	}
	nodes := cfg.DatagenNodes
	if nodes == 0 {
		nodes = 5000
	}
	sb := resolveCloudSuperbatches(cfg.CloudSuperbatches)
	workers := cfg.CloudWorkers
	if workers <= 0 {
		workers = 1
	}

	return []string{
		"--run-id", runID,
		"--target-positions", strconv.FormatInt(targetPos, 10),
		"--games-per-shard", strconv.Itoa(gamesPerShard),
		"--nodes", strconv.FormatUint(nodes, 10),
		"--superbatches", strconv.Itoa(sb),
		"--cpu-workers", strconv.Itoa(workers),
		"--champion-net", championNNUE,
		"--out-net", candNNUE,
	}
}

func runCloudCleanup(gcpDir string, logPath string, out io.Writer) {
	steps := buildCloudCleanupSteps(gcpDir)
	for _, s := range steps {
		if out != nil {
			fmt.Fprintf(out, "[cloud-cleanup] running %s\n", s.String())
		}
		_, code, err := runCommandWithLog(s.Script, s.Args, logPath, out)
		if err != nil {
			if out != nil {
				fmt.Fprintf(out, "[cloud-cleanup] WARNING: %s failed: %v\n", s.Name, err)
			}
			continue
		}
		if code != 0 && out != nil {
			fmt.Fprintf(out, "[cloud-cleanup] WARNING: %s exited with code %d\n", s.Name, code)
		}
	}
}

func runCloudIteration(cfg LoopConfig, gen int, championNNUE, candNNUE string) (TrainMetrics, error) {
	dir := resolveGCPDir(cfg.GCPDir)
	pipelineScript := filepath.Join(dir, "pipeline.sh")
	if !fileExists(pipelineScript) {
		return TrainMetrics{}, fmt.Errorf("cloud pipeline script not found: %s", pipelineScript)
	}

	runID := cloudRunID(gen)
	cleanupLog := filepath.Join(cfg.LogsDir, fmt.Sprintf("cloud_cleanup_gen_%04d.log", gen))
	defer runCloudCleanup(dir, cleanupLog, os.Stdout)

	args := buildCloudPipelineArgs(cfg, gen, runID, championNNUE, candNNUE)
	logPath := filepath.Join(cfg.LogsDir, fmt.Sprintf("cloud_gen_%04d.log", gen))
	fmt.Printf("[loop] gen %d cloud: %s %s\n", gen, pipelineScript, strings.Join(args, " "))
	_, code, err := runCommandWithLog(pipelineScript, args, logPath, os.Stdout)
	if err != nil {
		return TrainMetrics{}, fmt.Errorf("cloud pipeline failed: %w", err)
	}
	if code != 0 {
		return TrainMetrics{}, fmt.Errorf("cloud pipeline exited with code %d (see %s)", code, logPath)
	}
	if !fileExists(candNNUE) {
		return TrainMetrics{}, fmt.Errorf("cloud pipeline completed but candidate network missing: %s", candNNUE)
	}

	return TrainMetrics{
		Positions: resolveCloudPositions(cfg.CloudPositions),
	}, nil
}

func printLoopDryRun(cfg LoopConfig, gen int, championNNUE, championPT, candNNUE, candPT string) {
	mode, err := normalizeTournamentMode(cfg.GauntletMode)
	if err != nil {
		mode = cfg.GauntletMode
	}
	anchors := resolveDefaultExtraAnchors(cfg.ExtraAnchorsFile, cfg.ExtraAnchorsExplicit)
	poolPGN := cfg.PoolPGN
	if poolPGN == "" && !cfg.PoolPGNExplicit {
		poolPGN = defaultPoolPGNPath(cfg.LogsDir, cfg.GauntletTC)
	}
	ordoSims := cfg.OrdoSims
	if ordoSims == 0 {
		ordoSims = 100
	}

	fmt.Printf("[dry-run] arena loop (cloud=%v, gen=%d, max-gens=%d)\n", cfg.Cloud, gen, cfg.MaxGens)
	if cfg.Cloud {
		steps, cleanup := buildCloudLifecyclePlan(cfg, gen, championNNUE, candNNUE)
		fmt.Printf("[dry-run] cloud VM lifecycle (orchestrated via %s/pipeline.sh):\n", resolveGCPDir(cfg.GCPDir))
		for i, s := range steps {
			fmt.Printf("  %d. [%s] %s\n", i+1, s.Name, s.String())
		}
		fmt.Printf("[dry-run] guaranteed teardown (defer + SIGINT/SIGTERM):\n")
		for _, c := range cleanup {
			fmt.Printf("  - [%s] %s\n", c.Name, c.String())
		}
		fmt.Printf("[dry-run] pipeline invocation: %s %s\n",
			filepath.Join(resolveGCPDir(cfg.GCPDir), "pipeline.sh"),
			strings.Join(buildCloudPipelineArgs(cfg, gen, cloudRunID(gen), championNNUE, candNNUE), " "),
		)
	} else {
		outBin := filepath.Join(cfg.DataDir, fmt.Sprintf("gen_%04d.bin", gen))
		fmt.Printf("[dry-run] 1. datagen: %s %s\n", cfg.Datagen, strings.Join(buildDatagenArgs(cfg, championNNUE, outBin), " "))
		fmt.Printf("[dry-run] 2. train: %s %s\n", cfg.Python, strings.Join(buildTrainArgs(cfg, []string{outBin}, championPT, candNNUE, candPT), " "))
	}

	fmt.Printf("[dry-run] 3. SPRT gate: engine=%s cand=%s champ=%s book=%s tc=%s elo0=%.2f elo1=%.2f concurrency=%d\n",
		cfg.Engine, candNNUE, championNNUE, cfg.Book, cfg.SPRTTC, cfg.Elo0, cfg.Elo1, cfg.SPRTConcurrency)
	fmt.Printf("[dry-run] 4. calibration: mode=%s player=Scylla_Gen%04d tc=%s rounds=%d ordo-sims=%d extra-anchors=%q pool-pgn=%q\n",
		mode, gen, cfg.GauntletTC, cfg.GauntletRounds, ordoSims, anchors, poolPGN)
	fmt.Printf("[dry-run] 5. telemetry: %s\n", filepath.Join(cfg.LogsDir, "elo_history.csv"))
}

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sushantpardhi/scylla/internal/nnue"
)

type datagenConfig struct {
	threads     int
	games       int
	nodes       uint64
	softNodes   uint64
	hashMB      int
	nnuePath    string
	bookPath    string
	randomPlies int
	seed        uint64
	outPath     string
}

type datagenStats struct {
	games     int64
	positions int64
	bytes     int64
	elapsed   time.Duration
}

func runDatagen(cfg datagenConfig, logOut io.Writer) (datagenStats, error) {
	if cfg.outPath == "" {
		return datagenStats{}, fmt.Errorf("--out is required")
	}
	if cfg.threads < 1 {
		return datagenStats{}, fmt.Errorf("--threads must be >= 1, got %d", cfg.threads)
	}
	if cfg.games < 1 {
		return datagenStats{}, fmt.Errorf("--games must be >= 1, got %d", cfg.games)
	}
	if cfg.nodes < 1 {
		return datagenStats{}, fmt.Errorf("--nodes must be >= 1, got %d", cfg.nodes)
	}
	if cfg.hashMB < 1 {
		return datagenStats{}, fmt.Errorf("--hash must be >= 1, got %d", cfg.hashMB)
	}
	if cfg.randomPlies < 0 {
		return datagenStats{}, fmt.Errorf("--random-plies must be >= 0, got %d", cfg.randomPlies)
	}

	dir := filepath.Dir(cfg.outPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return datagenStats{}, fmt.Errorf("create output directory %s: %w", dir, err)
		}
	}

	var net *nnue.Network
	if cfg.nnuePath != "" {
		var err error
		net, err = nnue.LoadFile(cfg.nnuePath)
		if err != nil {
			return datagenStats{}, fmt.Errorf("load nnue %s: %w", cfg.nnuePath, err)
		}
	}

	var bookLines []string
	if cfg.bookPath != "" {
		var err error
		bookLines, err = loadBook(cfg.bookPath)
		if err != nil {
			return datagenStats{}, fmt.Errorf("load book %s: %w", cfg.bookPath, err)
		}
	}

	activeWorkers := cfg.threads
	if cfg.games < activeWorkers {
		activeWorkers = cfg.games
	}

	shardPaths := make([]string, activeWorkers)
	errs := make([]error, activeWorkers)

	var gamesClaimed atomic.Int64
	var gamesDone atomic.Int64
	var posCount atomic.Int64

	start := time.Now()
	stopTicker := make(chan struct{})
	var tickerWG sync.WaitGroup
	if logOut != nil {
		tickerWG.Add(1)
		go func() {
			defer tickerWG.Done()
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stopTicker:
					return
				case <-ticker.C:
					elapsed := time.Since(start).Seconds()
					if elapsed <= 0 {
						continue
					}
					g := gamesDone.Load()
					p := posCount.Load()
					fmt.Fprintf(logOut, "progress games=%d/%d positions=%d games/sec=%.2f positions/sec=%.1f\n",
						g, cfg.games, p, float64(g)/elapsed, float64(p)/elapsed)
				}
			}
		}()
	}

	var wg sync.WaitGroup
	for w := 0; w < activeWorkers; w++ {
		shardPath := fmt.Sprintf("%s.part.%d", cfg.outPath, w)
		shardPaths[w] = shardPath

		wCfg := workerConfig{
			id:           w,
			totalGames:   int64(cfg.games),
			nodes:        cfg.nodes,
			softNodes:    cfg.softNodes,
			hashMB:       cfg.hashMB,
			net:          net,
			bookLines:    bookLines,
			randomPlies:  cfg.randomPlies,
			seed:         cfg.seed ^ (uint64(w+1) * 0x9E3779B97F4A7C15),
			shardPath:    shardPath,
			gamesClaimed: &gamesClaimed,
			gamesDone:    &gamesDone,
			posCount:     &posCount,
		}

		wg.Add(1)
		go func(idx int, c workerConfig) {
			defer wg.Done()
			errs[idx] = runWorker(c)
		}(w, wCfg)
	}

	wg.Wait()
	close(stopTicker)
	tickerWG.Wait()

	cleanupShards := func() {
		for _, p := range shardPaths {
			_ = os.Remove(p)
		}
	}

	for w, err := range errs {
		if err != nil {
			cleanupShards()
			return datagenStats{}, fmt.Errorf("worker %d failed: %w", w, err)
		}
	}

	totalBytes, err := mergeShards(cfg.outPath, shardPaths)
	if err != nil {
		cleanupShards()
		return datagenStats{}, err
	}

	stats := datagenStats{
		games:     gamesDone.Load(),
		positions: posCount.Load(),
		bytes:     totalBytes,
		elapsed:   time.Since(start),
	}

	if logOut != nil {
		secs := stats.elapsed.Seconds()
		if secs <= 0 {
			secs = 1e-9
		}
		fmt.Fprintf(logOut, "done games=%d positions=%d bytes=%d elapsed=%s games/sec=%.2f positions/sec=%.1f\n",
			stats.games, stats.positions, stats.bytes, stats.elapsed.Round(time.Millisecond),
			float64(stats.games)/secs, float64(stats.positions)/secs)
	}

	return stats, nil
}

func mergeShards(outPath string, shardPaths []string) (int64, error) {
	out, err := os.Create(outPath)
	if err != nil {
		return 0, fmt.Errorf("create output file %s: %w", outPath, err)
	}

	var totalBytes int64
	for _, shardPath := range shardPaths {
		in, err := os.Open(shardPath)
		if err != nil {
			_ = out.Close()
			return 0, fmt.Errorf("open shard %s: %w", shardPath, err)
		}
		n, err := io.Copy(out, in)
		closeErr := in.Close()
		if err != nil {
			_ = out.Close()
			return 0, fmt.Errorf("copy shard %s: %w", shardPath, err)
		}
		if closeErr != nil {
			_ = out.Close()
			return 0, fmt.Errorf("close shard %s: %w", shardPath, closeErr)
		}
		totalBytes += n
	}

	if err := out.Close(); err != nil {
		return 0, fmt.Errorf("close output file %s: %w", outPath, err)
	}

	for _, shardPath := range shardPaths {
		if err := os.Remove(shardPath); err != nil && !os.IsNotExist(err) {
			return 0, fmt.Errorf("remove shard %s: %w", shardPath, err)
		}
	}

	return totalBytes, nil
}

func main() {
	var cfg datagenConfig
	flag.IntVar(&cfg.threads, "threads", runtime.NumCPU(), "number of parallel self-play worker threads")
	flag.IntVar(&cfg.games, "games", 10000, "total number of self-play games across all workers")
	flag.Uint64Var(&cfg.nodes, "nodes", 5000, "hard node limit per move")
	flag.Uint64Var(&cfg.softNodes, "soft-nodes", 0, "optional soft node limit per move (finishes current iteration for cleaner labels)")
	flag.IntVar(&cfg.hashMB, "hash", 8, "per-worker transposition table size in MB")
	flag.StringVar(&cfg.nnuePath, "nnue", "", "optional path to .nnue network file (uses HCE when empty)")
	flag.StringVar(&cfg.bookPath, "book", "", "optional path to .epd/.fen opening book")
	flag.IntVar(&cfg.randomPlies, "random-plies", 8, "random legal plies from startpos (8 or 9 when --book is empty)")
	flag.Uint64Var(&cfg.seed, "seed", uint64(time.Now().UnixNano()), "deterministic base PRNG seed")
	var cpuProfile string
	flag.StringVar(&cpuProfile, "cpuprofile", "", "optional path to write Go CPU profile for PGO")
	flag.StringVar(&cfg.outPath, "out", "", "required output .bin path")
	flag.Parse()

	if cfg.softNodes == 0 && cfg.nodes > 0 {
		cfg.softNodes = cfg.nodes
	}

	if cpuProfile != "" {
		pf, err := os.Create(cpuProfile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "datagen error: create cpuprofile: %v\n", err)
			os.Exit(1)
		}
		if err := pprof.StartCPUProfile(pf); err != nil {
			_ = pf.Close()
			fmt.Fprintf(os.Stderr, "datagen error: start cpuprofile: %v\n", err)
			os.Exit(1)
		}
		defer func() {
			pprof.StopCPUProfile()
			_ = pf.Close()
		}()
	}

	if _, err := runDatagen(cfg, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "datagen error: %v\n", err)
		os.Exit(1)
	}
}

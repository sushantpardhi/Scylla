package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var stockfishAnchors = []int{1320, 1500, 1700, 1900, 2100, 2300, 2500, 2600, 2700, 2800, 2900, 3000, 3100, 3190}

// ExternalAnchor describes an optional external UCI engine (e.g. Berserk, Koivisto, Ethereal, RubiChess, older Stockfish)
// included alongside the Stockfish SF_* anchors in both fastchess and Ordo.
type ExternalAnchor struct {
	Name    string            `json:"name"`
	Cmd     string            `json:"cmd"`
	Elo     float64           `json:"elo"` // If > 0, written as a fixed anchor in ordo_anchors.csv.
	Options map[string]string `json:"options,omitempty"`
}

// GauntletConfig configures a multi-anchor fastchess + Ordo absolute Elo calibration run.
type GauntletConfig struct {
	Engine           string
	Stockfish        string
	Fastchess        string
	Ordo             string
	NNUE             string
	Book             string
	TC               string
	Mode             string // "gauntlet" (default) or "round-robin"
	PlayerName           string // Optional player name; defaults to Scylla_GenXXXX when Gen > 0 else Scylla_Current.
	PoolPGN              string // Optional cumulative PGN pool path; defaults to logs/pgn/pool_<tc>.pgn when not explicitly set.
	PoolPGNExplicit      bool   // True when caller explicitly set PoolPGN (even to "" to disable pooling).
	ExtraAnchorsFile     string
	ExtraAnchorsExplicit bool // True when caller explicitly set ExtraAnchorsFile (even to "" to disable auto-loading anchors.json).
	ExtraAnchors         []ExternalAnchor
	OrdoSims             int // Number of Ordo bootstrap simulations for error bars (0 => default 100, <0 => omit -s).
	Rounds           int
	Concurrency      int
	Gen              int
	LogsDir          string
}

// GauntletResult holds calibrated Ordo rating results and output artifact paths.
type GauntletResult struct {
	AbsElo       float64
	AbsError     float64
	PlayerName   string
	PGNPath      string
	PoolPGNPath  string
	OrdoTextPath string
	OrdoCSVPath  string
	AnchorsPath  string
	LogPath      string
}

func sanitizeTCForFilename(tc string) string {
	s := strings.TrimSpace(tc)
	if s == "" {
		return "default"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '+', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func defaultPoolPGNPath(logsDir, tc string) string {
	if logsDir == "" {
		logsDir = "logs"
	}
	return filepath.Join(logsDir, "pgn", fmt.Sprintf("pool_%s.pgn", sanitizeTCForFilename(tc)))
}

func resolveDefaultExtraAnchors(explicit string, explicitSet bool) string {
	if explicitSet {
		return explicit
	}
	if fileExists("anchors.json") {
		return "anchors.json"
	}
	return ""
}

func effectivePlayerName(cfg GauntletConfig) string {
	if cfg.PlayerName != "" {
		return cfg.PlayerName
	}
	if cfg.Gen > 0 {
		return fmt.Sprintf("Scylla_Gen%04d", cfg.Gen)
	}
	return "Scylla_Current"
}

func appendPGN(dstPath, srcPath string) error {
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		return fmt.Errorf("read source pgn %s: %w", srcPath, err)
	}
	if len(bytes.TrimSpace(srcBytes)) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("create pool pgn dir: %w", err)
	}

	var existing []byte
	if info, err := os.Stat(dstPath); err == nil && info.Size() > 0 {
		existing, err = os.ReadFile(dstPath)
		if err != nil {
			return fmt.Errorf("read existing pool pgn %s: %w", dstPath, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("stat pool pgn %s: %w", dstPath, err)
	}

	f, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open pool pgn %s: %w", dstPath, err)
	}
	if len(existing) > 0 {
		if !bytes.HasSuffix(existing, []byte("\n")) {
			if _, err := f.WriteString("\n\n"); err != nil {
				_ = f.Close()
				return fmt.Errorf("write pgn separator: %w", err)
			}
		} else if !bytes.HasSuffix(existing, []byte("\n\n")) {
			if _, err := f.WriteString("\n"); err != nil {
				_ = f.Close()
				return fmt.Errorf("write pgn separator: %w", err)
			}
		}
	}
	if _, err := f.Write(srcBytes); err != nil {
		_ = f.Close()
		return fmt.Errorf("append pgn to %s: %w", dstPath, err)
	}
	if !bytes.HasSuffix(srcBytes, []byte("\n")) {
		if _, err := f.WriteString("\n"); err != nil {
			_ = f.Close()
			return fmt.Errorf("write trailing newline to %s: %w", dstPath, err)
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync pool pgn %s: %w", dstPath, err)
	}
	return f.Close()
}

func loadExternalAnchors(path string) ([]ExternalAnchor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read extra anchors %s: %w", path, err)
	}
	var anchors []ExternalAnchor
	if err := json.Unmarshal(data, &anchors); err != nil {
		return nil, fmt.Errorf("parse extra anchors %s: %w", path, err)
	}
	for i, a := range anchors {
		if a.Name == "" || a.Cmd == "" {
			return nil, fmt.Errorf("extra anchor[%d] requires non-empty name and cmd", i)
		}
	}
	return anchors, nil
}

func writeOrdoAnchors(path string, extras []ExternalAnchor) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for _, elo := range stockfishAnchors {
		fmt.Fprintf(&b, "\"SF_%d\",%.1f\n", elo, float64(elo))
	}
	for _, a := range extras {
		if a.Elo > 0 {
			fmt.Fprintf(&b, "\"%s\",%.1f\n", a.Name, a.Elo)
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func normalizeTournamentMode(mode string) (string, error) {
	switch mode {
	case "", "gauntlet":
		return "gauntlet", nil
	case "round-robin", "roundrobin":
		return "roundrobin", nil
	default:
		return "", fmt.Errorf("unsupported mode %q (want gauntlet, roundrobin, or round-robin)", mode)
	}
}

func buildGauntletArgs(cfg GauntletConfig, useNNUE bool, pgnPath string) []string {
	mode, err := normalizeTournamentMode(cfg.Mode)
	if err != nil {
		mode = "gauntlet"
	}
	args := []string{
		"-tournament", mode,
		"-seeds", "1",
		"-engine",
		"cmd=" + cfg.Engine,
		"name=" + effectivePlayerName(cfg),
		"option.Hash=32",
		"option.Threads=1",
		"option.OwnBook=false",
	}
	if useNNUE {
		args = append(args, "option.UseNNUE=true", "option.EvalFile="+cfg.NNUE)
	} else {
		args = append(args, "option.UseNNUE=false")
	}

	args = append(args,
		"-engine",
		"cmd="+cfg.Engine,
		"name=Scylla_HCE",
		"option.Hash=32",
		"option.Threads=1",
		"option.OwnBook=false",
		"option.UseNNUE=false",
	)

	for _, elo := range stockfishAnchors {
		args = append(args,
			"-engine",
			"cmd="+cfg.Stockfish,
			fmt.Sprintf("name=SF_%d", elo),
			"option.Hash=32",
			"option.Threads=1",
			"option.UCI_LimitStrength=true",
			fmt.Sprintf("option.UCI_Elo=%d", elo),
		)
	}

	// Unanchored Stockfish tiers above UCI_Elo=3190; Ordo estimates their Elo
	// relative to the fixed SF_2100..SF_3190 anchors.
	args = append(args,
		"-engine",
		"cmd="+cfg.Stockfish,
		"name=SF_Nodes_50k",
		"option.Hash=32",
		"option.Threads=1",
		"option.UCI_LimitStrength=false",
		"nodes=50000",
		"-engine",
		"cmd="+cfg.Stockfish,
		"name=SF_Nodes_200k",
		"option.Hash=32",
		"option.Threads=1",
		"option.UCI_LimitStrength=false",
		"nodes=200000",
		"-engine",
		"cmd="+cfg.Stockfish,
		"name=SF_Full",
		"option.Hash=32",
		"option.Threads=1",
		"option.UCI_LimitStrength=false",
	)

	for _, a := range cfg.ExtraAnchors {
		args = append(args,
			"-engine",
			"cmd="+a.Cmd,
			"name="+a.Name,
			"option.Hash=32",
			"option.Threads=1",
		)
		keys := make([]string, 0, len(a.Options))
		for k := range a.Options {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, fmt.Sprintf("option.%s=%s", k, a.Options[k]))
		}
	}

	args = append(args,
		"-openings", "file="+cfg.Book, "format=epd", "order=random",
		"-games", "2",
		"-rounds", strconv.Itoa(cfg.Rounds),
		"-repeat",
	)
	args = append(args, tcArgs(cfg.TC)...)
	args = append(args,
		"-resign", "movecount=3", "score=500",
		"-draw", "movenumber=40", "movecount=8", "score=10",
		"-concurrency", strconv.Itoa(cfg.Concurrency),
		"-recover",
		"-config", "outname="+pgnPath+".config.json",
		"-pgnout", "file="+pgnPath, "append=false",
	)
	return args
}

func buildOrdoArgs(cfg GauntletConfig, pgnPath, anchorsPath, txtPath, csvPath string) []string {
	cpus := cfg.Concurrency
	if cpus <= 0 {
		cpus = 1
	}
	// Note: in ordo 1.2.6, -c/--csv writes CSV ratings (whereas -C writes the CFS matrix).
	// -G ignores disconnected-group warnings caused when Scylla sweeps a weak anchor (0%/100%).
	args := []string{
		"-p", pgnPath,
		"-m", anchorsPath,
		"-W",
		"-n", strconv.Itoa(cpus),
	}
	sims := cfg.OrdoSims
	if sims == 0 {
		sims = 100
	}
	if sims > 0 {
		args = append(args, "-s", strconv.Itoa(sims))
	}
	args = append(args,
		"-Q",
		"-G",
		"-o", txtPath,
		"-c", csvPath,
	)
	return args
}

func parseOrdoCSV(csvData string, targetPlayer string) (float64, float64, error) {
	r := csv.NewReader(strings.NewReader(csvData))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1

	playerCol := -1
	ratingCol := -1
	errorCol := -1
	headerSeen := false

	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, fmt.Errorf("parse ordo csv: %w", err)
		}
		if len(rec) == 0 {
			continue
		}

		if !headerSeen {
			for i, col := range rec {
				switch strings.ToUpper(strings.TrimSpace(col)) {
				case "PLAYER":
					playerCol = i
				case "RATING":
					ratingCol = i
				case "ERROR":
					errorCol = i
				}
			}
			if playerCol >= 0 && ratingCol >= 0 && errorCol >= 0 {
				headerSeen = true
				continue
			}
			// Fallback to standard ordo column indices: #, PLAYER, RATING, ERROR, ...
			playerCol = 1
			ratingCol = 2
			errorCol = 3
			headerSeen = true
		}

		if len(rec) <= errorCol || len(rec) <= ratingCol || len(rec) <= playerCol {
			continue
		}
		name := strings.TrimSpace(rec[playerCol])
		if name != targetPlayer {
			continue
		}

		ratingStr := strings.TrimSpace(rec[ratingCol])
		rating, err := strconv.ParseFloat(ratingStr, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid ordo rating %q for %s: %w", ratingStr, targetPlayer, err)
		}

		errStr := strings.TrimSpace(rec[errorCol])
		var errMargin float64
		if errStr != "" && errStr != "-" && errStr != "---" {
			errMargin, err = strconv.ParseFloat(errStr, 64)
			if err != nil {
				return 0, 0, fmt.Errorf("invalid ordo error %q for %s: %w", errStr, targetPlayer, err)
			}
		}
		return rating, errMargin, nil
	}

	return 0, 0, fmt.Errorf("player %q not found in ordo csv", targetPlayer)
}

// runGauntlet plays a paired gauntlet against Scylla_HCE and Stockfish anchors, then runs Ordo.
func runGauntlet(cfg GauntletConfig) (GauntletResult, error) {
	mode, err := normalizeTournamentMode(cfg.Mode)
	if err != nil {
		return GauntletResult{}, fmt.Errorf("gauntlet: %w", err)
	}
	cfg.Mode = mode
	if cfg.LogsDir == "" {
		cfg.LogsDir = "logs"
	}
	if cfg.Rounds <= 0 {
		cfg.Rounds = 50
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}

	fastchessBin, err := resolveBinary(cfg.Fastchess, "./bin/fastchess")
	if err != nil {
		return GauntletResult{}, err
	}
	ordoBin, err := resolveBinary(cfg.Ordo, "./bin/ordo")
	if err != nil {
		return GauntletResult{}, err
	}
	engineBin, err := resolveBinary(cfg.Engine, "./bin/scylla")
	if err != nil {
		return GauntletResult{}, err
	}
	sfBin, err := resolveBinary(cfg.Stockfish, "/opt/homebrew/bin/stockfish")
	if err != nil {
		return GauntletResult{}, err
	}
	cfg.Engine = engineBin
	cfg.Stockfish = sfBin

	if !fileExists(cfg.Book) {
		return GauntletResult{}, fmt.Errorf("gauntlet: opening book not found: %s", cfg.Book)
	}

	useNNUE := fileExists(cfg.NNUE)
	pgnDir := filepath.Join(cfg.LogsDir, "pgn")
	if err := os.MkdirAll(pgnDir, 0o755); err != nil {
		return GauntletResult{}, err
	}

	if cfg.ExtraAnchorsFile == "" && len(cfg.ExtraAnchors) == 0 {
		cfg.ExtraAnchorsFile = resolveDefaultExtraAnchors(cfg.ExtraAnchorsFile, cfg.ExtraAnchorsExplicit)
	}
	if cfg.ExtraAnchorsFile != "" {
		extras, err := loadExternalAnchors(cfg.ExtraAnchorsFile)
		if err != nil {
			return GauntletResult{}, err
		}
		cfg.ExtraAnchors = append(cfg.ExtraAnchors, extras...)
	}
	if cfg.PoolPGN == "" && !cfg.PoolPGNExplicit {
		cfg.PoolPGN = defaultPoolPGNPath(cfg.LogsDir, cfg.TC)
	}

	anchorsPath := filepath.Join(cfg.LogsDir, "ordo_anchors.csv")
	if err := writeOrdoAnchors(anchorsPath, cfg.ExtraAnchors); err != nil {
		return GauntletResult{}, fmt.Errorf("write ordo anchors: %w", err)
	}

	pgnPath := filepath.Join(pgnDir, fmt.Sprintf("gauntlet_gen_%04d.pgn", cfg.Gen))
	logPath := filepath.Join(cfg.LogsDir, fmt.Sprintf("gauntlet_gen_%04d.log", cfg.Gen))
	ordoTxtPath := filepath.Join(cfg.LogsDir, fmt.Sprintf("ordo_gen_%04d.txt", cfg.Gen))
	ordoCSVPath := filepath.Join(cfg.LogsDir, fmt.Sprintf("ordo_gen_%04d.csv", cfg.Gen))
	ordoLogPath := filepath.Join(cfg.LogsDir, fmt.Sprintf("ordo_gen_%04d.log", cfg.Gen))

	fcArgs := buildGauntletArgs(cfg, useNNUE, pgnPath)
	_, fcCode, err := runCommandWithLog(fastchessBin, fcArgs, logPath, os.Stdout)
	if err != nil {
		return GauntletResult{}, fmt.Errorf("gauntlet: failed running fastchess: %w", err)
	}
	if fcCode != 0 {
		return GauntletResult{}, fmt.Errorf("gauntlet: fastchess exited with code %d (see %s)", fcCode, logPath)
	}

	ordoInputPGN := pgnPath
	if cfg.PoolPGN != "" {
		if err := appendPGN(cfg.PoolPGN, pgnPath); err != nil {
			return GauntletResult{}, fmt.Errorf("gauntlet: %w", err)
		}
		ordoInputPGN = cfg.PoolPGN
	}

	ordoArgs := buildOrdoArgs(cfg, ordoInputPGN, anchorsPath, ordoTxtPath, ordoCSVPath)
	_, ordoCode, err := runCommandWithLog(ordoBin, ordoArgs, ordoLogPath, os.Stdout)
	if err != nil {
		return GauntletResult{}, fmt.Errorf("gauntlet: failed running ordo: %w", err)
	}
	if ordoCode != 0 {
		return GauntletResult{}, fmt.Errorf("gauntlet: ordo exited with code %d (see %s)", ordoCode, ordoLogPath)
	}

	csvBytes, err := os.ReadFile(ordoCSVPath)
	if err != nil {
		return GauntletResult{}, fmt.Errorf("gauntlet: read ordo csv: %w", err)
	}
	playerName := effectivePlayerName(cfg)
	absElo, absErr, err := parseOrdoCSV(string(csvBytes), playerName)
	if err != nil {
		return GauntletResult{}, fmt.Errorf("gauntlet: %w", err)
	}

	return GauntletResult{
		AbsElo:       absElo,
		AbsError:     absErr,
		PlayerName:   playerName,
		PGNPath:      pgnPath,
		PoolPGNPath:  cfg.PoolPGN,
		OrdoTextPath: ordoTxtPath,
		OrdoCSVPath:  ordoCSVPath,
		AnchorsPath:  anchorsPath,
		LogPath:      logPath,
	}, nil
}

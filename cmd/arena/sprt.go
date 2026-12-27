package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var (
	reElo   = regexp.MustCompile(`\bElo:\s*([+-]?\d+(?:\.\d+)?)\s*\+/-\s*(\d+(?:\.\d+)?)`)
	reLLR   = regexp.MustCompile(`\bLLR:\s*([+-]?\d+(?:\.\d+)?)\s*(?:\([^)]*\)\s*)?\(([+-]?\d+(?:\.\d+)?),\s*([+-]?\d+(?:\.\d+)?)\)`)
	reGames = regexp.MustCompile(`\bGames:\s*(\d+),`)
)

const (
	VerdictPromoted = "PROMOTED"
	VerdictRejected = "REJECTED"
)

// SPRTConfig configures a fastchess SPRT promotion match.
type SPRTConfig struct {
	Engine      string
	Fastchess   string
	Candidate   string
	Champion    string
	Book        string
	TC          string
	Elo0        float64
	Elo1        float64
	Alpha       float64
	Beta        float64
	Concurrency int
	MaxRounds   int
	Gen         int
	NetsDir     string
	LogsDir     string
}

// SPRTResult captures parsed fastchess SPRT metrics and terminal verdict.
type SPRTResult struct {
	Verdict     string
	Games       int
	LLR         float64
	LLRLower    float64
	LLRUpper    float64
	EloDelta    float64
	EloError    float64
	H1Accepted  bool
	H0Accepted  bool
	ExitCode    int
	ArchivePath string
	LogPath     string
	PGNPath     string
}

func resolveBinary(preferred, fallback string) (string, error) {
	if preferred != "" {
		if strings.ContainsRune(preferred, os.PathSeparator) {
			if info, err := os.Stat(preferred); err == nil && !info.IsDir() {
				return preferred, nil
			}
		} else if p, err := exec.LookPath(preferred); err == nil {
			return p, nil
		}
	}
	if fallback != "" {
		if strings.ContainsRune(fallback, os.PathSeparator) {
			if info, err := os.Stat(fallback); err == nil && !info.IsDir() {
				return fallback, nil
			}
		} else if p, err := exec.LookPath(fallback); err == nil {
			return p, nil
		}
	}
	if fallback != "" {
		return "", fmt.Errorf("binary not found: %q (fallback %q)", preferred, fallback)
	}
	return "", fmt.Errorf("binary not found: %q", preferred)
}

func tcArgs(tc string) []string {
	trimmed := strings.TrimSpace(tc)
	if strings.HasPrefix(trimmed, "nodes=") {
		return []string{"-each", "st=60", trimmed}
	}
	if strings.HasPrefix(trimmed, "tc=") {
		return []string{"-each", trimmed}
	}
	return []string{"-each", "tc=" + trimmed}
}

func buildSPRTArgs(cfg SPRTConfig, championExists bool, pgnPath string) []string {
	args := []string{
		"-engine",
		"cmd=" + cfg.Engine,
		"name=Scylla_Candidate",
		"option.Hash=32",
		"option.Threads=1",
		"option.OwnBook=false",
		"option.UseNNUE=true",
		"option.EvalFile=" + cfg.Candidate,
	}

	if championExists {
		args = append(args,
			"-engine",
			"cmd="+cfg.Engine,
			"name=Scylla_Champion",
			"option.Hash=32",
			"option.Threads=1",
			"option.OwnBook=false",
			"option.UseNNUE=true",
			"option.EvalFile="+cfg.Champion,
		)
	} else {
		args = append(args,
			"-engine",
			"cmd="+cfg.Engine,
			"name=Scylla_Champion",
			"option.Hash=32",
			"option.Threads=1",
			"option.OwnBook=false",
			"option.UseNNUE=false",
		)
	}

	args = append(args,
		"-openings", "file="+cfg.Book, "format=epd", "order=random",
		"-games", "2",
		"-rounds", strconv.Itoa(cfg.MaxRounds),
		"-repeat",
	)
	args = append(args, tcArgs(cfg.TC)...)
	args = append(args,
		"-sprt",
		fmt.Sprintf("elo0=%.2f", cfg.Elo0),
		fmt.Sprintf("elo1=%.2f", cfg.Elo1),
		fmt.Sprintf("alpha=%.2f", cfg.Alpha),
		fmt.Sprintf("beta=%.2f", cfg.Beta),
		"model=normalized",
		"-resign", "movecount=3", "score=500",
		"-draw", "movenumber=40", "movecount=8", "score=10",
		"-concurrency", strconv.Itoa(cfg.Concurrency),
		"-recover",
		"-config", "outname="+pgnPath+".config.json",
		"-pgnout", "file="+pgnPath, "append=false",
	)
	return args
}

func parseSPRTOutput(text string) SPRTResult {
	var res SPRTResult

	if matches := reElo.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		last := matches[len(matches)-1]
		if v, err := strconv.ParseFloat(last[1], 64); err == nil {
			res.EloDelta = v
		}
		if v, err := strconv.ParseFloat(last[2], 64); err == nil {
			res.EloError = v
		}
	}

	if matches := reLLR.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		last := matches[len(matches)-1]
		if v, err := strconv.ParseFloat(last[1], 64); err == nil {
			res.LLR = v
		}
		if v, err := strconv.ParseFloat(last[2], 64); err == nil {
			res.LLRLower = v
		}
		if v, err := strconv.ParseFloat(last[3], 64); err == nil {
			res.LLRUpper = v
		}
	}

	if matches := reGames.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		last := matches[len(matches)-1]
		if v, err := strconv.Atoi(last[1]); err == nil {
			res.Games = v
		}
	}

	res.H1Accepted = strings.Contains(text, "H1 was accepted")
	res.H0Accepted = strings.Contains(text, "H0 was accepted")

	if res.H1Accepted {
		res.Verdict = VerdictPromoted
	} else {
		res.Verdict = VerdictRejected
	}
	return res
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func moveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

func applySPRTVerdict(cfg SPRTConfig, res *SPRTResult) error {
	netsDir := cfg.NetsDir
	if netsDir == "" {
		netsDir = "nets"
	}
	archiveDir := filepath.Join(netsDir, "archive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return err
	}

	championPath := cfg.Champion
	if championPath == "" {
		championPath = filepath.Join(netsDir, "champion.nnue")
	}

	promote := res.ExitCode == 0 && res.H1Accepted
	if promote {
		archivePath := filepath.Join(archiveDir, fmt.Sprintf("gen_%04d_promoted.nnue", cfg.Gen))
		if err := copyFile(cfg.Candidate, archivePath); err != nil {
			return fmt.Errorf("archive promoted candidate: %w", err)
		}

		tmpPath := filepath.Join(filepath.Dir(championPath), "candidate.tmp")
		if err := copyFile(cfg.Candidate, tmpPath); err != nil {
			return fmt.Errorf("stage atomic champion copy: %w", err)
		}
		if err := os.Rename(tmpPath, championPath); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("atomic champion rename: %w", err)
		}

		absCand, err1 := filepath.Abs(cfg.Candidate)
		absChamp, err2 := filepath.Abs(championPath)
		if err1 != nil || err2 != nil || absCand != absChamp {
			if err := os.Remove(cfg.Candidate); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove promoted candidate: %w", err)
			}
		}

		res.Verdict = VerdictPromoted
		res.ArchivePath = archivePath
		return nil
	}

	archivePath := filepath.Join(archiveDir, fmt.Sprintf("gen_%04d_rejected.nnue", cfg.Gen))
	if err := moveFile(cfg.Candidate, archivePath); err != nil {
		return fmt.Errorf("archive rejected candidate: %w", err)
	}
	res.Verdict = VerdictRejected
	res.ArchivePath = archivePath
	return nil
}

func runCommandWithLog(bin string, args []string, logPath string, out io.Writer) (string, int, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return "", -1, err
	}
	logFile, err := os.Create(logPath)
	if err != nil {
		return "", -1, err
	}
	defer logFile.Close()

	cmd := exec.Command(bin, args...)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", -1, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return "", -1, err
	}

	if err := cmd.Start(); err != nil {
		return "", -1, err
	}

	var (
		mu  sync.Mutex
		buf strings.Builder
		wg  sync.WaitGroup
	)
	stream := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			mu.Lock()
			buf.WriteString(line)
			buf.WriteByte('\n')
			_, _ = fmt.Fprintln(logFile, line)
			if out != nil {
				_, _ = fmt.Fprintln(out, line)
			}
			mu.Unlock()
		}
	}

	wg.Add(2)
	go stream(stdoutPipe)
	go stream(stderrPipe)
	wg.Wait()

	waitErr := cmd.Wait()
	exitCode := 0
	if waitErr != nil {
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return buf.String(), -1, waitErr
		}
	}
	return buf.String(), exitCode, nil
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// runSPRT executes fastchess SPRT gating and applies atomic promote/reject archiving.
func runSPRT(cfg SPRTConfig) (SPRTResult, error) {
	if cfg.Candidate == "" {
		return SPRTResult{}, fmt.Errorf("sprt: --candidate path is required")
	}
	if !fileExists(cfg.Candidate) {
		return SPRTResult{}, fmt.Errorf("sprt: candidate file not found: %s", cfg.Candidate)
	}
	if cfg.NetsDir == "" {
		cfg.NetsDir = "nets"
	}
	if cfg.LogsDir == "" {
		cfg.LogsDir = "logs"
	}
	if cfg.Alpha <= 0 {
		cfg.Alpha = 0.05
	}
	if cfg.Beta <= 0 {
		cfg.Beta = 0.05
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.MaxRounds <= 0 {
		cfg.MaxRounds = 5000
	}

	fastchessBin, err := resolveBinary(cfg.Fastchess, "./bin/fastchess")
	if err != nil {
		return SPRTResult{}, err
	}
	engineBin, err := resolveBinary(cfg.Engine, "./bin/scylla")
	if err != nil {
		return SPRTResult{}, err
	}
	cfg.Engine = engineBin

	if !fileExists(cfg.Book) {
		return SPRTResult{}, fmt.Errorf("sprt: opening book not found: %s", cfg.Book)
	}

	pgnDir := filepath.Join(cfg.LogsDir, "pgn")
	if err := os.MkdirAll(pgnDir, 0o755); err != nil {
		return SPRTResult{}, err
	}
	pgnPath := filepath.Join(pgnDir, fmt.Sprintf("sprt_gen_%04d.pgn", cfg.Gen))
	logPath := filepath.Join(cfg.LogsDir, fmt.Sprintf("sprt_gen_%04d.log", cfg.Gen))

	championExists := fileExists(cfg.Champion)
	args := buildSPRTArgs(cfg, championExists, pgnPath)

	output, exitCode, err := runCommandWithLog(fastchessBin, args, logPath, os.Stdout)
	if err != nil {
		return SPRTResult{}, fmt.Errorf("sprt: failed running fastchess: %w", err)
	}

	res := parseSPRTOutput(output)
	res.ExitCode = exitCode
	res.LogPath = logPath
	res.PGNPath = pgnPath

	if err := applySPRTVerdict(cfg, &res); err != nil {
		return res, err
	}
	return res, nil
}

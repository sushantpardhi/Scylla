package uci

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sushantpardhi/scylla/internal/book"
)

func (u *UCIEngine) handleSetOption(tokens []string) {
	// Expected format: setoption name <name> [value <val>]
	nameIdx := -1
	valueIdx := -1
	for i := 1; i < len(tokens); i++ {
		low := strings.ToLower(tokens[i])
		if low == "name" && nameIdx == -1 {
			nameIdx = i
		} else if low == "value" && nameIdx != -1 && valueIdx == -1 {
			valueIdx = i
			break
		}
	}
	if nameIdx == -1 || nameIdx+1 >= len(tokens) {
		return
	}

	nameEnd := len(tokens)
	if valueIdx != -1 {
		nameEnd = valueIdx
	}
	name := strings.ToLower(strings.TrimSpace(strings.Join(tokens[nameIdx+1:nameEnd], " ")))

	value := ""
	if valueIdx != -1 && valueIdx+1 < len(tokens) {
		value = strings.TrimSpace(strings.Join(tokens[valueIdx+1:], " "))
	}

	switch name {
	case "hash":
		mb, err := strconv.Atoi(value)
		if err != nil {
			u.writeLine(fmt.Sprintf("info string invalid Hash value: %s", value))
			return
		}
		if mb < 1 {
			mb = 1
		} else if mb > 16384 {
			mb = 16384
		}
		u.Engine.SetHash(mb)

	case "threads":
		threads, err := strconv.Atoi(value)
		if err != nil {
			u.writeLine(fmt.Sprintf("info string invalid Threads value: %s", value))
			return
		}
		if threads < 1 {
			threads = 1
		} else if threads > 256 {
			threads = 256
		}
		u.Engine.SetThreads(threads)

	case "move overhead":
		overhead, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			u.writeLine(fmt.Sprintf("info string invalid Move Overhead value: %s", value))
			return
		}
		if overhead < 0 {
			overhead = 0
		} else if overhead > 5000 {
			overhead = 5000
		}
		u.MoveOverheadMs = overhead

	case "multipv":
		mpv, err := strconv.Atoi(value)
		if err != nil {
			u.writeLine(fmt.Sprintf("info string invalid MultiPV value: %s", value))
			return
		}
		if mpv < 1 {
			mpv = 1
		} else if mpv > 256 {
			mpv = 256
		}
		u.MultiPV = mpv

	case "uci_showwdl":
		lowVal := strings.ToLower(value)
		switch lowVal {
		case "true", "1":
			u.ShowWDL = true
		case "false", "0":
			u.ShowWDL = false
		default:
			u.writeLine(fmt.Sprintf("info string invalid UCI_ShowWDL value: %s", value))
			return
		}

	case "usennue":
		lowVal := strings.ToLower(value)
		var enabled bool
		switch lowVal {
		case "true", "1":
			enabled = true
		case "false", "0":
			enabled = false
		default:
			u.writeLine(fmt.Sprintf("info string invalid UseNNUE value: %s", value))
			return
		}
		u.Engine.SetUseNNUE(enabled)
		u.Pos.AttachNNUE(u.Engine.Net, u.Engine.UseNNUE)

	case "evalfile":
		if value == "" || value == "<empty>" {
			return
		}
		if err := u.Engine.LoadEvalFile(value); err != nil {
			u.writeLine(fmt.Sprintf("info string failed to load EvalFile %s: %v", value, err))
			return
		}
		u.Pos.AttachNNUE(u.Engine.Net, u.Engine.UseNNUE)

	case "ownbook":
		lowVal := strings.ToLower(value)
		switch lowVal {
		case "true", "1":
			u.OwnBook = true
		case "false", "0":
			u.OwnBook = false
		default:
			u.writeLine(fmt.Sprintf("info string invalid OwnBook value: %s", value))
			return
		}

	case "bookbestmove":
		lowVal := strings.ToLower(value)
		switch lowVal {
		case "true", "1":
			u.BookBestMove = true
		case "false", "0":
			u.BookBestMove = false
		default:
			u.writeLine(fmt.Sprintf("info string invalid BookBestMove value: %s", value))
			return
		}

	case "bookfile":
		if value == "" || value == "<empty>" {
			if u.Book != nil {
				u.Book.Close()
				u.Book = nil
			}
			u.BookFile = ""
			u.writeLine("info string book unloaded")
			return
		}
		b, err := book.LoadFile(value)
		if err != nil {
			u.writeLine(fmt.Sprintf("info string failed to load BookFile %s: %v", value, err))
			return
		}
		if u.Book != nil {
			u.Book.Close()
		}
		u.Book = b
		u.BookFile = value
		u.writeLine(fmt.Sprintf("info string loaded BookFile %s (%d entries)", value, b.Len()))

	default:
		if v, err := strconv.Atoi(value); err == nil && u.Engine.SetParam(name, v) {
			return
		}
	}
}

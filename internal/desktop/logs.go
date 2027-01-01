package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"akproxy/internal/termsafe"
)

const (
	// DefaultLogTailLines is the default number of lines returned by log tail queries.
	DefaultLogTailLines = 100

	// MaxLogTailLines caps a single tail read to prevent excessive memory allocation.
	MaxLogTailLines = 10000

	// MaxLogTailBytes bounds the trailing byte window scanned from EOF when tailing logs.
	MaxLogTailBytes = 4 << 20

	maxAppendLogBytes = 10 << 20
)

var appendLogMu sync.Mutex

// LogPath returns the canonical runtime log file path (<root>/<AppName>.log).
func LogPath(paths Paths) string {
	if strings.TrimSpace(paths.Root) == "" {
		return ""
	}
	return filepath.Join(paths.Root, AppName()+".log")
}

// ReadLogTail reads up to the last lines entries from path without mutating disk,
// returning an empty slice (nil error) when the log file does not exist yet.
// Every returned line is sanitized with termsafe.Line to strip control/escape sequences.
func ReadLogTail(path string, lines int) ([]string, error) {
	if strings.TrimSpace(path) == "" || lines <= 0 {
		return []string{}, nil
	}
	if lines > MaxLogTailLines {
		lines = MaxLogTailLines
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, WrapAppError(ErrCodeConfigRead, "读取日志文件失败", "", map[string]string{"resource": "log"}, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "读取日志文件失败", "", map[string]string{"resource": "log"}, err)
	}
	if info.IsDir() {
		return nil, NewAppError(ErrCodeConfigRead, "日志路径是目录而非文件", "", map[string]string{"resource": "log"})
	}
	size := info.Size()
	if size <= 0 {
		return []string{}, nil
	}

	window, truncated, err := readTailBytes(f, size, lines, MaxLogTailBytes)
	if err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "读取日志文件失败", "", map[string]string{"resource": "log"}, err)
	}
	// Drop the leading fragment only when the window starts inside a line.
	if truncated {
		if idx := bytes.IndexByte(window, '\n'); idx >= 0 {
			window = window[idx+1:]
		}
	}

	if len(window) == 0 {
		return []string{}, nil
	}

	// A lone newline represents one empty line.
	window = bytes.TrimSuffix(window, []byte("\n"))
	rawLines := bytes.Split(window, []byte("\n"))
	if len(rawLines) > lines {
		rawLines = rawLines[len(rawLines)-lines:]
	}
	out := make([]string, len(rawLines))
	for i, raw := range rawLines {
		raw = bytes.TrimSuffix(raw, []byte("\r"))
		out[i] = termsafe.Line(string(raw))
	}
	return out, nil
}

func readTailBytes(r io.ReaderAt, size int64, lines int, maxBytes int64) ([]byte, bool, error) {
	const chunkSize int64 = 32 * 1024
	limit := size
	if maxBytes > 0 && limit > maxBytes {
		limit = maxBytes
	}
	minOffset := size - limit

	var chunks [][]byte
	offset := size
	newlines := 0
	// Need lines+1 newlines to be sure we captured lines full lines even when EOF ends with '\n'.
	targetNewlines := lines + 1

	for offset > minOffset {
		readSize := chunkSize
		if offset-readSize < minOffset {
			readSize = offset - minOffset
		}
		offset -= readSize
		buf := make([]byte, readSize)
		n, err := r.ReadAt(buf, offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
		buf = buf[:n]
		chunks = append(chunks, buf)
		newlines += bytes.Count(buf, []byte{'\n'})
		if newlines >= targetNewlines {
			break
		}
	}

	total := 0
	for _, c := range chunks {
		total += len(c)
	}
	out := make([]byte, 0, total)
	for i := len(chunks) - 1; i >= 0; i-- {
		out = append(out, chunks[i]...)
	}
	// Only the byte limit can leave the first requested line incomplete.
	if offset > 0 && newlines < targetNewlines {
		var previous [1]byte
		if _, err := r.ReadAt(previous[:], offset-1); err != nil {
			return nil, false, err
		}
		return out, previous[0] != '\n', nil
	}
	return out, false, nil
}

// AppendLog writes a sanitized, UTC-timestamped line to <root>/<AppName>.log,
// rotating to <AppName>.log.1 once the file reaches the size cap.
func AppendLog(paths Paths, line string) error {
	logPath := LogPath(paths)
	if logPath == "" {
		return nil
	}
	clean := termsafe.Line(line)
	if clean == "" {
		return nil
	}
	appendLogMu.Lock()
	defer appendLogMu.Unlock()

	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "创建日志目录失败", "", map[string]string{"resource": "log"}, err)
	}
	info, err := os.Stat(logPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return WrapAppError(ErrCodeConfigWrite, "检查日志文件失败", "", map[string]string{"resource": "log"}, err)
	}
	if err == nil && !info.IsDir() && info.Size() >= maxAppendLogBytes {
		if err := os.Rename(logPath, logPath+".1"); err != nil {
			return WrapAppError(ErrCodeConfigWrite, "轮转日志文件失败", "", map[string]string{"resource": "log"}, err)
		}
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return WrapAppError(ErrCodeConfigWrite, "写入日志文件失败", "", map[string]string{"resource": "log"}, err)
	}
	_, writeErr := fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), clean)
	closeErr := f.Close()
	if writeErr != nil {
		return WrapAppError(ErrCodeConfigWrite, "写入日志文件失败", "", map[string]string{"resource": "log"}, writeErr)
	}
	if closeErr != nil {
		return WrapAppError(ErrCodeConfigWrite, "写入日志文件失败", "", map[string]string{"resource": "log"}, closeErr)
	}
	return nil
}

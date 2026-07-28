package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
)

// Level represents a logging severity level.
type Level int

const (
	Debug Level = 0
	Info  Level = 1
	Warn  Level = 2
	Error Level = 3
	Off   Level = 4
)

var (
	globalLevel  Level = Info
	globalMu     sync.Mutex
	stdLogger    *log.Logger
	errLogger    *log.Logger
)

func init() {
	stdLogger = log.New(os.Stdout, "", log.LstdFlags)
	errLogger = log.New(os.Stderr, "", log.LstdFlags)
}

// SetLevel changes the global minimum logging level.
func SetLevel(l Level) {
	globalMu.Lock()
	globalLevel = l
	globalMu.Unlock()
}

// SetOutput changes the destination for standard-level logs (Info/Debug).
// Error/Warn always go to stderr.
func SetOutput(w io.Writer) {
	stdLogger = log.New(w, "", log.LstdFlags)
}

// ParseLevel converts a string like "debug", "info", "warn", "error", "off"
// into a Level. Unknown strings default to Info.
func ParseLevel(s string) Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return Debug
	case "info":
		return Info
	case "warn", "warning":
		return Warn
	case "error":
		return Error
	case "off", "none", "silent":
		return Off
	default:
		return Info
	}
}

func shouldLog(l Level) bool {
	globalMu.Lock()
	defer globalMu.Unlock()
	return l >= globalLevel
}

// Debugf logs a debug message. Suppressed unless LOG_LEVEL=debug.
func Debugf(format string, args ...any) {
	if !shouldLog(Debug) {
		return
	}
	stdLogger.Printf(format, args...)
}

// Infof logs an informational message.
func Infof(format string, args ...any) {
	if !shouldLog(Info) {
		return
	}
	stdLogger.Printf(format, args...)
}

// Warnf logs a warning to stderr.
func Warnf(format string, args ...any) {
	if !shouldLog(Warn) {
		return
	}
	errLogger.Printf("[WARN] "+format, args...)
}

// Errorf logs an error to stderr.
func Errorf(format string, args ...any) {
	if !shouldLog(Error) {
		return
	}
	errLogger.Printf("[ERROR] "+format, args...)
}

// Fatalf logs to stderr then exits (always fires, regardless of level).
func Fatalf(format string, args ...any) {
	errLogger.Fatalf(format, args...)
}

// Printf is a compatibility shim for log.Printf; it logs at Info level.
func Printf(format string, args ...any) {
	Infof(format, args...)
}

// Fprintf writes to w at Info level (used by gin recovery middleware).
func Fprintf(w io.Writer, format string, args ...any) {
	if !shouldLog(Info) {
		return
	}
	fmt.Fprintf(w, format, args...)
}

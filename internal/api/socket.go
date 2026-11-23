package api

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

// ErrAlreadyRunning means another daemon is answering on the socket.
var ErrAlreadyRunning = errors.New("a herd daemon is already running")

// Listen opens the API socket at path, readable only by this user. A
// socket left behind by a daemon that died is removed; one that still
// answers means a daemon is running.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		if conn, err := net.Dial("unix", path); err == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("%w (socket %s)", ErrAlreadyRunning, path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale socket: %w", err)
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

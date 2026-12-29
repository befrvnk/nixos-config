//go:build !linux

package noctaliacheck

import (
	"errors"
	"syscall"
	"time"
)

type ptySession struct{}

func startPTY(name string, args, env []string, dir string, rows, cols uint16, cttyFd int, stdinData string, captureStdout bool) (*ptySession, error) {
	return nil, errors.New("PTY checks require Linux")
}

func (s *ptySession) waitFor(marker []byte, timeout time.Duration) error {
	return errors.New("PTY checks require Linux")
}

func (s *ptySession) clearCaptured()          {}
func (s *ptySession) tail(n int) string       { return "" }
func (s *ptySession) write(data []byte) error { return errors.New("PTY checks require Linux") }
func (s *ptySession) signal(sig syscall.Signal) error {
	return errors.New("PTY checks require Linux")
}
func (s *ptySession) wait(timeout time.Duration) (int, error) {
	return -1, errors.New("PTY checks require Linux")
}
func (s *ptySession) stdoutBytes() []byte { return nil }
func (s *ptySession) close()              {}

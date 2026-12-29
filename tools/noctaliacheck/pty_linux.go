//go:build linux

package noctaliacheck

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	ioctlTIOCGPTN   = 0x80045430
	ioctlTIOCSPTLCK = 0x40045431
	ioctlTIOCSWINSZ = 0x5414
)

type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

func openPTY(rows, cols uint16) (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), ioctlTIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		master.Close()
		return nil, nil, fmt.Errorf("TIOCSPTLCK: %w", errno)
	}
	var ptyNum uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), ioctlTIOCGPTN, uintptr(unsafe.Pointer(&ptyNum))); errno != 0 {
		master.Close()
		return nil, nil, fmt.Errorf("TIOCGPTN: %w", errno)
	}
	slavePath := "/dev/pts/" + strconv.FormatUint(uint64(ptyNum), 10)
	slave, err = os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	ws := winsize{Row: rows, Col: cols}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, slave.Fd(), ioctlTIOCSWINSZ, uintptr(unsafe.Pointer(&ws))); errno != 0 {
		slave.Close()
		master.Close()
		return nil, nil, fmt.Errorf("TIOCSWINSZ: %w", errno)
	}
	return master, slave, nil
}

type ptySession struct {
	cmd      *exec.Cmd
	master   *os.File
	mu       sync.Mutex
	captured bytes.Buffer
	notify   chan struct{}
	readDone chan struct{}
	waitDone chan error
	exited   bool
	waitErr  error

	stdoutBuf  bytes.Buffer
	stdoutDone chan struct{}
}

func startPTY(name string, args, env []string, dir string, rows, cols uint16, cttyFd int, stdinData string, captureStdout bool) (*ptySession, error) {
	master, slave, err := openPTY(rows, cols)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(name, args...)
	cmd.Env = env
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    cttyFd,
	}

	var stdinPipe io.WriteCloser
	var stdoutPipe io.ReadCloser
	if captureStdout {
		stdinPipe, err = cmd.StdinPipe()
		if err != nil {
			slave.Close()
			master.Close()
			return nil, err
		}
		stdoutPipe, err = cmd.StdoutPipe()
		if err != nil {
			stdinPipe.Close()
			slave.Close()
			master.Close()
			return nil, err
		}
		cmd.Stderr = slave
	} else {
		cmd.Stdin = slave
		cmd.Stdout = slave
		cmd.Stderr = slave
	}

	if err := cmd.Start(); err != nil {
		if stdinPipe != nil {
			stdinPipe.Close()
		}
		slave.Close()
		master.Close()
		return nil, err
	}
	slave.Close()

	s := &ptySession{
		cmd:      cmd,
		master:   master,
		notify:   make(chan struct{}, 1),
		readDone: make(chan struct{}),
		waitDone: make(chan error, 1),
	}

	if stdinPipe != nil {
		go func() {
			_, _ = io.WriteString(stdinPipe, stdinData)
			_ = stdinPipe.Close()
		}()
	}
	if stdoutPipe != nil {
		s.stdoutDone = make(chan struct{})
		go func() {
			defer close(s.stdoutDone)
			_, _ = io.Copy(&s.stdoutBuf, stdoutPipe)
		}()
	}

	go func() {
		defer close(s.readDone)
		buf := make([]byte, 65536)
		for {
			n, rerr := master.Read(buf)
			if n > 0 {
				s.mu.Lock()
				s.captured.Write(buf[:n])
				s.mu.Unlock()
				select {
				case s.notify <- struct{}{}:
				default:
				}
			}
			if rerr != nil {
				if errors.Is(rerr, syscall.EIO) || errors.Is(rerr, io.EOF) || errors.Is(rerr, os.ErrClosed) {
					return
				}
				return
			}
		}
	}()

	go func() {
		s.waitDone <- cmd.Wait()
	}()

	return s, nil
}

func (s *ptySession) waitFor(marker []byte, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	readClosed := false
	for {
		s.mu.Lock()
		found := bytes.Contains(s.captured.Bytes(), marker)
		s.mu.Unlock()
		if found {
			return nil
		}
		if readClosed {
			return fmt.Errorf("marker %q not found (tail: %q)", string(marker), s.tail(2500))
		}
		select {
		case <-s.notify:
		case <-s.readDone:
			readClosed = true
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for %q (tail: %q)", string(marker), s.tail(2500))
		}
	}
}

func (s *ptySession) clearCaptured() {
	s.mu.Lock()
	s.captured.Reset()
	s.mu.Unlock()
}

func (s *ptySession) tail(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.captured.Bytes()
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}

func (s *ptySession) write(data []byte) error {
	_, err := s.master.Write(data)
	return err
}

func (s *ptySession) signal(sig syscall.Signal) error {
	return syscall.Kill(s.cmd.Process.Pid, sig)
}

func (s *ptySession) wait(timeout time.Duration) (int, error) {
	if !s.exited {
		select {
		case err := <-s.waitDone:
			s.exited = true
			s.waitErr = err
		case <-time.After(timeout):
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
			s.waitErr = <-s.waitDone
			s.exited = true
			return -1, fmt.Errorf("process timed out after %s (tail: %q)", timeout, s.tail(2500))
		}
	}
	if s.stdoutDone != nil {
		<-s.stdoutDone
	}
	if s.waitErr != nil {
		if ee, ok := s.waitErr.(*exec.ExitError); ok {
			return ee.ExitCode(), nil
		}
		return -1, s.waitErr
	}
	return 0, nil
}

func (s *ptySession) stdoutBytes() []byte {
	if s.stdoutDone != nil {
		<-s.stdoutDone
	}
	return s.stdoutBuf.Bytes()
}

func (s *ptySession) close() {
	if !s.exited {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGTERM)
		select {
		case err := <-s.waitDone:
			s.exited = true
			s.waitErr = err
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
			s.waitErr = <-s.waitDone
			s.exited = true
		}
	}
	_ = s.master.Close()
	<-s.readDone
	if s.stdoutDone != nil {
		<-s.stdoutDone
	}
}

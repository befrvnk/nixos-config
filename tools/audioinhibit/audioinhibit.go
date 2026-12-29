// Package audioinhibit prevents idle/suspend while audio is actually playing.
// It watches PipeWire node/link events via pw-mon (zero polling at idle),
// checks [active]/[paused] stream state via wpctl, and holds a systemd-inhibit
// lock while playback is active.
package audioinhibit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	commandTimeout  = 5 * time.Second
	maxScanLineSize = 1024 * 1024
)

// Inhibitor represents an idle/sleep inhibitor lock lifecycle.
type Inhibitor interface {
	Acquire(ctx context.Context) error
	Release()
}

// Package-level seams overridden in unit tests.
var (
	startPWMon = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(
			ctx,
			"stdbuf", "-oL",
			"pw-mon", "--no-colors", "--hide-props", "--hide-params", "--print-separator",
		)
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return os.ErrProcessDone
			}
			return cmd.Process.Signal(syscall.SIGTERM)
		}
		cmd.WaitDelay = 2 * time.Second
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := cmd.Start(); err != nil {
			_ = stdout.Close()
			return nil, nil, err
		}
		return stdout, cmd.Wait, nil
	}

	wpctlStatus = func(ctx context.Context) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(cmdCtx, "wpctl", "status").Output()
		if err != nil {
			return "", err
		}
		return string(out), nil
	}

	newInhibitor = func() Inhibitor {
		return &processInhibitor{}
	}
)

type processInhibitor struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *processInhibitor) Acquire(_ context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.done != nil {
		select {
		case <-p.done:
			p.cmd = nil
			p.done = nil
		default:
			return nil
		}
	}

	cmd := exec.Command(
		"systemd-inhibit",
		"--what=idle:sleep",
		"--who=Audio Playback",
		"--why=Audio is playing",
		"--mode=block",
		"sleep", "infinity",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	p.cmd = cmd
	p.done = done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return nil
}

func (p *processInhibitor) Release() {
	p.mu.Lock()
	cmd := p.cmd
	done := p.done
	p.cmd = nil
	p.done = nil
	p.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-done
	}
}

// IsAudioPlaying matches the shell watcher rule: any [paused] stream means
// media is paused; otherwise any [active] channel means audio is playing.
func IsAudioPlaying(status string) bool {
	if strings.Contains(status, "[paused]") {
		return false
	}
	return strings.Contains(status, "[active]")
}

// StanzaParser tracks PipeWire Node and Link objects from `pw-mon` output and
// reports when a stanza transition warrants re-checking `wpctl status`.
type StanzaParser struct {
	trackedIDs map[string]struct{}
	event      string
	objID      string
	objType    string
}

// NewStanzaParser creates an initialized StanzaParser.
func NewStanzaParser() *StanzaParser {
	return &StanzaParser{
		trackedIDs: make(map[string]struct{}),
	}
}

// FeedLine processes one line from pw-mon and returns true if a completed
// stanza touched a tracked Node or Link.
func (p *StanzaParser) FeedLine(line string) bool {
	switch {
	case line == "":
		return p.flush()
	case line == "added:" || line == "changed:" || line == "removed:":
		dirty := p.flush()
		p.event = strings.TrimSuffix(line, ":")
		return dirty
	}
	if _, after, ok := strings.Cut(line, "\tid: "); ok {
		id, _, _ := strings.Cut(after, " ")
		p.objID = id
	} else if _, after, ok := strings.Cut(line, "\ttype: "); ok {
		p.objType = after
	}
	return false
}

func (p *StanzaParser) flush() bool {
	dirty := false
	switch p.event {
	case "added", "changed":
		if strings.HasPrefix(p.objType, "PipeWire:Interface:Node") ||
			strings.HasPrefix(p.objType, "PipeWire:Interface:Link") {
			if p.objID != "" {
				p.trackedIDs[p.objID] = struct{}{}
			}
			dirty = true
		} else if p.event == "changed" && p.objID != "" {
			if _, ok := p.trackedIDs[p.objID]; ok {
				dirty = true
			}
		}
	case "removed":
		if p.objID != "" {
			if _, ok := p.trackedIDs[p.objID]; ok {
				delete(p.trackedIDs, p.objID)
				dirty = true
			}
		}
	}
	p.event = ""
	p.objID = ""
	p.objType = ""
	return dirty
}

func syncInhibitor(ctx context.Context, inhibitor Inhibitor) {
	status, err := wpctlStatus(ctx)
	if err != nil {
		inhibitor.Release()
		return
	}
	if IsAudioPlaying(status) {
		_ = inhibitor.Acquire(ctx)
	} else {
		inhibitor.Release()
	}
}

// Run watches pw-mon events, manages the idle/sleep inhibitor, and releases it
// cleanly on context cancellation or stream EOF.
func Run(ctx context.Context) error {
	inhibitor := newInhibitor()
	defer inhibitor.Release()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Sync once on startup in case audio is already active.
	syncInhibitor(runCtx, inhibitor)

	reader, wait, err := startPWMon(runCtx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	lines := make(chan string, 256)
	readErrCh := make(chan error, 1)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64*1024), maxScanLineSize)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-runCtx.Done():
				_ = reader.Close()
				_ = wait()
				readErrCh <- nil
				return
			}
		}
		scanErr := scanner.Err()
		_ = reader.Close()
		waitErr := wait()
		if scanErr != nil {
			readErrCh <- scanErr
		} else {
			readErrCh <- waitErr
		}
	}()

	parser := NewStanzaParser()
	pendingDirty := false

	for {
		select {
		case <-runCtx.Done():
			cancel()
			_ = reader.Close()
			for range lines {
			}
			<-readErrCh
			return nil
		case line, ok := <-lines:
			if !ok {
				err := <-readErrCh
				if ctx.Err() != nil {
					return nil
				}
				if err != nil {
					return fmt.Errorf("pw-mon stream closed: %w", err)
				}
				return errors.New("pw-mon stream closed")
			}
			if parser.FeedLine(line) {
				pendingDirty = true
			}
			if line == "" && pendingDirty && len(lines) == 0 {
				pendingDirty = false
				syncInhibitor(runCtx, inhibitor)
			}
		}
	}
}

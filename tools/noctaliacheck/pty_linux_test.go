//go:build linux

package noctaliacheck

import (
	"os"
	"testing"
	"time"
)

func TestPTYSessionBasic(t *testing.T) {
	s, err := startPTY("sh", []string{"-c", "printf 'hello-pty\\n'; read x; printf 'got:%s\\n' \"$x\""}, os.Environ(), "", 24, 80, 0, "", false)
	if err != nil {
		t.Fatalf("startPTY: %v", err)
	}
	defer s.close()

	if err := s.waitFor([]byte("hello-pty"), 5*time.Second); err != nil {
		t.Fatalf("waitFor hello: %v", err)
	}
	if err := s.write([]byte("world\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := s.waitFor([]byte("got:world"), 5*time.Second); err != nil {
		t.Fatalf("waitFor got:world: %v", err)
	}
	code, err := s.wait(5 * time.Second)
	if err != nil || code != 0 {
		t.Fatalf("wait: code=%d err=%v", code, err)
	}
}

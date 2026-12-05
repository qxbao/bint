//go:build !windows

package dynrec

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// TestLowerPriority: tiến trình nền được hạ nice sau Start.
func TestLowerPriority(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("không có ps")
	}
	cmd := exec.Command("sleep", "30")
	detachCmd(cmd)
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	lowerPriority(cmd)
	out, err := exec.Command("ps", "-o", "ni=", "-p", strconv.Itoa(cmd.Process.Pid)).Output()
	if err != nil {
		t.Skip(err)
	}
	if got := strings.TrimSpace(string(out)); got != strconv.Itoa(backgroundNice) {
		t.Errorf("nice = %q, muốn %d", got, backgroundNice)
	}
}

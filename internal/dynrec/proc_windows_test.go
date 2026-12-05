//go:build windows

package dynrec

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// TestDetachCmdLowersPriority: lượt nền chạy ở lớp ưu tiên thấp hơn bình thường (con go test, git kế thừa), và vẫn tách nhóm, không cửa sổ.
func TestDetachCmdLowersPriority(t *testing.T) {
	cmd := exec.Command("bint")
	detachCmd(cmd)
	f := cmd.SysProcAttr.CreationFlags
	for _, want := range []uint32{windows.BELOW_NORMAL_PRIORITY_CLASS, windows.CREATE_NEW_PROCESS_GROUP, windows.CREATE_NO_WINDOW} {
		if f&want != want {
			t.Errorf("CreationFlags = %#x thiếu %#x", f, want)
		}
	}
	if f&windows.DETACHED_PROCESS != 0 {
		t.Errorf("không được dùng DETACHED_PROCESS: %#x", f)
	}
}

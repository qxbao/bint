package state

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Bố cục thư mục trạng thái mà Bint tự tạo, dùng để `bint gc` nhận ra mục lạ (thư mục build, cache, tệp thực thi
// do agent để lại khi dùng thư mục trạng thái làm chỗ tạm). Thêm tệp/thư mục mới ngay dưới <Root>, <Root>/runtime
// hoặc <base> thì phải thêm tên vào đây, nếu không gc báo nó là mục lạ (và xoá khi người dùng chạy gc --foreign).

// rootEntries là tên Bint ghi ngay dưới <Root>.
var rootEntries = map[string]bool{
	"state.sqlite": true, "state.sqlite-wal": true, "state.sqlite-shm": true, "state.sqlite-journal": true,
	"spool": true, "runtime": true, worktreesName: true, "eval-work": true, "eval": true, "generated": true,
	"backups": true, "managed.json": true, "repo.json": true, "git-mode": true, "bgraph": true, "mcp": true,
	"tmp": true, "hook-errors.log": true,
}

// runtimeEntries là tên Bint ghi ngay dưới <Root>/runtime (ngoài shellsnap-*.json).
var runtimeEntries = map[string]bool{
	"tasks": true, "context": true, "evolve": true, "revalidate": true, "locks": true, "subagents": true,
	"skill-tests": true, "session-steps": true, "mcp-runs": true, "harness": true, "hook-trace": true,
	"writes.jsonl": true, "writes.jsonl.lock": true,
}

// repoIDPattern khớp tên thư mục trạng thái của một repository (RepoID: <tên>-<12 hex>).
var repoIDPattern = regexp.MustCompile(`-[0-9a-f]{12}$`)

// KnownRootEntry cho biết name (mục ngay dưới <Root>) có phải do Bint tạo.
func KnownRootEntry(name string) bool { return rootEntries[name] }

// KnownRuntimeEntry cho biết name (mục ngay dưới <Root>/runtime) có phải do Bint tạo.
func KnownRuntimeEntry(name string) bool {
	return runtimeEntries[name] || (strings.HasPrefix(name, "shellsnap-") && strings.HasSuffix(name, ".json"))
}

// KnownBaseEntry cho biết name (mục ngay dưới thư mục gốc chung base, xem BaseDir) có phải do Bint tạo: thư mục
// gateway cấp user, hoặc thư mục trạng thái của một repository (có repo.json, hay mang dạng tên RepoID — repository
// chưa init xong vẫn được coi là của Bint).
func KnownBaseEntry(base, name string) bool {
	if name == "gateway" || repoIDPattern.MatchString(name) {
		return true
	}
	_, err := os.Stat(filepath.Join(base, name, "repo.json"))
	return err == nil
}

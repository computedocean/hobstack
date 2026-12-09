//go:build !windows

package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A timeout kills the whole process group: a child started in the background dies too.
func TestExecTimeoutKillsBackgroundChild(t *testing.T) {
	e := modsEnv(t)
	e.hostMod(t, `["exec"]`, "", "")
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "sh", "args": []string{"-c", "sleep 30 & echo $!; wait"}, "timeout": 1})
	var out execOut
	json.Unmarshal(raw, &out)
	pid, err := strconv.Atoi(strings.TrimSpace(out.Stdout))
	if code != http.StatusOK || !out.TimedOut || err != nil {
		t.Fatalf("%d %s", code, raw)
	}
	// the killed child may stay a zombie for a moment until init reaps it
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d still alive", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

//go:build !darwin

package main

// Portable fallback (Linux, etc.) so the daemon at least builds and runs off
// macOS for development. It shells out to who(1) instead of reading utmp via cgo.
// The real target is darwin (see user_darwin.go).

import (
	"os"
	"os/exec"
	"strings"
)

func findUser(name, tty string) (string, byte) {
	out, err := exec.Command("who").Output()
	if err != nil {
		return "", failed
	}
	status := byte(notHere)
	var chosen string
	for _, ln := range strings.Split(string(out), "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 || !nameEqual(f[0], name) {
			continue
		}
		line := f[1]
		if tty != "" {
			if line == tty {
				return line, success
			}
			continue
		}
		fi, err := os.Stat("/dev/" + line)
		if err != nil {
			continue
		}
		if status == notHere {
			status = permissionDenied
		}
		if fi.Mode().Perm()&0o020 == 0 {
			continue
		}
		chosen = line
		status = success
	}
	return chosen, status
}

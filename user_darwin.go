//go:build darwin

package main

/*
#include <utmpx.h>

// On Darwin the utmpx struct field for the login name is "ut_name", with a
// "#define ut_user ut_name" alias applied before the struct is declared. Reaching
// the fields through tiny C accessors lets the C preprocessor resolve that alias
// and shields the Go side from the exact field names.
static char *utx_user(struct utmpx *u) { return u->ut_user; }
static char *utx_line(struct utmpx *u) { return u->ut_line; }
static short utx_type(struct utmpx *u) { return u->ut_type; }
*/
import "C"

import (
	"os"
	"syscall"
)

const utmpUserProcess = 7 // USER_PROCESS in <utmpx.h>

// findUser scans utmpx for a logged-in user, exactly like talkd's find_user:
//   - if a specific tty was requested, match it (no mesg check, per BSD);
//   - otherwise pick the most-recently-active tty that permits messages (mesg y,
//     i.e. group-writable), so the banner lands on the terminal in use.
//
// Returns the bare tty line (e.g. "ttys003") and an answer code.
func findUser(name, tty string) (string, byte) {
	C.setutxent()
	defer C.endutxent()

	status := byte(notHere)
	var chosen string
	var bestAtime int64 = -1

	for {
		up := C.getutxent()
		if up == nil {
			break
		}
		if int(C.utx_type(up)) != utmpUserProcess {
			continue
		}
		// utmpx login/line fields are NUL-terminated, so GoString is safe here
		// (the 12-byte, possibly-unterminated case only applies to wire fields).
		if !nameEqual(C.GoString(C.utx_user(up)), name) {
			continue
		}
		line := C.GoString(C.utx_line(up))
		if line == "" {
			continue
		}

		if tty != "" {
			if line == tty {
				return line, success
			}
			continue
		}

		dev := "/dev/" + line
		fi, err := os.Stat(dev)
		if err != nil {
			continue
		}
		if status == notHere {
			status = permissionDenied // user is on, but no writable tty found yet
		}
		if fi.Mode().Perm()&0o020 == 0 {
			continue // mesg n: not group-writable
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		atime := st.Atimespec.Sec*1_000_000_000 + st.Atimespec.Nsec
		if atime > bestAtime {
			bestAtime = atime
			chosen = line
			status = success
		}
	}
	return chosen, status
}

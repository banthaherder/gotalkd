package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

// doAnnounce handles ANNOUNCE: ring the callee's terminal. Mirrors talkd's
// do_announce — find the user, dedupe re-announces, and only write the banner on
// the first announce (or an explicit re-ring with a higher id).
func (s *server) doAnnounce(now time.Time, req *ctlMsg, from *net.UDPAddr, rp *ctlResponse) {
	tty, ans := findUser(req.rName, req.rTty)
	if ans != success {
		rp.answer = ans
		return
	}
	remote := remoteName(from)

	if e := s.tbl.findRequest(now, req); e == nil {
		rp.idNum = s.tbl.insert(now, req)
		rp.answer = s.announce(req, tty, remote)
	} else if req.idNum > e.idNum {
		// caller bumped the id: an explicit request to ring again
		e.idNum = req.idNum
		rp.idNum = req.idNum
		rp.answer = s.announce(req, tty, remote)
	} else {
		// duplicate re-announce (the client re-sends every RING_WAIT secs to keep
		// the invitation alive); already rang once, so stay quiet.
		rp.idNum = e.idNum
		rp.answer = success
	}
}

// announce writes the invitation banner to the callee's terminal device.
func (s *server) announce(req *ctlMsg, tty, remote string) byte {
	dev := "/dev/" + tty
	// O_NONBLOCK so we never hang opening a tty that has no reader / is in an odd
	// modem-control state.
	f, err := os.OpenFile(dev, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		log.Printf("announce: open %s: %v", dev, err)
		return permissionDenied
	}
	defer f.Close()
	printMesg(f, s.hostname, req, remote)
	log.Printf("announced %s@%s -> %s on %s", req.lName, remote, req.rName, dev)
	return success
}

// printMesg renders the terminal banner, byte-compatible with BSD talkd's
// print.c: a leading bell, five centered lines, CRLF endings (the tty may be in
// raw mode). The talk client never parses this — it's purely for the human.
func printMesg(w io.Writer, hostname string, req *ctlMsg, remote string) {
	now := time.Now()
	lines := []string{
		" ",
		fmt.Sprintf("Message from Talk_Daemon@%s at %d:%02d ...", hostname, now.Hour(), now.Minute()),
		fmt.Sprintf("talk: connection requested by %s@%s.", req.lName, remote),
		fmt.Sprintf("talk: respond with:  talk %s@%s", req.lName, remote),
		" ",
	}
	// sizes include a +1 for the trailing NUL, exactly as print.c computes them,
	// so the centering math matches the original to the column.
	sizes := make([]int, len(lines))
	max := 0
	for i, l := range lines {
		sizes[i] = len(l) + 1
		if sizes[i] > max {
			max = sizes[i]
		}
	}

	var b strings.Builder
	b.WriteByte('\a') // wake them up
	b.WriteString("\r\n")
	for i, l := range lines {
		for j := 0; j < (max-sizes[i])/2; j++ {
			b.WriteByte(' ')
		}
		b.WriteString(l)
		b.WriteString("\r\n")
	}
	io.WriteString(w, b.String())
}

// remoteName is the host string shown in the banner ("respond with: talk
// user@HERE"). It is the caller's source address, reverse-resolved to a name when
// possible (mDNS usually answers with the .local name on a LAN), else numeric.
func remoteName(from *net.UDPAddr) string {
	ip := from.IP
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if names, err := net.DefaultResolver.LookupAddr(ctx, ip.String()); err == nil && len(names) > 0 {
		return strings.TrimSuffix(names[0], ".")
	}
	return ip.String()
}

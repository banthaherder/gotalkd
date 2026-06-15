// talktest is a tiny, self-contained talk-protocol client for poking gotalkd
// without a second machine or the full curses talk(1) UI. It speaks the exact
// CTL_MSG/CTL_RESPONSE wire format from <protocols/talkd.h>.
//
// Examples (run gotalkd on a high port so no root is needed):
//
//	gotalkd -port 1518 &
//	talktest -p 1518 -r "$USER" announce      # ring your own terminal
//	talktest -p 1518 -l alice -r bob leave     # leave an invite
//	talktest -p 1518 -l bob -r alice look      # look it up
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"
)

const (
	talkVersion     = 1
	ctlMsgSize      = 84
	ctlResponseSize = 24
)

var msgType = map[string]byte{"leave": 0, "look": 1, "delete": 2, "announce": 3}

func putAddr(b []byte, ip string, port uint16) {
	b[0], b[1] = 0x00, 0x02 // htons(AF_INET), exactly as talk(1) sends it
	binary.BigEndian.PutUint16(b[2:4], port)
	copy(b[4:8], net.ParseIP(ip).To4())
}

func answerName(a byte) string {
	names := []string{"SUCCESS", "NOT_HERE", "FAILED", "MACHINE_UNKNOWN",
		"PERMISSION_DENIED", "UNKNOWN_REQUEST", "BADVERSION", "BADADDR", "BADCTLADDR"}
	if int(a) < len(names) {
		return names[a]
	}
	return fmt.Sprintf("ANSWER(%d)", a)
}

func main() {
	host := flag.String("h", "127.0.0.1", "daemon host")
	port := flag.Int("p", 518, "daemon UDP port")
	lName := flag.String("l", os.Getenv("USER"), "caller (local) name")
	rName := flag.String("r", os.Getenv("USER"), "callee (remote) name")
	rTty := flag.String("tty", "", "callee tty (empty = any)")
	talkIP := flag.String("talkip", "127.0.0.1", "caller's talk-socket IP")
	talkPort := flag.Int("talkport", 51000, "caller's talk-socket port")
	id := flag.Int("id", 0, "message id (for delete)")
	flag.Parse()

	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: talktest [flags] <leave|look|delete|announce>")
		flag.PrintDefaults()
		os.Exit(2)
	}
	typ, ok := msgType[flag.Arg(0)]
	if !ok {
		log.Fatalf("unknown request %q (want leave|look|delete|announce)", flag.Arg(0))
	}

	m := make([]byte, ctlMsgSize)
	m[0] = talkVersion
	m[1] = typ
	binary.BigEndian.PutUint32(m[4:8], uint32(*id))
	putAddr(m[8:24], *talkIP, uint16(*talkPort))    // addr: talk socket
	putAddr(m[24:40], *talkIP, uint16(*talkPort+1)) // ctl_addr: control socket
	binary.BigEndian.PutUint32(m[40:44], uint32(os.Getpid()))
	copy(m[44:56], *lName)
	copy(m[56:68], *rName)
	copy(m[68:84], *rTty)

	raddr := &net.UDPAddr{IP: net.ParseIP(*host), Port: *port}
	c, err := net.DialUDP("udp4", nil, raddr)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(m); err != nil {
		log.Fatal(err)
	}

	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	n, err := c.Read(buf)
	if err != nil {
		log.Fatalf("no response: %v", err)
	}
	if n < ctlResponseSize {
		log.Fatalf("short response: %d bytes", n)
	}
	respID := binary.BigEndian.Uint32(buf[4:8])
	var rip string
	if n >= 24 {
		rip = fmt.Sprintf(" addr=%d.%d.%d.%d:%d", buf[12], buf[13], buf[14], buf[15],
			binary.BigEndian.Uint16(buf[10:12]))
	}
	fmt.Printf("%s -> answer=%s id=%d%s\n", flag.Arg(0), answerName(buf[2]), respID, rip)
}

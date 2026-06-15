package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"log"
	"net"
	"os"
	"strings"
)

type server struct {
	tbl      *table
	hostname string
	debug    bool
}

func main() {
	port := flag.Int("port", 518, "UDP port to listen on (ntalk = 518; <1024 needs root)")
	bind := flag.String("bind", "0.0.0.0", "address to bind")
	debug := flag.Bool("debug", false, "hex-dump every datagram in and out")
	flag.Parse()

	host, err := os.Hostname()
	if err != nil {
		host = "localhost"
	}
	if i := strings.IndexByte(host, '.'); i >= 0 {
		host = host[:i] // short name, like the BSD daemon's banner
	}

	s := &server{tbl: &table{}, hostname: host, debug: *debug}

	laddr := &net.UDPAddr{IP: net.ParseIP(*bind), Port: *port}
	conn, err := net.ListenUDP("udp4", laddr)
	if err != nil {
		log.Fatalf("listen %s:%d: %v\n"+
			"  (a port <1024 needs sudo; also make sure Apple's ntalk launchd job is "+
			"not loaded: `sudo launchctl print system/com.apple.ntalkd` should fail)",
			*bind, *port, err)
	}
	defer conn.Close()
	log.Printf("gotalkd listening on %s:%d  host=%q  proto=v%d", *bind, *port, host, talkVersion)
	s.serve(conn)
}

// serve runs the receive loop until the connection is closed.
func (s *server) serve(conn *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("read: %v", err)
			continue
		}
		s.handle(conn, buf[:n], from)
	}
}

func (s *server) handle(conn *net.UDPConn, raw []byte, from *net.UDPAddr) {
	if s.debug {
		log.Printf("RECV %d bytes from %s\n%s", len(raw), from, hex.Dump(raw))
	}
	req, err := decodeCtlMsg(raw)
	if err != nil {
		log.Printf("bad datagram from %s: %v", from, err)
		return
	}
	log.Printf("%-8s l=%q r=%q tty=%q id=%d pid=%d talk=%s ctl=%s from=%s",
		typeName(req.typ), req.lName, req.rName, req.rTty,
		req.idNum, req.pid, addrStr(req.addr), addrStr(req.ctlAddr), from)

	rp := s.process(req, from)
	out := rp.encode()

	log.Printf("    -> %s id=%d", answerName(rp.answer), rp.idNum)
	if s.debug {
		log.Printf("SEND %d bytes to %s\n%s", len(out), from, hex.Dump(out))
	}
	if _, err := conn.WriteToUDP(out, from); err != nil {
		log.Printf("write %s: %v", from, err)
	}
}

package main

import (
	"bytes"
	"net"
	"testing"
	"time"
)

// TestUDPRendezvous drives the daemon over a real UDP socket (high port, no root)
// and walks the actual caller/callee handshake: Alice leaves an invite, Bob looks
// it up and is told where to connect.
func TestUDPRendezvous(t *testing.T) {
	s := &server{tbl: &table{}, hostname: "itest"}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go s.serve(conn)

	c, err := net.DialUDP("udp4", nil, conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	roundTrip := func(m *ctlMsg) []byte {
		t.Helper()
		if _, err := c.Write(m.encode()); err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 128)
		n, err := c.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if n != ctlResponseSize {
			t.Fatalf("response is %d bytes, want %d", n, ctlResponseSize)
		}
		return buf[:n]
	}

	// Alice (talk socket 127.0.0.1:51000) leaves an invite for Bob.
	leave := roundTrip(&ctlMsg{
		vers: talkVersion, typ: leaveInvite, pid: 5,
		addr: mkAddr("127.0.0.1", 51000), ctlAddr: mkAddr("127.0.0.1", 51001),
		lName: "alice", rName: "bob",
	})
	if leave[2] != success {
		t.Fatalf("LEAVE_INVITE answer = %s", answerName(leave[2]))
	}

	// Bob looks Alice up; daemon hands back Alice's talk socket.
	look := roundTrip(&ctlMsg{
		vers: talkVersion, typ: lookUp, pid: 6,
		addr: mkAddr("127.0.0.1", 52000), ctlAddr: mkAddr("127.0.0.1", 52001),
		lName: "bob", rName: "alice",
	})
	if look[2] != success {
		t.Fatalf("LOOK_UP answer = %s", answerName(look[2]))
	}
	var ra osockaddr
	copy(ra[:], look[8:24])
	if ra.port() != 51000 || ra.ip().String() != "127.0.0.1" {
		t.Fatalf("rendezvous addr = %s, want 127.0.0.1:51000", addrStr(ra))
	}
	t.Logf("rendezvous over UDP OK: Bob told to connect to %s", addrStr(ra))
}

// TestBannerFormat renders the announce banner so the exact bytes are visible in
// the test log (the live ring is exercised by the real talk client).
func TestBannerFormat(t *testing.T) {
	var buf bytes.Buffer
	req := &ctlMsg{lName: "alice"}
	printMesg(&buf, "bobs-mac", req, "192.168.1.10")
	out := buf.String()
	if !bytes.Contains(buf.Bytes(), []byte("talk: respond with:  talk alice@192.168.1.10")) {
		t.Fatalf("banner missing respond-with line:\n%q", out)
	}
	if buf.Bytes()[0] != '\a' {
		t.Fatalf("banner should start with BEL, got %q", buf.Bytes()[0])
	}
	t.Logf("announce banner renders as:\n%s", out)
}

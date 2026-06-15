package main

import (
	"net"
	"testing"
)

// mkAddr builds an osockaddr the way the macOS/BSD talk client does: AF_INET as
// htons(2) (wire bytes 00 02), then network-order port and IPv4.
func mkAddr(ip string, port uint16) osockaddr {
	var o osockaddr
	o[0], o[1] = 0x00, 0x02 // htons(AF_INET)
	o[2] = byte(port >> 8)
	o[3] = byte(port)
	copy(o[4:8], net.ParseIP(ip).To4())
	return o
}

func TestDecodeRoundTrip(t *testing.T) {
	m := &ctlMsg{
		vers: talkVersion, typ: leaveInvite, idNum: 42, pid: 1234,
		addr: mkAddr("192.168.1.10", 51000), ctlAddr: mkAddr("192.168.1.10", 51001),
		lName: "alice", rName: "bob", rTty: "",
	}
	b := m.encode()
	if len(b) != ctlMsgSize {
		t.Fatalf("encoded size = %d, want %d", len(b), ctlMsgSize)
	}
	d, err := decodeCtlMsg(b)
	if err != nil {
		t.Fatal(err)
	}
	if d.vers != talkVersion || d.typ != leaveInvite || d.idNum != 42 || d.pid != 1234 {
		t.Fatalf("header mismatch: %+v", d)
	}
	if d.lName != "alice" || d.rName != "bob" || d.rTty != "" {
		t.Fatalf("names mismatch: l=%q r=%q tty=%q", d.lName, d.rName, d.rTty)
	}
	if d.addr.port() != 51000 || d.addr.ip().String() != "192.168.1.10" {
		t.Fatalf("addr mismatch: %s", addrStr(d.addr))
	}
}

// A 12-char login (NAME_SIZE) fills the field with no NUL terminator — the exact
// case for the user "banthaherder".
func TestTwelveCharName(t *testing.T) {
	const name = "banthaherder" // 12 chars
	if len(name) != nameSize {
		t.Fatalf("test precondition: %q is %d chars, expected %d", name, len(name), nameSize)
	}
	m := &ctlMsg{
		vers: talkVersion, typ: leaveInvite,
		addr: mkAddr("127.0.0.1", 1), ctlAddr: mkAddr("127.0.0.1", 2),
		lName: name, rName: name,
	}
	d, err := decodeCtlMsg(m.encode())
	if err != nil {
		t.Fatal(err)
	}
	if d.lName != name || d.rName != name {
		t.Fatalf("12-char name corrupted: l=%q r=%q", d.lName, d.rName)
	}
	if !nameEqual(name, d.lName) {
		t.Fatal("nameEqual failed on exact-12 login vs full utmp name")
	}
	// The macOS client sends a 12-char login clipped to 11 ("banthaherde"); it
	// MUST still match the full utmpx name "banthaherder", or ANNOUNCE returns
	// NOT_HERE and talk reports "your party is not logged on".
	if !nameEqual("banthaherder", "banthaherde") {
		t.Fatal("clipped 11-char login must match the full 12-char utmpx name")
	}
	// Genuinely different logins must not match.
	if nameEqual("alice", "bob") {
		t.Fatal("unrelated logins matched")
	}
}

func TestBadVersion(t *testing.T) {
	s := &server{tbl: &table{}, hostname: "test"}
	req := &ctlMsg{vers: 0, typ: lookUp, addr: mkAddr("127.0.0.1", 1), ctlAddr: mkAddr("127.0.0.1", 2)}
	if rp := s.process(req, &net.UDPAddr{}); rp.answer != badVersion {
		t.Fatalf("got %s, want BADVERSION", answerName(rp.answer))
	}
}

// The full rendezvous: Alice leaves an invite, Bob looks it up and is handed
// Alice's talk-socket address.
func TestRendezvous(t *testing.T) {
	s := &server{tbl: &table{}, hostname: "test"}
	aliceFrom := &net.UDPAddr{IP: net.ParseIP("192.168.1.10"), Port: 51001}
	bobFrom := &net.UDPAddr{IP: net.ParseIP("192.168.1.11"), Port: 52001}

	leave := &ctlMsg{
		vers: talkVersion, typ: leaveInvite, pid: 999,
		addr: mkAddr("192.168.1.10", 51000), ctlAddr: mkAddr("192.168.1.10", 51001),
		lName: "alice", rName: "bob",
	}
	rp := s.process(leave, aliceFrom)
	if rp.answer != success || rp.idNum == 0 {
		t.Fatalf("LEAVE_INVITE -> %s id=%d", answerName(rp.answer), rp.idNum)
	}

	look := &ctlMsg{
		vers: talkVersion, typ: lookUp, pid: 111,
		addr: mkAddr("192.168.1.11", 52000), ctlAddr: mkAddr("192.168.1.11", 52001),
		lName: "bob", rName: "alice",
	}
	rp2 := s.process(look, bobFrom)
	if rp2.answer != success {
		t.Fatalf("LOOK_UP -> %s, want SUCCESS", answerName(rp2.answer))
	}
	if rp2.idNum != rp.idNum {
		t.Fatalf("LOOK_UP id = %d, want %d", rp2.idNum, rp.idNum)
	}
	// Must hand back Alice's talk socket, port/IP intact.
	if rp2.addr.port() != 51000 || rp2.addr.ip().String() != "192.168.1.10" {
		t.Fatalf("rendezvous addr = %s, want 192.168.1.10:51000", addrStr(rp2.addr))
	}
	// Family must be network-order AF_INET (00 02): the client does ntohs() on it
	// before connect(). Anything else makes connect() fail with EAFNOSUPPORT.
	if rp2.addr[0] != 0x00 || rp2.addr[1] != 0x02 {
		t.Fatalf("response family bytes = %02x %02x, want 00 02 (network order)", rp2.addr[0], rp2.addr[1])
	}

	// An unrelated lookup finds nothing.
	miss := &ctlMsg{
		vers: talkVersion, typ: lookUp,
		addr: mkAddr("1.2.3.4", 1), ctlAddr: mkAddr("1.2.3.4", 2),
		lName: "carol", rName: "dave",
	}
	if rp3 := s.process(miss, bobFrom); rp3.answer != notHere {
		t.Fatalf("unmatched LOOK_UP -> %s, want NOT_HERE", answerName(rp3.answer))
	}
}

// Re-sending the same LEAVE_INVITE must return the same id, not pile up entries.
func TestLeaveInviteDedupe(t *testing.T) {
	s := &server{tbl: &table{}, hostname: "test"}
	from := &net.UDPAddr{IP: net.ParseIP("192.168.1.10"), Port: 51001}
	mk := func() *ctlMsg {
		return &ctlMsg{
			vers: talkVersion, typ: leaveInvite, pid: 7,
			addr: mkAddr("192.168.1.10", 51000), ctlAddr: mkAddr("192.168.1.10", 51001),
			lName: "alice", rName: "bob",
		}
	}
	first := s.process(mk(), from)
	second := s.process(mk(), from)
	if first.idNum != second.idNum {
		t.Fatalf("re-leave changed id: %d -> %d", first.idNum, second.idNum)
	}
	if len(s.tbl.entries) != 1 {
		t.Fatalf("table has %d entries, want 1", len(s.tbl.entries))
	}

	// DELETE then LOOK_UP should miss.
	del := &ctlMsg{vers: talkVersion, typ: deleteReq, idNum: first.idNum,
		addr: mkAddr("192.168.1.10", 51000), ctlAddr: mkAddr("192.168.1.10", 51001)}
	if rp := s.process(del, from); rp.answer != success {
		t.Fatalf("DELETE -> %s, want SUCCESS", answerName(rp.answer))
	}
	if len(s.tbl.entries) != 0 {
		t.Fatalf("table not empty after DELETE: %d", len(s.tbl.entries))
	}
}

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"time"
)

// Wire protocol constants, straight from <protocols/talkd.h> (BSD 8.1, 6/2/93).
// On 64-bit (__LP64__) macOS, id_num is "unsigned int" and pid is "int", so both
// are 4 bytes; the struct sizes below hold on amd64/arm64 macOS and Linux.
const (
	talkVersion = 1 // TALK_VERSION

	// CTL_MSG.type
	leaveInvite = 0 // LEAVE_INVITE
	lookUp      = 1 // LOOK_UP
	deleteReq   = 2 // DELETE
	announceReq = 3 // ANNOUNCE

	// CTL_RESPONSE.answer
	success          = 0 // SUCCESS
	notHere          = 1 // NOT_HERE
	failed           = 2 // FAILED
	machineUnknown   = 3 // MACHINE_UNKNOWN
	permissionDenied = 4 // PERMISSION_DENIED
	unknownRequest   = 5 // UNKNOWN_REQUEST
	badVersion       = 6 // BADVERSION
	badAddr          = 7 // BADADDR
	badCtlAddr       = 8 // BADCTLADDR

	nameSize = 12 // NAME_SIZE
	ttySize  = 16 // TTY_SIZE

	ctlMsgSize      = 84 // sizeof(CTL_MSG) on LP64
	ctlResponseSize = 24 // sizeof(CTL_RESPONSE) on LP64

	afINET  = 2  // AF_INET
	maxLife = 60 // MAX_LIFE seconds: how long the daemon keeps an invitation
)

// osockaddr is the 4.3BSD 16-byte sockaddr carried on the wire:
//
//	struct osockaddr { __uint16_t sa_family; char sa_data[14]; };
//
// For AF_INET the client lays an in-kernel sockaddr_in over it, so:
//
//	[0:2] sa_family   (AF_INET, sent as htons(2) => wire bytes 00 02)
//	[2:4] sin_port    (network byte order)
//	[4:8] sin_addr    (network byte order, IPv4)
//	[8:16] zero
//
// Note this is NOT the modern macOS sockaddr_in (which leads with a 1-byte
// sa_len); the talk protocol deliberately uses the old 2-byte-family layout.
type osockaddr [16]byte

func (o osockaddr) port() uint16 { return binary.BigEndian.Uint16(o[2:4]) }
func (o osockaddr) ip() net.IP   { return net.IPv4(o[4], o[5], o[6], o[7]) }

// familyOK accepts AF_INET regardless of the endianness the client used for the
// family field. The macOS/BSD client sends htons(AF_INET) (=> 00 02), but being
// lenient here costs nothing and avoids spurious BADADDR/BADCTLADDR rejections.
func (o osockaddr) familyOK() bool {
	return binary.BigEndian.Uint16(o[0:2]) == afINET ||
		binary.LittleEndian.Uint16(o[0:2]) == afINET
}

func addrStr(o osockaddr) string { return fmt.Sprintf("%s:%d", o.ip(), o.port()) }

// ctlMsg is a decoded client request. idNum/pid are stored in host order
// (decoded from the network-order wire fields).
type ctlMsg struct {
	vers    byte
	typ     byte
	answer  byte
	idNum   uint32
	addr    osockaddr // caller's talk (TCP rendezvous) socket
	ctlAddr osockaddr // caller's control (UDP) socket
	pid     int32
	lName   string // caller (local) name
	rName   string // callee (remote) name
	rTty    string // callee's tty, or "" for "any"
}

// trimName turns a fixed-width protocol name field into a string. The field is
// NUL-terminated unless the name exactly fills it (e.g. a 12-char login fills
// l_name with no terminator), so we must not assume a NUL is present.
func trimName(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func decodeCtlMsg(b []byte) (*ctlMsg, error) {
	if len(b) < ctlMsgSize {
		return nil, fmt.Errorf("short datagram: %d bytes, want >= %d", len(b), ctlMsgSize)
	}
	m := &ctlMsg{
		vers:   b[0],
		typ:    b[1],
		answer: b[2],
		idNum:  binary.BigEndian.Uint32(b[4:8]), // ntohl
		pid:    int32(binary.BigEndian.Uint32(b[40:44])),
		lName:  trimName(b[44:56]),
		rName:  trimName(b[56:68]),
		rTty:   trimName(b[68:84]),
	}
	copy(m.addr[:], b[8:24])
	copy(m.ctlAddr[:], b[24:40])
	return m, nil
}

// encode serializes a request. Only used by tests and the bundled talktest tool;
// the daemon itself only decodes requests.
func (m *ctlMsg) encode() []byte {
	b := make([]byte, ctlMsgSize)
	b[0] = m.vers
	b[1] = m.typ
	b[2] = m.answer
	binary.BigEndian.PutUint32(b[4:8], m.idNum)
	copy(b[8:24], m.addr[:])
	copy(b[24:40], m.ctlAddr[:])
	binary.BigEndian.PutUint32(b[40:44], uint32(m.pid))
	copyName(b[44:56], m.lName)
	copyName(b[56:68], m.rName)
	copyName(b[68:84], m.rTty)
	return b
}

// copyName writes s into a freshly-zeroed fixed field, truncating (and, like the
// client's strncpy, leaving no NUL when the name exactly fills the field).
func copyName(dst []byte, s string) { copy(dst, s) }

// ctlResponse is a server reply. idNum is host order; encode() puts it on the
// wire in network order (htonl).
type ctlResponse struct {
	vers   byte
	typ    byte
	answer byte
	idNum  uint32
	addr   osockaddr
}

func (r *ctlResponse) encode() []byte {
	b := make([]byte, ctlResponseSize)
	b[0] = r.vers
	b[1] = r.typ
	b[2] = r.answer
	// b[3] (pad) stays 0
	binary.BigEndian.PutUint32(b[4:8], r.idNum)
	copy(b[8:24], r.addr[:])
	return b
}

// responseAddr builds the addr returned on a successful LOOK_UP: the inviter's
// talk-socket address, which the looker will connect() to.
//
// The family MUST go back in NETWORK byte order (htons(AF_INET) => bytes 00 02).
// The BSD/Apple talk client does `rp->addr.sa_family = ntohs(rp->addr.sa_family)`
// and then connect()s to rp->addr. If the family isn't network order, ntohs()
// produces a bogus family (e.g. 512) and connect() fails immediately with
// EAFNOSUPPORT — which looks like the conversation getting "booted" the instant
// the other side connects. Port and IP are already network order; pass verbatim.
func responseAddr(stored osockaddr) osockaddr {
	out := stored
	binary.BigEndian.PutUint16(out[0:2], afINET) // 00 02
	return out
}

// nameEqual reports whether a utmp login and a protocol name field refer to the
// same user, accounting for the client clipping long logins (see truncName).
func nameEqual(a, b string) bool {
	return truncName(a) == truncName(b)
}

// truncName clips a login to the effective on-the-wire width. The macOS talk
// client NUL-terminates names at NAME_SIZE-1, so a 12-char login like
// "banthaherder" is sent as the 11-char "banthaherde". To match such a request
// against the full utmpx name we must compare both clipped to NAME_SIZE-1.
// (Consequence: logins identical in their first NAME_SIZE-1 chars are
// indistinguishable over the wire — an inherent limit of the protocol.)
func truncName(s string) string {
	if len(s) > nameSize-1 {
		return s[:nameSize-1]
	}
	return s
}

// process is the heart of the daemon: it turns a decoded request into a response,
// following the same control flow as BSD/Apple talkd's process.c.
func (s *server) process(req *ctlMsg, from *net.UDPAddr) *ctlResponse {
	now := time.Now()
	rp := &ctlResponse{vers: talkVersion, typ: req.typ}

	if req.vers != talkVersion {
		rp.answer = badVersion
		return rp
	}
	if !req.addr.familyOK() {
		rp.answer = badAddr
		return rp
	}
	if !req.ctlAddr.familyOK() {
		rp.answer = badCtlAddr
		return rp
	}

	switch req.typ {
	case announceReq:
		s.doAnnounce(now, req, from, rp)
	case leaveInvite:
		if e := s.tbl.findRequest(now, req); e != nil {
			rp.idNum = e.idNum
			rp.answer = success
		} else {
			rp.idNum = s.tbl.insert(now, req)
			rp.answer = success
		}
	case lookUp:
		if e := s.tbl.findMatch(now, req); e != nil {
			rp.idNum = e.idNum
			rp.addr = responseAddr(e.msg.addr)
			rp.answer = success
		} else {
			rp.answer = notHere
		}
	case deleteReq:
		rp.answer = s.tbl.deleteInvite(req.idNum)
	default:
		rp.answer = unknownRequest
	}
	return rp
}

func typeName(t byte) string {
	switch t {
	case leaveInvite:
		return "LEAVE"
	case lookUp:
		return "LOOKUP"
	case deleteReq:
		return "DELETE"
	case announceReq:
		return "ANNOUNCE"
	default:
		return fmt.Sprintf("TYPE(%d)", t)
	}
}

func answerName(a byte) string {
	switch a {
	case success:
		return "SUCCESS"
	case notHere:
		return "NOT_HERE"
	case failed:
		return "FAILED"
	case machineUnknown:
		return "MACHINE_UNKNOWN"
	case permissionDenied:
		return "PERMISSION_DENIED"
	case unknownRequest:
		return "UNKNOWN_REQUEST"
	case badVersion:
		return "BADVERSION"
	case badAddr:
		return "BADADDR"
	case badCtlAddr:
		return "BADCTLADDR"
	default:
		return fmt.Sprintf("ANSWER(%d)", a)
	}
}

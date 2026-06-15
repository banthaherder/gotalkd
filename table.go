package main

import "time"

// The invitation table mirrors BSD talkd's table.c. It is touched only from the
// single packet-handling goroutine, so it needs no locking.

const maxID = 16000 // MAX_ID: keep ids well under 2^15 to dodge sign trouble

type tableEntry struct {
	msg     *ctlMsg
	touched time.Time // last create-or-refresh; entry dies maxLife after this
	idNum   uint32
}

type table struct {
	entries   []*tableEntry
	currentID uint32
}

// newID hands out the next invitation id, wrapping like the reference daemon and
// never returning 0 (0 is reserved as "none").
func (t *table) newID() uint32 {
	t.currentID = (t.currentID + 1) % maxID
	if t.currentID == 0 {
		t.currentID = 1
	}
	return t.currentID
}

// prune drops entries older than MAX_LIFE. The reference daemon expires lazily
// during table walks; we do the same at the top of every lookup.
func (t *table) prune(now time.Time) {
	kept := t.entries[:0]
	for _, e := range t.entries {
		if now.Sub(e.touched) <= maxLife*time.Second {
			kept = append(kept, e)
		}
	}
	for i := len(kept); i < len(t.entries); i++ {
		t.entries[i] = nil // let GC reclaim dropped entries
	}
	t.entries = kept
}

// findMatch implements LOOK_UP: find a *complementary* invitation, i.e. one left
// by the person the caller is looking for (their l_name/r_name are our r/l).
func (t *table) findMatch(now time.Time, req *ctlMsg) *tableEntry {
	t.prune(now)
	for _, e := range t.entries {
		if e.msg.typ == leaveInvite &&
			req.lName == e.msg.rName &&
			req.rName == e.msg.lName {
			return e
		}
	}
	return nil
}

// findRequest finds an *identical* prior request (same parties, type, pid). Used
// to dedupe repeated LEAVE_INVITE/ANNOUNCE re-sends; refreshes the entry's life.
func (t *table) findRequest(now time.Time, req *ctlMsg) *tableEntry {
	t.prune(now)
	for _, e := range t.entries {
		if e.msg.typ == req.typ &&
			e.msg.rName == req.rName &&
			e.msg.lName == req.lName &&
			e.msg.pid == req.pid {
			e.touched = now
			return e
		}
	}
	return nil
}

// insert adds a new invitation at the head of the table and assigns it an id.
func (t *table) insert(now time.Time, req *ctlMsg) uint32 {
	id := t.newID()
	req.idNum = id
	e := &tableEntry{msg: req, touched: now, idNum: id}
	t.entries = append([]*tableEntry{e}, t.entries...)
	return id
}

// deleteInvite removes the invitation with the given id (DELETE request).
func (t *table) deleteInvite(id uint32) byte {
	for i, e := range t.entries {
		if e.idNum == id {
			t.entries = append(t.entries[:i], t.entries[i+1:]...)
			return success
		}
	}
	return notHere
}

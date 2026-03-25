package raft

import (
	"testing"
	"time"
)

// =============================================================================
// Bug #56: Leader Commits Previous-Term Entries Without Term Check
//
// Raft Section 5.4.2 (Figure 8) requires that "a leader does not commit entries
// from previous terms by counting replicas -- only entries from the leader's
// current term are committed by counting replicas."
//
// Before the fix, processAppendEntriesResponse (server.go) computed the median
// matchIndex among peers and advanced commitIndex to that value without checking
// that the entry at that index is from the leader's current term.
// =============================================================================

// TestBug3_CommitWithoutTermCheck verifies that a leader at term 2 does NOT
// commit entries from term 1 by counting replicas. Per Raft Section 5.4.2
// (Figure 8), commit advancement requires the entry to be from the current term.
//
// Scenario (3-node cluster: s1, s2, s3):
//   1. s2 starts as leader at term 2 with log entries from term 1
//   2. s2 replicates these entries to s1 and s3 via AppendEntries
//   3. s1 and s3 respond successfully with append=true
//   4. processAppendEntriesResponse computes median matchIndex = 1
//   5. Entry at index 1 has term 1 (NOT term 2)
//   6. FIXED: leader must refuse to advance commitIndex
func TestBug3_CommitWithoutTermCheck(t *testing.T) {
	// Create a log with one entry from term 1.
	tmpLog := newLog()
	e1, _ := newLogEntry(tmpLog, nil, 1, 1, &testCommand1{Val: "foo", I: 1})

	// Create a server with this log pre-populated.
	s := newTestServerWithLog("s2", &testTransporter{}, []*LogEntry{e1})
	s.SetHeartbeatInterval(time.Second * 10) // prevent heartbeat interference
	s.SetElectionTimeout(time.Second * 10)   // prevent election interference

	if err := s.Start(); err != nil {
		t.Fatalf("Failed to start server: %v", err)
	}
	defer s.Stop()

	srv := s.(*server)

	// Wait for the server to be running.
	time.Sleep(50 * time.Millisecond)

	// Promote to leader at term 2 by directly setting internal state.
	// We do NOT use AddPeer (which starts heartbeat goroutines that would
	// deadlock with our test). Instead we directly inject peer objects.
	srv.mutex.Lock()
	srv.currentTerm = 2
	srv.state = Leader
	srv.leader = srv.name
	srv.syncedPeer = make(map[string]bool)

	// Directly add peers without starting heartbeat goroutines.
	peer1 := &Peer{server: srv, Name: "s1"}
	peer1.setPrevLogIndex(1) // s1 has replicated entry at index 1
	peer2 := &Peer{server: srv, Name: "s3"}
	peer2.setPrevLogIndex(1) // s3 has replicated entry at index 1
	srv.peers["s1"] = peer1
	srv.peers["s3"] = peer2

	// Mark the leader itself as synced (it has the entry).
	srv.syncedPeer[srv.name] = true
	// Mark one peer as synced -- this satisfies the syncedPeer quorum check.
	srv.syncedPeer["s1"] = true
	srv.mutex.Unlock()

	// Record the commit index before.
	commitBefore := srv.log.CommitIndex()

	// Now simulate processAppendEntriesResponse with a successful response.
	// The response indicates peer s3 successfully appended entries.
	resp := newAppendEntriesResponse(2, true, 1, 0)
	resp.peer = "s3"
	resp.append = true

	// processAppendEntriesResponse computes:
	//   indices = [1 (s2's log.currentIndex), 1 (s1's prevLogIndex), 1 (s3's prevLogIndex)]
	//   sorted descending: [1, 1, 1]
	//   commitIndex = indices[QuorumSize()-1] = indices[1] = 1
	// Since entry at index 1 has term 1 (not leader's term 2), commit must NOT advance.
	srv.processAppendEntriesResponse(resp)

	// Verify the fix: commitIndex must NOT advance.
	commitAfter := srv.log.CommitIndex()
	if commitAfter != commitBefore {
		entry := srv.log.getEntry(commitAfter)
		t.Fatalf("Leader at term %d incorrectly committed entry at index %d (term %d). "+
			"Raft Section 5.4.2: must not commit previous-term entries by counting replicas.",
			srv.currentTerm, commitAfter, entry.Term())
	}
	t.Logf("PASS: Leader at term 2 correctly refused to commit term-1 entry at index 1")
}

// TestBug3_MissingTermCheckInCode verifies the fix with a larger log: the
// leader at term 2 has multiple entries from term 1. The leader must not
// commit them even when peers have replicated up to index 2.
func TestBug3_MissingTermCheckInCode(t *testing.T) {
	// Create a log with two entries from term 1.
	tmpLog := newLog()
	e1, _ := newLogEntry(tmpLog, nil, 1, 1, &testCommand1{Val: "a", I: 1})
	e2, _ := newLogEntry(tmpLog, nil, 2, 1, &testCommand1{Val: "b", I: 2})

	s := newTestServerWithLog("leader", &testTransporter{}, []*LogEntry{e1, e2})
	s.SetHeartbeatInterval(time.Second * 10)
	s.SetElectionTimeout(time.Second * 10)

	if err := s.Start(); err != nil {
		t.Fatalf("Failed to start server: %v", err)
	}
	defer s.Stop()

	srv := s.(*server)
	time.Sleep(50 * time.Millisecond)

	// Set up as leader at term 2 with entries only from term 1 in the log.
	srv.mutex.Lock()
	srv.currentTerm = 2
	srv.state = Leader
	srv.leader = srv.name
	srv.syncedPeer = make(map[string]bool)

	// Directly inject peers with prevLogIndex = 2.
	peer1 := &Peer{server: srv, Name: "follower1"}
	peer1.setPrevLogIndex(2)
	peer2 := &Peer{server: srv, Name: "follower2"}
	peer2.setPrevLogIndex(2)
	srv.peers["follower1"] = peer1
	srv.peers["follower2"] = peer2

	// Set up synced quorum.
	srv.syncedPeer[srv.name] = true
	srv.syncedPeer["follower1"] = true
	srv.syncedPeer["follower2"] = true
	srv.mutex.Unlock()

	commitBefore := srv.log.CommitIndex()

	// Simulate a successful response from follower2.
	resp := newAppendEntriesResponse(2, true, 2, 0)
	resp.peer = "follower2"
	resp.append = true

	// processAppendEntriesResponse computes:
	//   indices = [2 (leader), 2 (follower1), 2 (follower2)]
	//   commitIndex = indices[1] = 2
	// Entry at index 2 has term 1 (not term 2), so commit must NOT advance.
	srv.processAppendEntriesResponse(resp)

	commitAfter := srv.log.CommitIndex()
	if commitAfter != commitBefore {
		entry := srv.log.getEntry(commitAfter)
		t.Fatalf("Leader at term %d incorrectly committed entry at index %d (term %d). "+
			"Raft Section 5.4.2: must not commit previous-term entries by counting replicas.",
			srv.currentTerm, commitAfter, entry.Term())
	}
	t.Logf("PASS: Leader at term 2 correctly refused to commit term-1 entries (log has 2 entries)")
}

// TestBug3_Figure8_FullScenario verifies the Figure 8 scenario from the Raft
// paper using a 5-node cluster. A leader from a previous term left uncommitted
// entries that a new leader now replicates. The new leader must NOT commit
// those old-term entries by counting replicas.
//
// Figure 8 scenario (simplified):
//   Term 1: Leader s1 appends entry [1@T1] to s1, s2, s3 but does NOT commit
//   Term 2: s3 becomes leader. s3 has entry [1@T1] from term 1.
//           s3 replicates [1@T1] to s4 and s5 (catching them up).
//           Now [1@T1] is on all 5 servers.
//           CORRECT: s3 must NOT commit [1@T1] since it's from term 1, not 2.
func TestBug3_Figure8_FullScenario(t *testing.T) {
	// s3 is leader at term 2 with only term-1 entries in its log.
	tmpLog := newLog()
	e1, _ := newLogEntry(tmpLog, nil, 1, 1, &testCommand1{Val: "x", I: 42})

	s := newTestServerWithLog("s3", &testTransporter{}, []*LogEntry{e1})
	s.SetHeartbeatInterval(time.Second * 10)
	s.SetElectionTimeout(time.Second * 10)

	if err := s.Start(); err != nil {
		t.Fatalf("Failed to start server: %v", err)
	}
	defer s.Stop()

	srv := s.(*server)
	time.Sleep(50 * time.Millisecond)

	// s3 is leader at term 2.
	srv.mutex.Lock()
	srv.currentTerm = 2
	srv.state = Leader
	srv.leader = srv.name
	srv.syncedPeer = make(map[string]bool)

	// 5-node cluster: s1, s2, s3 (leader), s4, s5 -- inject peers directly.
	for _, name := range []string{"s1", "s2", "s4", "s5"} {
		p := &Peer{server: srv, Name: name}
		p.setPrevLogIndex(1) // all have replicated entry at index 1
		srv.peers[name] = p
	}

	// The leader itself is synced, plus all peers.
	srv.syncedPeer[srv.name] = true
	srv.syncedPeer["s1"] = true
	srv.syncedPeer["s2"] = true
	srv.syncedPeer["s4"] = true
	srv.syncedPeer["s5"] = true
	srv.mutex.Unlock()

	commitBefore := srv.log.CommitIndex()

	// Simulate the last response that triggers commit evaluation.
	resp := newAppendEntriesResponse(2, true, 1, 0)
	resp.peer = "s5"
	resp.append = true

	srv.processAppendEntriesResponse(resp)

	commitAfter := srv.log.CommitIndex()
	if commitAfter != commitBefore {
		entry := srv.log.getEntry(commitAfter)
		t.Fatalf("Leader at term %d incorrectly committed entry at index %d (term %d). "+
			"Raft Section 5.4.2 (Figure 8): must not commit previous-term entries.",
			srv.currentTerm, commitAfter, entry.Term())
	}
	t.Logf("PASS: Figure 8 scenario -- leader at term 2 correctly refused to commit term-1 entry")
	t.Logf("  5-node cluster, entry [1@T1] replicated to all servers, but commitIndex stays at %d", commitAfter)
}

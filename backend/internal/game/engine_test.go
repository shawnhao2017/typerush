package game

import (
	"testing"
	"time"

	"typerush/backend/internal/protocol"
)

func TestMatchStartsAfterBothPlayersReadyAndScoresExactWord(t *testing.T) {
	bank := WordBank{
		Short:  []string{"cat", "car"},
		Medium: []string{"rocket"},
		Long:   []string{"keyboard"},
		All:    []string{"cat", "car", "rocket", "keyboard"},
	}
	match, err := NewMatch("m1", "r1", "easy", time.Minute, 42, []protocol.RoomPlayer{
		{PlayerID: "p1", Seat: 1},
		{PlayerID: "p2", Seat: 2},
	}, bank)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	if started, err := match.Ready("p1", now); err != nil || started {
		t.Fatalf("unexpected first ready result: started=%v err=%v", started, err)
	}
	if started, err := match.Ready("p2", now); err != nil || !started {
		t.Fatalf("expected match countdown: started=%v err=%v", started, err)
	}

	match.mu.Lock()
	match.words[1] = []Word{{ID: "w1", Text: "cat", SpawnMS: 0, ExpiresMS: 9000, Points: 80}}
	match.mu.Unlock()
	playAt := now.Add(3 * time.Second)
	for sequence, key := range []string{"c", "a", "t"} {
		if err := match.ApplyKey("p1", uint64(sequence+1), key, playAt); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := match.Snapshot(playAt)
	if snapshot.Players[0].Score != 80 || snapshot.Players[0].Hits != 1 {
		t.Fatalf("unexpected score state: %#v", snapshot.Players[0])
	}
}

func TestSharedPrefixDoesNotLockUntilUnique(t *testing.T) {
	bank := WordBank{Short: []string{"cat"}, Medium: []string{"cabin"}, Long: []string{"keyboard"}, All: []string{"cat", "cabin", "keyboard"}}
	match, err := NewMatch("m1", "r1", "easy", time.Minute, 42, []protocol.RoomPlayer{
		{PlayerID: "p1", Seat: 1},
		{PlayerID: "p2", Seat: 2},
	}, bank)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	_, _ = match.Ready("p1", now)
	_, _ = match.Ready("p2", now)
	match.mu.Lock()
	match.words[1] = []Word{
		{ID: "cat", Text: "cat", SpawnMS: 0, ExpiresMS: 9000, Points: 80},
		{ID: "cabin", Text: "cabin", SpawnMS: 0, ExpiresMS: 9000, Points: 80},
	}
	match.mu.Unlock()
	playAt := now.Add(3 * time.Second)
	if err := match.ApplyKey("p1", 1, "c", playAt); err != nil {
		t.Fatal(err)
	}
	snapshot := match.Snapshot(playAt)
	if snapshot.Players[0].LockedWordID != "" {
		t.Fatal("shared prefix should remain unlocked")
	}
	if err := match.ApplyKey("p1", 2, "a", playAt); err != nil {
		t.Fatal(err)
	}
	if err := match.ApplyKey("p1", 3, "t", playAt); err != nil {
		t.Fatal(err)
	}
	snapshot = match.Snapshot(playAt)
	if snapshot.Players[0].Hits != 1 {
		t.Fatal("exact shorter word should complete")
	}
}

func TestBotIsReadyAndTypesAuthoritatively(t *testing.T) {
	bank := WordBank{
		Short:  []string{"cat"},
		Medium: []string{"rocket"},
		Long:   []string{"keyboard"},
		All:    []string{"cat", "rocket", "keyboard"},
	}
	match, err := NewMatch("m-ai", "r-ai", "easy", time.Minute, 42, []protocol.RoomPlayer{
		{PlayerID: "human", DisplayName: "Human", Seat: 1},
		{PlayerID: "bot", DisplayName: "AI · MINT", Seat: 2, IsBot: true},
	}, bank)
	if err != nil {
		t.Fatal(err)
	}

	waiting := match.Snapshot(time.Unix(1_800_000_000, 0))
	if !waiting.Players[1].IsBot || !waiting.Players[1].Ready || !waiting.Players[1].Connected {
		t.Fatalf("bot should be identified and ready: %#v", waiting.Players[1])
	}

	now := time.Unix(1_800_000_000, 0)
	if started, readyErr := match.Ready("human", now); readyErr != nil || !started {
		t.Fatalf("human readiness should start AI match: started=%v err=%v", started, readyErr)
	}
	match.mu.Lock()
	match.words[2] = []Word{{ID: "bot-word", Text: "cat", SpawnMS: 0, ExpiresMS: 9000, Points: 80}}
	match.mu.Unlock()

	for offset := 3 * time.Second; offset <= 6*time.Second; offset += 100 * time.Millisecond {
		match.Tick(now.Add(offset))
	}
	finishedTyping := match.Snapshot(now.Add(6 * time.Second))
	if finishedTyping.Players[1].Hits == 0 || finishedTyping.Players[1].Score == 0 {
		t.Fatalf("bot should complete a scheduled word: %#v", finishedTyping.Players[1])
	}
}

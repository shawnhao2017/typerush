package game

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"typerush/backend/internal/protocol"
)

type Phase string

const (
	PhaseWaiting   Phase = "waiting"
	PhaseCountdown Phase = "countdown"
	PhasePlaying   Phase = "playing"
	PhaseFinished  Phase = "finished"
)

var (
	ErrUnknownPlayer = errors.New("unknown player")
	ErrNotPlaying    = errors.New("match is not playing")
	ErrStaleInput    = errors.New("stale input sequence")
	ErrInvalidKey    = errors.New("invalid key")
)

type Word struct {
	ID        string  `json:"id"`
	Text      string  `json:"text"`
	SpawnMS   int64   `json:"spawnMs"`
	ExpiresMS int64   `json:"expiresMs"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	VX        float64 `json:"vx"`
	VY        float64 `json:"vy"`
	Gravity   float64 `json:"gravity"`
	Points    int     `json:"points"`
	Bonus     bool    `json:"bonus"`
}

type PlayerState struct {
	PlayerID         string          `json:"playerId"`
	DisplayName      string          `json:"displayName"`
	Seat             int             `json:"seat"`
	IsBot            bool            `json:"isBot,omitempty"`
	Connected        bool            `json:"connected"`
	Ready            bool            `json:"ready"`
	Score            int             `json:"score"`
	Combo            int             `json:"combo"`
	BestCombo        int             `json:"bestCombo"`
	Hits             int             `json:"hits"`
	Mistakes         int             `json:"mistakes"`
	Typed            string          `json:"typed"`
	LockedWordID     string          `json:"lockedWordId,omitempty"`
	LastInputSeq     uint64          `json:"lastInputSeq"`
	Completed        map[string]bool `json:"-"`
	CompletedWordIDs []string        `json:"completedWordIds"`
}

type Snapshot struct {
	ProtocolVersion string         `json:"protocolVersion"`
	MatchID         string         `json:"matchId"`
	RoomID          string         `json:"roomId"`
	Phase           Phase          `json:"phase"`
	Difficulty      string         `json:"difficulty"`
	DurationSeconds int            `json:"durationSeconds"`
	Seed            int64          `json:"seed"`
	ServerTime      time.Time      `json:"serverTime"`
	StartAt         *time.Time     `json:"startAt,omitempty"`
	EndAt           *time.Time     `json:"endAt,omitempty"`
	Players         []PlayerState  `json:"players"`
	Words           map[int][]Word `json:"words,omitempty"`
}

type Match struct {
	mu              sync.Mutex
	matchID         string
	roomID          string
	difficulty      string
	duration        time.Duration
	seed            int64
	phase           Phase
	startAt         time.Time
	endAt           time.Time
	players         map[string]*PlayerState
	playerBySeat    map[int]string
	words           map[int][]Word
	bank            WordBank
	bots            map[string]*botController
	resultDelivered bool
}

type botController struct {
	targetWordID string
	nextInputAt  time.Time
	random       *rand.Rand
}

type botDifficultyConfig struct {
	reaction time.Duration
	keyDelay time.Duration
	accuracy float64
}

func NewMatch(matchID, roomID, difficulty string, duration time.Duration, seed int64, players []protocol.RoomPlayer, bank WordBank) (*Match, error) {
	if len(players) != 2 {
		return nil, fmt.Errorf("a 1v1 room requires exactly two players")
	}
	if difficulty != "easy" && difficulty != "normal" && difficulty != "hard" {
		return nil, fmt.Errorf("unsupported difficulty %q", difficulty)
	}
	match := &Match{
		matchID:      matchID,
		roomID:       roomID,
		difficulty:   difficulty,
		duration:     duration,
		seed:         seed,
		phase:        PhaseWaiting,
		players:      make(map[string]*PlayerState, 2),
		playerBySeat: make(map[int]string, 2),
		words:        make(map[int][]Word, 2),
		bank:         bank,
		bots:         make(map[string]*botController),
	}
	for _, player := range players {
		if player.PlayerID == "" || player.Seat < 1 || player.Seat > 2 {
			return nil, fmt.Errorf("invalid room player")
		}
		if _, exists := match.players[player.PlayerID]; exists {
			return nil, fmt.Errorf("duplicate player")
		}
		if _, exists := match.playerBySeat[player.Seat]; exists {
			return nil, fmt.Errorf("duplicate seat")
		}
		match.players[player.PlayerID] = &PlayerState{
			PlayerID:    player.PlayerID,
			DisplayName: player.DisplayName,
			Seat:        player.Seat,
			IsBot:       player.IsBot,
			Connected:   player.IsBot,
			Ready:       player.IsBot,
			Completed:   make(map[string]bool),
		}
		match.playerBySeat[player.Seat] = player.PlayerID
		if player.IsBot {
			match.bots[player.PlayerID] = &botController{random: rand.New(rand.NewSource(seed + int64(player.Seat)*997))}
		}
	}
	return match, nil
}

func (m *Match) SetConnected(playerID string, connected bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	player, ok := m.players[playerID]
	if !ok {
		return ErrUnknownPlayer
	}
	player.Connected = connected
	return nil
}

func (m *Match) Ready(playerID string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	player, ok := m.players[playerID]
	if !ok {
		return false, ErrUnknownPlayer
	}
	player.Ready = true
	if m.phase != PhaseWaiting {
		return false, nil
	}
	for _, current := range m.players {
		if !current.Ready {
			return false, nil
		}
	}
	m.phase = PhaseCountdown
	m.startAt = now.UTC().Add(2 * time.Second)
	m.endAt = m.startAt.Add(m.duration)
	m.words[1] = buildSchedule(m.bank, m.difficulty, m.duration, m.seed+101, 1)
	m.words[2] = buildSchedule(m.bank, m.difficulty, m.duration, m.seed+202, 2)
	return true, nil
}

func (m *Match) ApplyKey(playerID string, sequence uint64, key string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advanceLocked(now)
	player, ok := m.players[playerID]
	if !ok {
		return ErrUnknownPlayer
	}
	if m.phase != PhasePlaying {
		return ErrNotPlaying
	}
	if sequence <= player.LastInputSeq {
		return ErrStaleInput
	}
	if key != "Backspace" && key != "Escape" && (len(key) != 1 || key[0] < 'a' || key[0] > 'z') {
		return ErrInvalidKey
	}
	player.LastInputSeq = sequence
	m.expireTargetLocked(player, now)

	switch key {
	case "Escape":
		player.Typed = ""
		player.LockedWordID = ""
		return nil
	case "Backspace":
		if len(player.Typed) > 0 {
			player.Typed = player.Typed[:len(player.Typed)-1]
		}
		m.reconcileLockLocked(player, now)
		return nil
	default:
		return m.applyLetterLocked(player, key, now)
	}
}

func (m *Match) Tick(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.phase
	m.advanceLocked(now)
	changed := previous != m.phase
	if m.phase == PhasePlaying {
		for _, player := range m.players {
			m.expireTargetLocked(player, now)
			if bot := m.bots[player.PlayerID]; bot != nil && m.driveBotLocked(player, bot, now) {
				changed = true
			}
		}
	}
	return changed
}

func (m *Match) driveBotLocked(player *PlayerState, bot *botController, now time.Time) bool {
	if !bot.nextInputAt.IsZero() && now.Before(bot.nextInputAt) {
		return false
	}
	config := map[string]botDifficultyConfig{
		"easy":   {reaction: 650 * time.Millisecond, keyDelay: 360 * time.Millisecond, accuracy: 0.96},
		"normal": {reaction: 480 * time.Millisecond, keyDelay: 280 * time.Millisecond, accuracy: 0.975},
		"hard":   {reaction: 360 * time.Millisecond, keyDelay: 220 * time.Millisecond, accuracy: 0.985},
	}[m.difficulty]
	active := m.activeWordsLocked(player, now)
	var target *Word
	if bot.targetWordID != "" {
		target = findWord(active, bot.targetWordID)
	}
	if target == nil {
		bot.targetWordID = ""
		if len(active) == 0 {
			bot.nextInputAt = now.Add(120 * time.Millisecond)
			return false
		}
		target = &active[0]
		bot.targetWordID = target.ID
		bot.nextInputAt = now.Add(withBotJitter(config.reaction, bot.random))
		return false
	}
	if player.Completed[target.ID] || len(player.Typed) >= len(target.Text) {
		bot.targetWordID = ""
		bot.nextInputAt = now.Add(withBotJitter(config.reaction, bot.random))
		return false
	}

	nextKey := target.Text[len(player.Typed) : len(player.Typed)+1]
	if bot.random.Float64() > config.accuracy {
		nextKey = string(rune('a' + (int(nextKey[0]-'a')+11)%26))
	}
	player.LastInputSeq++
	_ = m.applyLetterLocked(player, nextKey, now)
	if player.Completed[target.ID] || player.Typed == "" {
		bot.targetWordID = ""
		bot.nextInputAt = now.Add(withBotJitter(config.reaction, bot.random))
	} else {
		bot.nextInputAt = now.Add(withBotJitter(config.keyDelay, bot.random))
	}
	return true
}

func withBotJitter(base time.Duration, random *rand.Rand) time.Duration {
	return time.Duration(float64(base) * (0.85 + random.Float64()*0.3))
}

func (m *Match) Snapshot(now time.Time) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advanceLocked(now)
	players := make([]PlayerState, 0, len(m.players))
	for _, player := range m.players {
		copy := *player
		copy.CompletedWordIDs = make([]string, 0, len(player.Completed))
		for wordID := range player.Completed {
			copy.CompletedWordIDs = append(copy.CompletedWordIDs, wordID)
		}
		sort.Strings(copy.CompletedWordIDs)
		copy.Completed = nil
		players = append(players, copy)
	}
	sort.Slice(players, func(i, j int) bool { return players[i].Seat < players[j].Seat })
	var startAt, endAt *time.Time
	if !m.startAt.IsZero() {
		start := m.startAt
		end := m.endAt
		startAt = &start
		endAt = &end
	}
	return Snapshot{
		ProtocolVersion: protocol.Version,
		MatchID:         m.matchID,
		RoomID:          m.roomID,
		Phase:           m.phase,
		Difficulty:      m.difficulty,
		DurationSeconds: int(m.duration.Seconds()),
		Seed:            m.seed,
		ServerTime:      now.UTC(),
		StartAt:         startAt,
		EndAt:           endAt,
		Players:         players,
		Words:           m.words,
	}
}

func (m *Match) Result(now time.Time, reason string) (protocol.MatchResult, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advanceLocked(now)
	if m.phase != PhaseFinished || m.resultDelivered {
		return protocol.MatchResult{}, false
	}
	m.resultDelivered = true
	first := m.players[m.playerBySeat[1]]
	second := m.players[m.playerBySeat[2]]
	firstOutcome, secondOutcome := "draw", "draw"
	if first.Score > second.Score {
		firstOutcome, secondOutcome = "win", "loss"
	} else if second.Score > first.Score {
		firstOutcome, secondOutcome = "loss", "win"
	}
	return protocol.MatchResult{
		MatchID:    m.matchID,
		RoomID:     m.roomID,
		Reason:     reason,
		FinishedAt: now.UTC(),
		Players: []protocol.PlayerResult{
			{PlayerID: first.PlayerID, Seat: first.Seat, Score: first.Score, Outcome: firstOutcome},
			{PlayerID: second.PlayerID, Seat: second.Seat, Score: second.Score, Outcome: secondOutcome},
		},
	}, true
}

func (m *Match) Phase() Phase {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.phase
}

func (m *Match) applyLetterLocked(player *PlayerState, letter string, now time.Time) error {
	nextTyped := player.Typed + letter
	active := m.activeWordsLocked(player, now)
	if player.LockedWordID != "" {
		target := findWord(active, player.LockedWordID)
		if target == nil || !strings.HasPrefix(target.Text, nextTyped) {
			m.registerMistakeLocked(player)
			return nil
		}
		player.Typed = nextTyped
		if nextTyped == target.Text {
			m.completeWordLocked(player, *target)
		}
		return nil
	}

	candidates := prefixCandidates(active, nextTyped)
	if len(candidates) == 0 {
		m.registerMistakeLocked(player)
		return nil
	}
	player.Typed = nextTyped
	for _, candidate := range candidates {
		if candidate.Text == nextTyped {
			m.completeWordLocked(player, candidate)
			return nil
		}
	}
	if len(candidates) == 1 {
		player.LockedWordID = candidates[0].ID
	}
	return nil
}

func (m *Match) completeWordLocked(player *PlayerState, word Word) {
	if player.Completed[word.ID] {
		return
	}
	player.Completed[word.ID] = true
	player.Combo++
	player.Hits++
	player.BestCombo = max(player.BestCombo, player.Combo)
	player.Score += word.Points + min(player.Combo-1, 10)*10
	player.Typed = ""
	player.LockedWordID = ""
}

func (m *Match) registerMistakeLocked(player *PlayerState) {
	player.Combo = 0
	player.Mistakes++
	player.Typed = ""
	player.LockedWordID = ""
}

func (m *Match) expireTargetLocked(player *PlayerState, now time.Time) {
	if player.LockedWordID == "" && player.Typed == "" {
		return
	}
	active := m.activeWordsLocked(player, now)
	if player.LockedWordID != "" && findWord(active, player.LockedWordID) == nil {
		m.registerMistakeLocked(player)
		return
	}
	if player.LockedWordID == "" && len(prefixCandidates(active, player.Typed)) == 0 {
		m.registerMistakeLocked(player)
	}
}

func (m *Match) reconcileLockLocked(player *PlayerState, now time.Time) {
	if player.Typed == "" {
		player.LockedWordID = ""
		return
	}
	candidates := prefixCandidates(m.activeWordsLocked(player, now), player.Typed)
	if len(candidates) == 1 {
		player.LockedWordID = candidates[0].ID
	} else {
		player.LockedWordID = ""
	}
}

func (m *Match) activeWordsLocked(player *PlayerState, now time.Time) []Word {
	if m.startAt.IsZero() {
		return nil
	}
	elapsed := now.Sub(m.startAt).Milliseconds()
	result := make([]Word, 0)
	for _, word := range m.words[player.Seat] {
		if player.Completed[word.ID] || elapsed < word.SpawnMS || elapsed > word.ExpiresMS {
			continue
		}
		result = append(result, word)
	}
	return result
}

func (m *Match) advanceLocked(now time.Time) {
	if m.phase == PhaseCountdown && !now.Before(m.startAt) {
		m.phase = PhasePlaying
	}
	if (m.phase == PhaseCountdown || m.phase == PhasePlaying) && !m.endAt.IsZero() && !now.Before(m.endAt) {
		m.phase = PhaseFinished
	}
}

func findWord(words []Word, id string) *Word {
	for index := range words {
		if words[index].ID == id {
			return &words[index]
		}
	}
	return nil
}

func prefixCandidates(words []Word, prefix string) []Word {
	if prefix == "" {
		return nil
	}
	result := make([]Word, 0)
	for _, word := range words {
		if strings.HasPrefix(word.Text, prefix) {
			result = append(result, word)
		}
	}
	return result
}

type difficultyConfig struct {
	spawnMS    int64
	lifetimeMS int64
	gravity    float64
	minPower   float64
	maxPower   float64
	basePoints int
	weights    [3]float64
}

func buildSchedule(bank WordBank, difficulty string, duration time.Duration, seed int64, seat int) []Word {
	config := map[string]difficultyConfig{
		"easy":   {spawnMS: 1650, lifetimeMS: 9000, gravity: 8.2, minPower: 32, maxPower: 38, basePoints: 80, weights: [3]float64{0.65, 0.30, 0.05}},
		"normal": {spawnMS: 1280, lifetimeMS: 8000, gravity: 10.8, minPower: 36, maxPower: 44, basePoints: 100, weights: [3]float64{0.25, 0.55, 0.20}},
		"hard":   {spawnMS: 900, lifetimeMS: 7000, gravity: 14, minPower: 40, maxPower: 48, basePoints: 130, weights: [3]float64{0.08, 0.27, 0.65}},
	}[difficulty]
	random := rand.New(rand.NewSource(seed))
	count := int(math.Ceil(float64(duration.Milliseconds())/float64(config.spawnMS))) + 2
	result := make([]Word, 0, count)
	for index := 0; index < count; index++ {
		spawn := int64(max(index-2, 0)) * config.spawnMS
		if index < 3 {
			spawn = int64(index) * 260
		}
		if spawn > duration.Milliseconds() {
			break
		}
		pool := weightedPool(bank, config.weights, random.Float64())
		text := pool[random.Intn(len(pool))]
		bonus := random.Float64() < 0.13
		lane := random.Intn(3)
		x := 22 + random.Float64()*56
		vx := -5 + random.Float64()*10
		if lane == 1 {
			x = 7 + random.Float64()*18
			vx = 7 + random.Float64()*7
		} else if lane == 2 {
			x = 75 + random.Float64()*18
			vx = -14 + random.Float64()*7
		}
		points := config.basePoints
		if bonus {
			points *= 2
		}
		result = append(result, Word{
			ID:        fmt.Sprintf("w_%d_%d", seat, index+1),
			Text:      text,
			SpawnMS:   spawn,
			ExpiresMS: spawn + config.lifetimeMS,
			X:         x,
			Y:         101 + random.Float64()*3,
			VX:        vx,
			VY:        -(config.minPower + random.Float64()*(config.maxPower-config.minPower)),
			Gravity:   config.gravity,
			Points:    points,
			Bonus:     bonus,
		})
	}
	return result
}

func weightedPool(bank WordBank, weights [3]float64, roll float64) []string {
	if roll < weights[0] {
		return bank.Short
	}
	if roll < weights[0]+weights[1] {
		return bank.Medium
	}
	return bank.Long
}

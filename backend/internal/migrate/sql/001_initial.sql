CREATE TABLE IF NOT EXISTS players (
    id text PRIMARY KEY,
    username text NOT NULL,
    username_normalized text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    display_name text NOT NULL,
    rating integer NOT NULL DEFAULT 1000,
    status text NOT NULL DEFAULT 'active',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (status IN ('active', 'disabled'))
);

CREATE INDEX IF NOT EXISTS players_rating_idx ON players (rating);

CREATE TABLE IF NOT EXISTS matches (
    id text PRIMARY KEY,
    room_id text NOT NULL UNIQUE,
    region text NOT NULL,
    mode text NOT NULL,
    difficulty text NOT NULL,
    duration_seconds integer NOT NULL,
    status text NOT NULL DEFAULT 'allocated',
    result jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK (status IN ('allocated', 'playing', 'finished', 'aborted'))
);

CREATE TABLE IF NOT EXISTS match_players (
    match_id text NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    player_id text NOT NULL REFERENCES players(id),
    seat smallint NOT NULL,
    score integer NOT NULL DEFAULT 0,
    outcome text,
    PRIMARY KEY (match_id, player_id),
    UNIQUE (match_id, seat),
    CHECK (seat IN (1, 2))
);

CREATE INDEX IF NOT EXISTS match_players_player_idx ON match_players (player_id, match_id);

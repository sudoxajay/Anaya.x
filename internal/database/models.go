package database

import "time"

// LoopMode defines repeat behavior for a group chat's music queue.
type LoopMode string

const (
	LoopOff   LoopMode = "off"
	LoopTrack LoopMode = "track"
	LoopQueue LoopMode = "queue"
)

// User represents a Telegram user tracked in MongoDB.
type User struct {
	UserID    int64     `bson:"user_id"`
	Username  string    `bson:"username,omitempty"`
	FirstName string    `bson:"first_name,omitempty"`
	Language  string    `bson:"language,omitempty"`
	FirstSeen time.Time `bson:"first_seen"`
	LastSeen  time.Time `bson:"last_seen"`
}

// ChatSettings stores persistent per-group music and moderation configuration.
type ChatSettings struct {
	ChatID         int64     `bson:"chat_id"`
	Title          string    `bson:"title,omitempty"`
	Language       string    `bson:"language"`
	PlayMode       string    `bson:"play_mode"` // "everyone" | "admins"
	PlayType       string    `bson:"play_type"` // "everyone" | "admins"
	LoopMode       LoopMode  `bson:"loop_mode"` // "off" | "track" | "queue"
	Autoplay       bool      `bson:"autoplay"`
	CPlayChannelID int64     `bson:"cplay_channel_id,omitempty"`
	LogEnabled     bool      `bson:"log_enabled"`
	CreatedAt      time.Time `bson:"created_at"`
	UpdatedAt      time.Time `bson:"updated_at"`
}

// AuthUser grants non-admin playback control permission in a specific chat.
type AuthUser struct {
	ChatID  int64     `bson:"chat_id"`
	UserID  int64     `bson:"user_id"`
	AddedBy int64     `bson:"added_by"`
	AddedAt time.Time `bson:"added_at"`
}

// BlacklistedChat represents a chat blocked from using the bot.
type BlacklistedChat struct {
	ChatID  int64     `bson:"chat_id"`
	Reason  string    `bson:"reason,omitempty"`
	AddedBy int64     `bson:"added_by"`
	AddedAt time.Time `bson:"added_at"`
}

// BlacklistedUser represents a user locally blocked from bot commands.
type BlacklistedUser struct {
	UserID  int64     `bson:"user_id"`
	Reason  string    `bson:"reason,omitempty"`
	AddedBy int64     `bson:"added_by"`
	AddedAt time.Time `bson:"added_at"`
}

// GBannedUser represents a globally banned user.
type GBannedUser struct {
	UserID   int64     `bson:"user_id"`
	Reason   string    `bson:"reason,omitempty"`
	BannedBy int64     `bson:"banned_by"`
	BannedAt time.Time `bson:"banned_at"`
}

// SudoUser represents a dynamically promoted sudo user.
type SudoUser struct {
	UserID  int64     `bson:"user_id"`
	AddedBy int64     `bson:"added_by"`
	AddedAt time.Time `bson:"added_at"`
}

// PlayRecord stores song play history for analytics and autoplay recommendations.
type PlayRecord struct {
	ChatID      int64     `bson:"chat_id"`
	UserID      int64     `bson:"user_id"`
	VideoID     string    `bson:"video_id"`
	Title       string    `bson:"title"`
	Artist      string    `bson:"artist,omitempty"`
	DurationSec int       `bson:"duration_sec"`
	Source      string    `bson:"source"` // "ritesh" | "yuki"
	PlayedAt    time.Time `bson:"played_at"`
}

// Stats aggregates persistent database counts.
type Stats struct {
	Users            int64
	Chats            int64
	TotalPlays       int64
	GBannedUsers     int64
	BlacklistedChats int64
	BlacklistedUsers int64
}

package middleware

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/config"
	"anayamusic/internal/database"
)

type boolTTL struct {
	val       bool
	expiresAt time.Time
}

type chatUserKey struct {
	chatID int64
	userID int64
}

// Guard handles user/chat authorization, blacklists, global bans, and MongoDB tracking
// with short-lived in-memory TTL caches so playback commands execute without DB roundtrip stalls.
type Guard struct {
	cfg    *config.Config
	db     *database.Store
	logger *slog.Logger

	mu         sync.RWMutex
	sudoCache  map[int64]boolTTL
	guardUsers map[int64]guardUserState
	guardChats map[int64]boolTTL
	adminCache map[chatUserKey]boolTTL
	seenUsers  map[int64]time.Time
	seenChats  map[int64]time.Time
}

type guardUserState struct {
	reason    string
	allowed   bool
	expiresAt time.Time
}

const (
	guardCheckTTL = 30 * time.Second
	guardTrackTTL = 5 * time.Minute
)

// NewGuard creates a middleware guard.
func NewGuard(cfg *config.Config, db *database.Store, logger *slog.Logger) *Guard {
	return &Guard{
		cfg:        cfg,
		db:         db,
		logger:     logger,
		sudoCache:  make(map[int64]boolTTL),
		guardUsers: make(map[int64]guardUserState),
		guardChats: make(map[int64]boolTTL),
		adminCache: make(map[chatUserKey]boolTTL),
		seenUsers:  make(map[int64]time.Time),
		seenChats:  make(map[int64]time.Time),
	}
}

// IsOwner reports whether userID is the bot owner.
func (g *Guard) IsOwner(userID int64) bool {
	return g.cfg.IsOwner(userID)
}

// IsSudo reports whether userID has owner or sudo privileges (.env or MongoDB).
func (g *Guard) IsSudo(ctx context.Context, userID int64) bool {
	if g.cfg.IsStaticSudo(userID) {
		return true
	}
	if g.db == nil {
		return false
	}
	now := time.Now()
	g.mu.RLock()
	if ent, ok := g.sudoCache[userID]; ok && now.Before(ent.expiresAt) {
		g.mu.RUnlock()
		return ent.val
	}
	g.mu.RUnlock()

	ok, err := g.db.IsSudo(ctx, userID)
	if err != nil {
		g.logger.Warn("failed checking dynamic sudo", "user_id", userID, "error", err)
		return false
	}
	g.mu.Lock()
	if len(g.sudoCache) > 512 {
		g.sudoCache = make(map[int64]boolTTL)
	}
	g.sudoCache[userID] = boolTTL{val: ok, expiresAt: now.Add(guardCheckTTL)}
	g.mu.Unlock()
	return ok
}

// CanControlPlayback checks whether userID can control playback in chatID
// (owner/sudo, group admin/creator, or MongoDB auth_users).
func (g *Guard) CanControlPlayback(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) (bool, error) {
	if chatID > 0 {
		return true, nil
	}
	now := time.Now()
	key := chatUserKey{chatID: chatID, userID: userID}
	g.mu.RLock()
	if ent, ok := g.adminCache[key]; ok && now.Before(ent.expiresAt) {
		g.mu.RUnlock()
		return ent.val, nil
	}
	g.mu.RUnlock()

	dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if g.IsSudo(dbCtx, userID) {
		return true, nil
	}
	if g.db != nil {
		if isAuth, err := g.db.IsAuthUser(dbCtx, chatID, userID); err == nil && isAuth {
			g.cacheAdmin(key, true, now)
			return true, nil
		}
	}
	allowed, err := g.IsChatAdmin(b, chatID, userID)
	if err == nil {
		g.cacheAdmin(key, allowed, now)
	}
	return allowed, err
}

func (g *Guard) cacheAdmin(key chatUserKey, val bool, now time.Time) {
	g.mu.Lock()
	if len(g.adminCache) > 1024 {
		g.adminCache = make(map[chatUserKey]boolTTL)
	}
	g.adminCache[key] = boolTTL{val: val, expiresAt: now.Add(guardCheckTTL)}
	g.mu.Unlock()
}

// IsChatAdmin checks via Telegram API if userID is an administrator or creator of chatID.
func (g *Guard) IsChatAdmin(b *gotgbot.Bot, chatID, userID int64) (bool, error) {
	if chatID > 0 {
		return true, nil
	}
	member, err := b.GetChatMember(chatID, userID, nil)
	if err != nil {
		return false, err
	}
	status := member.GetStatus()
	return slices.Contains([]string{"creator", "administrator"}, status), nil
}

// CheckAndTrack enforces gbans/blacklists and debounced async recording of users and chats in MongoDB.
// Returns (allowed, reason).
func (g *Guard) CheckAndTrack(ctx context.Context, extCtx *ext.Context) (bool, string) {
	if g.db == nil {
		return true, ""
	}

	now := time.Now()
	user := extCtx.EffectiveUser
	chat := extCtx.EffectiveChat

	if user != nil && g.shouldTrackUser(user.Id, now) {
		go func(id int64, uname, fname string) {
			if err := g.db.UpsertUser(context.Background(), id, uname, fname); err != nil {
				g.logger.Debug("upsert user failed", "user_id", id, "error", err)
			}
		}(user.Id, user.Username, user.FirstName)
	}

	if chat != nil && chat.Id < 0 && g.shouldTrackChat(chat.Id, now) {
		go func(id int64, title string) {
			if _, err := g.db.GetOrCreateChat(context.Background(), id, title, g.cfg.AutoplayDefault); err != nil {
				g.logger.Debug("upsert chat failed", "chat_id", id, "error", err)
			}
		}(chat.Id, chat.Title)
	}

	dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if user != nil && g.IsSudo(dbCtx, user.Id) {
		return true, ""
	}

	if user != nil {
		g.mu.RLock()
		ent, ok := g.guardUsers[user.Id]
		g.mu.RUnlock()
		if ok && now.Before(ent.expiresAt) {
			if !ent.allowed {
				return false, ent.reason
			}
		} else {
			allowed := true
			reason := ""
			if gbanned, err := g.db.IsUserGBanned(dbCtx, user.Id); err == nil && gbanned {
				allowed = false
				reason = "You are globally banned from using this bot."
			} else if bl, err := g.db.IsUserBlacklisted(dbCtx, user.Id); err == nil && bl {
				allowed = false
				reason = "You are blacklisted from using this bot."
			}
			g.mu.Lock()
			if len(g.guardUsers) > 1024 {
				g.guardUsers = make(map[int64]guardUserState)
			}
			g.guardUsers[user.Id] = guardUserState{allowed: allowed, reason: reason, expiresAt: now.Add(guardCheckTTL)}
			g.mu.Unlock()
			if !allowed {
				return false, reason
			}
		}
	}

	if chat != nil && chat.Id < 0 {
		g.mu.RLock()
		ent, ok := g.guardChats[chat.Id]
		g.mu.RUnlock()
		if ok && now.Before(ent.expiresAt) {
			if !ent.val {
				return false, "This chat is blacklisted."
			}
		} else {
			bl, err := g.db.IsChatBlacklisted(dbCtx, chat.Id)
			allowed := err != nil || !bl
			g.mu.Lock()
			if len(g.guardChats) > 1024 {
				g.guardChats = make(map[int64]boolTTL)
			}
			g.guardChats[chat.Id] = boolTTL{val: allowed, expiresAt: now.Add(guardCheckTTL)}
			g.mu.Unlock()
			if !allowed {
				return false, "This chat is blacklisted."
			}
		}
	}

	return true, ""
}

func (g *Guard) shouldTrackUser(userID int64, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if exp, ok := g.seenUsers[userID]; ok && now.Before(exp) {
		return false
	}
	if len(g.seenUsers) > 2048 {
		g.seenUsers = make(map[int64]time.Time)
	}
	g.seenUsers[userID] = now.Add(guardTrackTTL)
	return true
}

func (g *Guard) shouldTrackChat(chatID int64, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if exp, ok := g.seenChats[chatID]; ok && now.Before(exp) {
		return false
	}
	if len(g.seenChats) > 1024 {
		g.seenChats = make(map[int64]time.Time)
	}
	g.seenChats[chatID] = now.Add(guardTrackTTL)
	return true
}

// InvalidateUser clears cached sudo/ban/auth state for userID immediately.
func (g *Guard) InvalidateUser(userID int64) {
	if g == nil || userID == 0 {
		return
	}
	g.mu.Lock()
	delete(g.sudoCache, userID)
	delete(g.guardUsers, userID)
	for k := range g.adminCache {
		if k.userID == userID {
			delete(g.adminCache, k)
		}
	}
	g.mu.Unlock()
}

// InvalidateChat clears cached blacklist/admin/auth state for chatID immediately.
func (g *Guard) InvalidateChat(chatID int64) {
	if g == nil || chatID == 0 {
		return
	}
	g.mu.Lock()
	delete(g.guardChats, chatID)
	for k := range g.adminCache {
		if k.chatID == chatID {
			delete(g.adminCache, k)
		}
	}
	g.mu.Unlock()
}

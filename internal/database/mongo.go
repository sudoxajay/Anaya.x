package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

const defaultOpTimeout = 8 * time.Second

// Store provides concurrency-safe access to all MongoDB collections.
type Store struct {
	client           *mongo.Client
	db               *mongo.Database
	logger           *slog.Logger
	users            *mongo.Collection
	chats            *mongo.Collection
	authUsers        *mongo.Collection
	blacklistedChats *mongo.Collection
	blacklistedUsers *mongo.Collection
	gbannedUsers     *mongo.Collection
	sudoUsers        *mongo.Collection
	playHistory      *mongo.Collection
}

// Connect initializes a pooled MongoDB client, verifies connectivity, and builds indexes.
func Connect(ctx context.Context, uri, dbName string, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}

	clientOpts := options.Client().
		ApplyURI(uri).
		SetMaxPoolSize(64).
		SetMinPoolSize(4).
		SetMaxConnIdleTime(5 * time.Minute).
		SetConnectTimeout(10 * time.Second).
		SetServerSelectionTimeout(10 * time.Second)

	client, err := mongo.Connect(clientOpts)
	if err != nil {
		return nil, fmt.Errorf("mongo connect: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx, readpref.Primary()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo ping: %w", err)
	}

	db := client.Database(dbName)
	s := &Store{
		client:           client,
		db:               db,
		logger:           logger,
		users:            db.Collection("users"),
		chats:            db.Collection("chats"),
		authUsers:        db.Collection("auth_users"),
		blacklistedChats: db.Collection("blacklisted_chats"),
		blacklistedUsers: db.Collection("blacklisted_users"),
		gbannedUsers:     db.Collection("gbanned_users"),
		sudoUsers:        db.Collection("sudo_users"),
		playHistory:      db.Collection("play_history"),
	}

	if err := s.ensureIndexes(ctx); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo indexes: %w", err)
	}

	logger.Info("connected to MongoDB", "database", dbName)
	return s, nil
}

// Close disconnects cleanly from MongoDB.
func (s *Store) Close(ctx context.Context) error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Disconnect(ctx)
}

// Ping checks database reachability.
func (s *Store) Ping(ctx context.Context) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	return s.client.Ping(opCtx, readpref.Primary())
}

func (s *Store) ensureIndexes(ctx context.Context) error {
	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	indexJobs := []struct {
		col    *mongo.Collection
		models []mongo.IndexModel
	}{
		{
			col: s.users,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			col: s.chats,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "chat_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			col: s.authUsers,
			models: []mongo.IndexModel{
				{
					Keys:    bson.D{{Key: "chat_id", Value: 1}, {Key: "user_id", Value: 1}},
					Options: options.Index().SetUnique(true),
				},
			},
		},
		{
			col: s.blacklistedChats,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "chat_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			col: s.blacklistedUsers,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			col: s.gbannedUsers,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			col: s.sudoUsers,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			col: s.playHistory,
			models: []mongo.IndexModel{
				{Keys: bson.D{{Key: "chat_id", Value: 1}, {Key: "played_at", Value: -1}}},
				{Keys: bson.D{{Key: "played_at", Value: -1}}},
			},
		},
	}

	for _, job := range indexJobs {
		if _, err := job.col.Indexes().CreateMany(opCtx, job.models); err != nil {
			return err
		}
	}
	return nil
}

// UpsertUser records or refreshes a Telegram user.
func (s *Store) UpsertUser(ctx context.Context, userID int64, username, firstName string) error {
	if userID <= 0 {
		return nil
	}
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()

	now := time.Now().UTC()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "username", Value: username},
			{Key: "first_name", Value: firstName},
			{Key: "last_seen", Value: now},
		}},
		{Key: "$setOnInsert", Value: bson.D{
			{Key: "user_id", Value: userID},
			{Key: "language", Value: "en"},
			{Key: "first_seen", Value: now},
		}},
	}
	_, err := s.users.UpdateOne(opCtx, bson.D{{Key: "user_id", Value: userID}}, update, options.UpdateOne().SetUpsert(true))
	return err
}

// GetUser looks up a stored Telegram user by numeric userID. Returns (nil, nil) if not found.
func (s *Store) GetUser(ctx context.Context, userID int64) (*User, error) {
	if s == nil || s.users == nil || userID <= 0 {
		return nil, nil
	}
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()

	var u User
	err := s.users.FindOne(opCtx, bson.D{{Key: "user_id", Value: userID}}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// GetOrCreateChat fetches persistent settings for a chat, creating defaults if needed.
func (s *Store) GetOrCreateChat(ctx context.Context, chatID int64, title string, defaultAutoplay bool) (*ChatSettings, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()

	now := time.Now().UTC()
	setFields := bson.D{{Key: "updated_at", Value: now}}
	if title != "" {
		setFields = append(setFields, bson.E{Key: "title", Value: title})
	}

	update := bson.D{
		{Key: "$set", Value: setFields},
		{Key: "$setOnInsert", Value: bson.D{
			{Key: "chat_id", Value: chatID},
			{Key: "language", Value: "en"},
			{Key: "play_mode", Value: "everyone"},
			{Key: "play_type", Value: "everyone"},
			{Key: "loop_mode", Value: LoopOff},
			{Key: "autoplay", Value: defaultAutoplay},
			{Key: "log_enabled", Value: true},
			{Key: "created_at", Value: now},
		}},
	}

	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)
	var out ChatSettings
	if err := s.chats.FindOneAndUpdate(opCtx, bson.D{{Key: "chat_id", Value: chatID}}, update, opts).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateChatLoop updates the loop mode for a chat.
func (s *Store) UpdateChatLoop(ctx context.Context, chatID int64, mode LoopMode) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.chats.UpdateOne(
		opCtx,
		bson.D{{Key: "chat_id", Value: chatID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "loop_mode", Value: mode}, {Key: "updated_at", Value: time.Now().UTC()}}}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// UpdateChatAutoplay updates autoplay preference for a chat.
func (s *Store) UpdateChatAutoplay(ctx context.Context, chatID int64, enabled bool) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.chats.UpdateOne(
		opCtx,
		bson.D{{Key: "chat_id", Value: chatID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "autoplay", Value: enabled}, {Key: "updated_at", Value: time.Now().UTC()}}}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// UpdateChatPlayMode updates play_mode ("everyone" or "admins") for a chat.
func (s *Store) UpdateChatPlayMode(ctx context.Context, chatID int64, mode string) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.chats.UpdateOne(
		opCtx,
		bson.D{{Key: "chat_id", Value: chatID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "play_mode", Value: mode}, {Key: "updated_at", Value: time.Now().UTC()}}}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// SetCPlayChannel links or clears a linked channel ID for /cplay.
func (s *Store) SetCPlayChannel(ctx context.Context, chatID, channelID int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.chats.UpdateOne(
		opCtx,
		bson.D{{Key: "chat_id", Value: chatID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "cplay_channel_id", Value: channelID}, {Key: "updated_at", Value: time.Now().UTC()}}}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// SetChatLogging enables or disables log reporting for a chat.
func (s *Store) SetChatLogging(ctx context.Context, chatID int64, enabled bool) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.chats.UpdateOne(
		opCtx,
		bson.D{{Key: "chat_id", Value: chatID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "log_enabled", Value: enabled}, {Key: "updated_at", Value: time.Now().UTC()}}}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// ListAllChatIDs returns all tracked chat IDs for broadcasts.
func (s *Store) ListAllChatIDs(ctx context.Context) ([]int64, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	cur, err := s.chats.Find(opCtx, bson.D{}, options.Find().SetProjection(bson.D{{Key: "chat_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)

	var ids []int64
	for cur.Next(opCtx) {
		var row struct {
			ChatID int64 `bson:"chat_id"`
		}
		if err := cur.Decode(&row); err == nil && row.ChatID != 0 {
			ids = append(ids, row.ChatID)
		}
	}
	return ids, cur.Err()
}

// ListAllUserIDs returns all tracked user IDs for broadcasts.
func (s *Store) ListAllUserIDs(ctx context.Context) ([]int64, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	cur, err := s.users.Find(opCtx, bson.D{}, options.Find().SetProjection(bson.D{{Key: "user_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)

	var ids []int64
	for cur.Next(opCtx) {
		var row struct {
			UserID int64 `bson:"user_id"`
		}
		if err := cur.Decode(&row); err == nil && row.UserID != 0 {
			ids = append(ids, row.UserID)
		}
	}
	return ids, cur.Err()
}

// AddAuthUser authorizes a user inside a specific chat.
func (s *Store) AddAuthUser(ctx context.Context, chatID, userID, addedBy int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "added_by", Value: addedBy},
			{Key: "added_at", Value: time.Now().UTC()},
		}},
		{Key: "$setOnInsert", Value: bson.D{
			{Key: "chat_id", Value: chatID},
			{Key: "user_id", Value: userID},
		}},
	}
	_, err := s.authUsers.UpdateOne(
		opCtx,
		bson.D{{Key: "chat_id", Value: chatID}, {Key: "user_id", Value: userID}},
		update,
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// RemoveAuthUser removes chat-level authorization for a user.
func (s *Store) RemoveAuthUser(ctx context.Context, chatID, userID int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.authUsers.DeleteOne(opCtx, bson.D{{Key: "chat_id", Value: chatID}, {Key: "user_id", Value: userID}})
	return err
}

// IsAuthUser checks whether userID is authorized in chatID.
func (s *Store) IsAuthUser(ctx context.Context, chatID, userID int64) (bool, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	err := s.authUsers.FindOne(opCtx, bson.D{{Key: "chat_id", Value: chatID}, {Key: "user_id", Value: userID}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

// ListAuthUsers returns authorized user IDs for a chat.
func (s *Store) ListAuthUsers(ctx context.Context, chatID int64) ([]int64, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	cur, err := s.authUsers.Find(opCtx, bson.D{{Key: "chat_id", Value: chatID}})
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)

	var users []int64
	for cur.Next(opCtx) {
		var row AuthUser
		if err := cur.Decode(&row); err == nil {
			users = append(users, row.UserID)
		}
	}
	return users, cur.Err()
}

// BlacklistChat blocks a chat from using the bot.
func (s *Store) BlacklistChat(ctx context.Context, chatID, by int64, reason string) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "reason", Value: reason},
			{Key: "added_by", Value: by},
			{Key: "added_at", Value: time.Now().UTC()},
		}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "chat_id", Value: chatID}}},
	}
	_, err := s.blacklistedChats.UpdateOne(opCtx, bson.D{{Key: "chat_id", Value: chatID}}, update, options.UpdateOne().SetUpsert(true))
	return err
}

// UnblacklistChat unblocks a chat.
func (s *Store) UnblacklistChat(ctx context.Context, chatID int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.blacklistedChats.DeleteOne(opCtx, bson.D{{Key: "chat_id", Value: chatID}})
	return err
}

// IsChatBlacklisted checks whether chatID is blacklisted.
func (s *Store) IsChatBlacklisted(ctx context.Context, chatID int64) (bool, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	err := s.blacklistedChats.FindOne(opCtx, bson.D{{Key: "chat_id", Value: chatID}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

// ListBlacklistedChats lists blacklisted chat IDs.
func (s *Store) ListBlacklistedChats(ctx context.Context) ([]BlacklistedChat, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	cur, err := s.blacklistedChats.Find(opCtx, bson.D{})
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)
	var out []BlacklistedChat
	if err := cur.All(opCtx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// BlacklistUser blocks a user locally.
func (s *Store) BlacklistUser(ctx context.Context, userID, by int64, reason string) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "reason", Value: reason},
			{Key: "added_by", Value: by},
			{Key: "added_at", Value: time.Now().UTC()},
		}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "user_id", Value: userID}}},
	}
	_, err := s.blacklistedUsers.UpdateOne(opCtx, bson.D{{Key: "user_id", Value: userID}}, update, options.UpdateOne().SetUpsert(true))
	return err
}

// UnblacklistUser unblocks a user locally.
func (s *Store) UnblacklistUser(ctx context.Context, userID int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.blacklistedUsers.DeleteOne(opCtx, bson.D{{Key: "user_id", Value: userID}})
	return err
}

// IsUserBlacklisted checks whether userID is locally blacklisted.
func (s *Store) IsUserBlacklisted(ctx context.Context, userID int64) (bool, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	err := s.blacklistedUsers.FindOne(opCtx, bson.D{{Key: "user_id", Value: userID}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

// ListBlacklistedUsers returns locally blacklisted users.
func (s *Store) ListBlacklistedUsers(ctx context.Context) ([]BlacklistedUser, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	cur, err := s.blacklistedUsers.Find(opCtx, bson.D{})
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)
	var out []BlacklistedUser
	if err := cur.All(opCtx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GBanUser globally bans a user.
func (s *Store) GBanUser(ctx context.Context, userID, by int64, reason string) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "reason", Value: reason},
			{Key: "banned_by", Value: by},
			{Key: "banned_at", Value: time.Now().UTC()},
		}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "user_id", Value: userID}}},
	}
	_, err := s.gbannedUsers.UpdateOne(opCtx, bson.D{{Key: "user_id", Value: userID}}, update, options.UpdateOne().SetUpsert(true))
	return err
}

// UnGBanUser lifts a global ban.
func (s *Store) UnGBanUser(ctx context.Context, userID int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.gbannedUsers.DeleteOne(opCtx, bson.D{{Key: "user_id", Value: userID}})
	return err
}

// IsUserGBanned checks whether userID is globally banned.
func (s *Store) IsUserGBanned(ctx context.Context, userID int64) (bool, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	err := s.gbannedUsers.FindOne(opCtx, bson.D{{Key: "user_id", Value: userID}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

// ListGBannedUsers returns all globally banned users.
func (s *Store) ListGBannedUsers(ctx context.Context) ([]GBannedUser, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	cur, err := s.gbannedUsers.Find(opCtx, bson.D{})
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)
	var out []GBannedUser
	if err := cur.All(opCtx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AddSudo promotes a user to dynamic sudo in MongoDB.
func (s *Store) AddSudo(ctx context.Context, userID, by int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: "added_by", Value: by}, {Key: "added_at", Value: time.Now().UTC()}}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "user_id", Value: userID}}},
	}
	_, err := s.sudoUsers.UpdateOne(opCtx, bson.D{{Key: "user_id", Value: userID}}, update, options.UpdateOne().SetUpsert(true))
	return err
}

// RemoveSudo revokes dynamic sudo from a user.
func (s *Store) RemoveSudo(ctx context.Context, userID int64) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	_, err := s.sudoUsers.DeleteOne(opCtx, bson.D{{Key: "user_id", Value: userID}})
	return err
}

// IsSudo checks whether userID is stored as dynamic sudo in MongoDB.
func (s *Store) IsSudo(ctx context.Context, userID int64) (bool, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	err := s.sudoUsers.FindOne(opCtx, bson.D{{Key: "user_id", Value: userID}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

// RecordPlay stores a played track event in play_history.
func (s *Store) RecordPlay(ctx context.Context, rec PlayRecord) error {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	if rec.PlayedAt.IsZero() {
		rec.PlayedAt = time.Now().UTC()
	}
	_, err := s.playHistory.InsertOne(opCtx, rec)
	return err
}

// RecentChatPlays returns recent play records for a chat (used for autoplay suggestions).
func (s *Store) RecentChatPlays(ctx context.Context, chatID int64, limit int64) ([]PlayRecord, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()
	opts := options.Find().SetSort(bson.D{{Key: "played_at", Value: -1}}).SetLimit(limit)
	cur, err := s.playHistory.Find(opCtx, bson.D{{Key: "chat_id", Value: chatID}}, opts)
	if err != nil {
		return nil, err
	}
	defer cur.Close(opCtx)
	var out []PlayRecord
	if err := cur.All(opCtx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetStats returns live aggregate counts across collections.
func (s *Store) GetStats(ctx context.Context) (Stats, error) {
	opCtx, cancel := withOpTimeout(ctx)
	defer cancel()

	var st Stats
	var err error
	if st.Users, err = s.users.CountDocuments(opCtx, bson.D{}); err != nil {
		return st, err
	}
	if st.Chats, err = s.chats.CountDocuments(opCtx, bson.D{}); err != nil {
		return st, err
	}
	if st.TotalPlays, err = s.playHistory.CountDocuments(opCtx, bson.D{}); err != nil {
		return st, err
	}
	if st.GBannedUsers, err = s.gbannedUsers.CountDocuments(opCtx, bson.D{}); err != nil {
		return st, err
	}
	if st.BlacklistedChats, err = s.blacklistedChats.CountDocuments(opCtx, bson.D{}); err != nil {
		return st, err
	}
	if st.BlacklistedUsers, err = s.blacklistedUsers.CountDocuments(opCtx, bson.D{}); err != nil {
		return st, err
	}
	return st, nil
}

func withOpTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, defaultOpTimeout)
}

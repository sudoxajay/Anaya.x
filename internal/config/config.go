package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/joho/godotenv"
)

// Config holds all runtime configuration loaded from environment variables.
type Config struct {
	BotToken         string
	APIID            int32
	APIHash          string
	AssistantSession string

	// BotNameOverride is optional. When empty, the bot dynamically uses its
	// Telegram profile FirstName returned by GetMe().
	BotNameOverride string

	OwnerID  int64
	OwnerURL string
	// OwnerName is the optional OWNER_NAME signature line shown on the /start card.
	OwnerName string
	// WebsiteURL is the optional WEBSITE_URL shown as the Website button on /start.
	WebsiteURL string
	SudoUsers  map[int64]struct{}

	SupportURL string
	UpdatesURL string
	JoinURL    string
	StartMedia string
	HelpImage  string
	// PlayerVideo (optional) replaces the YouTube thumbnail on the Now Playing card with this video (HTTPS URL or local path).
	PlayerVideo         string
	PremiumEmojiEnabled bool
	EmojiConfigPath     string

	MongoURI string
	MongoDB  string

	AnayaAPIBase   string
	AnayaAPIBackup string
	AnayaAPIKey    string

	OpenAIAPIKey  string
	OpenAIBaseURL string
	OpenAIModel   string

	FFmpegPath             string
	DownloadDir            string
	LogDir                 string
	LogLevel               slog.Level
	LogGroupID             int64
	HTTPTimeout            time.Duration
	DownloadTimeout        time.Duration
	MaxConcurrentDownloads int
	CacheTTL               time.Duration
	MaxQueueSize           int
	AutoplayDefault        bool

	mu              sync.RWMutex
	botID           int64
	botName         string
	hasTelegramName bool
	botUsername     string
}

// Load reads .env (if present) and parses configuration from environment variables.
func Load(envFiles ...string) (*Config, error) {
	if len(envFiles) > 0 {
		_ = godotenv.Load(envFiles...)
	} else {
		_ = godotenv.Load()
	}

	cfg := &Config{
		BotToken:               strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		APIHash:                strings.TrimSpace(os.Getenv("API_HASH")),
		AssistantSession:       strings.TrimSpace(os.Getenv("ASSISTANT_SESSION")),
		BotNameOverride:        strings.TrimSpace(os.Getenv("BOT_NAME")),
		OwnerURL:               normalizeTelegramURL(os.Getenv("OWNER_URL")),
		OwnerName:              strings.TrimSpace(os.Getenv("OWNER_NAME")),
		WebsiteURL:             normalizeWebURL(os.Getenv("WEBSITE_URL")),
		SudoUsers:              make(map[int64]struct{}),
		SupportURL:             normalizeTelegramURL(envString("SUPPORT_URL", "https://t.me/AnayaSupport")),
		UpdatesURL:             normalizeTelegramURL(envString("UPDATES_URL", "https://t.me/AnayaUpdates")),
		JoinURL:                normalizeTelegramURL(envString("JOIN_URL", "https://t.me/AnayaUpdates")),
		StartMedia:             envString("START_MEDIA", "assets/welcome.png"),
		HelpImage:              envString("HELP_IMAGE", "assets/help.png"),
		PlayerVideo:            strings.TrimSpace(os.Getenv("PLAYER_VIDEO")),
		PremiumEmojiEnabled:    envBool("PREMIUM_EMOJI_ENABLED", envBool("PREMIUM_EMOJI", false)),
		EmojiConfigPath:        envString("EMOJI_CONFIG_PATH", "assets/emojis.json"),
		MongoURI:               envString("MONGO_URI", "mongodb://localhost:27017"),
		MongoDB:                envString("MONGO_DB", "anayamusic"),
		AnayaAPIBase:           strings.TrimRight(normalizeWebURL(os.Getenv("ANAYA_API_BASE")), "/"),
		AnayaAPIBackup:         strings.TrimRight(normalizeWebURL(os.Getenv("ANAYA_API_BACKUP")), "/"),
		AnayaAPIKey:            strings.TrimSpace(os.Getenv("ANAYA_API_KEY")),
		OpenAIAPIKey:           strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		OpenAIBaseURL:          strings.TrimRight(envString("OPENAI_BASE_URL", "https://api.openai.com/v1"), "/"),
		OpenAIModel:            envString("OPENAI_MODEL", "gpt-4o-mini"),
		FFmpegPath:             envString("FFMPEG_PATH", "ffmpeg"),
		DownloadDir:            envString("DOWNLOAD_DIR", "downloads"),
		LogDir:                 envString("LOG_DIR", "logs"),
		LogLevel:               parseLogLevel(envString("LOG_LEVEL", "info")),
		LogGroupID:             envInt64("LOG_GROUP_ID", 0),
		HTTPTimeout:            time.Duration(envInt("HTTP_TIMEOUT_SEC", 20)) * time.Second,
		DownloadTimeout:        time.Duration(envInt("DOWNLOAD_TIMEOUT_SEC", 120)) * time.Second,
		MaxConcurrentDownloads: envInt("MAX_CONCURRENT_DOWNLOADS", 8),
		CacheTTL:               time.Duration(envInt("CACHE_TTL_MINUTES", 30)) * time.Minute,
		MaxQueueSize:           envInt("MAX_QUEUE_SIZE", 100),
		AutoplayDefault:        envBool("AUTOPLAY_DEFAULT", false),
		botName:                "ANAYA MUSIC",
	}

	apiID := envInt64("API_ID", 0)
	if apiID > 0 {
		cfg.APIID = int32(apiID)
	}
	cfg.OwnerID = envInt64("OWNER_ID", 0)
	if cfg.OwnerID > 0 {
		cfg.SudoUsers[cfg.OwnerID] = struct{}{}
	}
	for _, part := range strings.Split(os.Getenv("SUDO_USERS"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil && id > 0 {
			cfg.SudoUsers[id] = struct{}{}
		}
	}

	if cfg.MaxConcurrentDownloads < 1 {
		cfg.MaxConcurrentDownloads = 4
	}
	if cfg.MaxQueueSize < 1 {
		cfg.MaxQueueSize = 50
	}

	return cfg, nil
}

// ValidateRuntime checks critical fields required to run the live bot.
func (c *Config) ValidateRuntime() error {
	if c.BotToken == "" {
		return errors.New("BOT_TOKEN is required in .env")
	}
	if c.MongoURI == "" {
		return errors.New("MONGO_URI is required in .env")
	}
	return nil
}

// SetBotIdentity updates the dynamic bot identity retrieved from Telegram GetMe().
// Telegram's live FirstName takes precedence so each bot automatically uses its own name.
func (c *Config) SetBotIdentity(id int64, firstName, username string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.botID = id
	if name := strings.TrimSpace(firstName); name != "" {
		c.botName = name
		c.hasTelegramName = true
	} else if c.BotNameOverride != "" {
		c.botName = c.BotNameOverride
	}
	c.botUsername = strings.TrimPrefix(strings.TrimSpace(username), "@")
}

// BotID returns the Telegram bot user ID.
func (c *Config) BotID() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.botID
}

// BotName returns the dynamic bot display name fetched from Telegram GetMe()
// (falling back to BOT_NAME in .env only if Telegram did not supply a name).
func (c *Config) BotName() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.hasTelegramName && c.botName != "" {
		return c.botName
	}
	if c.BotNameOverride != "" {
		return c.BotNameOverride
	}
	if c.botName != "" {
		return c.botName
	}
	return "ANAYA MUSIC"
}

// BotUsername returns the bot's Telegram username without '@'.
func (c *Config) BotUsername() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.botUsername
}

// BotURL returns https://t.me/<username> if known, falling back to SupportURL.
func (c *Config) BotURL() string {
	u := c.BotUsername()
	if u == "" {
		return c.SupportURL
	}
	return fmt.Sprintf("https://t.me/%s", u)
}

// AddGroupURL builds the Telegram add-to-group deep link for the running bot.
func (c *Config) AddGroupURL() string {
	u := c.BotUsername()
	if u == "" {
		return c.SupportURL
	}
	return fmt.Sprintf("https://t.me/%s?startgroup=true", u)
}

// HelpDeepLinkURL returns https://t.me/<username>?start=help if known, falling back to BotURL.
func (c *Config) HelpDeepLinkURL() string {
	return c.BotDeepLink("help")
}

// BotDeepLink returns https://t.me/<username>?start=<param> if known, falling back to BotURL.
func (c *Config) BotDeepLink(startParam string) string {
	u := c.BotUsername()
	if u == "" {
		return c.BotURL()
	}
	param := strings.TrimSpace(startParam)
	if param == "" {
		return fmt.Sprintf("https://t.me/%s", u)
	}
	return fmt.Sprintf("https://t.me/%s?start=%s", u, url.QueryEscape(param))
}

// EffectiveOwnerURL returns OWNER_URL from .env if configured, or tg://user?id=<OWNER_ID>.
func (c *Config) EffectiveOwnerURL() string {
	if c.OwnerURL != "" {
		return c.OwnerURL
	}
	if c.OwnerID > 0 {
		return fmt.Sprintf("tg://user?id=%d", c.OwnerID)
	}
	return ""
}

// OwnerIDText returns the formatted numeric owner ID string (never an owner name).
func (c *Config) OwnerIDText() string {
	if c.OwnerID <= 0 {
		return "N/A"
	}
	return strconv.FormatInt(c.OwnerID, 10)
}

// IsOwner reports whether userID matches OWNER_ID.
func (c *Config) IsOwner(userID int64) bool {
	return c.OwnerID > 0 && userID == c.OwnerID
}

// IsStaticSudo reports whether userID is statically configured as owner or sudo in .env.
func (c *Config) IsStaticSudo(userID int64) bool {
	_, ok := c.SudoUsers[userID]
	return ok
}

// IsPremiumEmojiEnabled reports whether Telegram Premium custom emoji icons are enabled.
func (c *Config) IsPremiumEmojiEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.PremiumEmojiEnabled
}

// SetPremiumEmojiEnabled updates the runtime Telegram Premium custom emoji toggle.
func (c *Config) SetPremiumEmojiEnabled(enabled bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.PremiumEmojiEnabled = enabled
	c.mu.Unlock()
}

// ResolvedEmojiConfigPath returns the configured JSON path for emoji IDs (default assets/emojis.json).
func (c *Config) ResolvedEmojiConfigPath() string {
	if c != nil && strings.TrimSpace(c.EmojiConfigPath) != "" {
		return strings.TrimSpace(c.EmojiConfigPath)
	}
	return "assets/emojis.json"
}

func normalizeTelegramURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "@") {
		return "https://t.me/" + strings.TrimPrefix(v, "@")
	}
	if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "tg://") {
		return v
	}
	if strings.Contains(v, "t.me/") {
		return "https://" + strings.TrimLeft(v, "/")
	}
	return "https://t.me/" + v
}

func envString(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func envInt64(key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fallback
	}
	return v
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch raw {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// normalizeWebURL returns a valid http(s) URL for the Website button; empty stays empty.
// Unlike normalizeTelegramURL it never rewrites a bare domain into a t.me link.
func normalizeWebURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
		return v
	}
	return "https://" + strings.TrimLeft(v, "/")
}

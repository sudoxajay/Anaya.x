package keyboards

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
)

// EmojiSlot defines one UI icon slot with a clean monochrome fallback glyph
// and an optional Telegram Premium custom emoji identifier + standard fallback emoji.
type EmojiSlot struct {
	Icon        string `json:"icon"`
	EmojiID     string `json:"emoji_id"`
	Alt         string `json:"alt,omitempty"`
	Description string `json:"description,omitempty"`
}

// EmojiFile represents the external JSON configuration file storing all custom emoji IDs.
type EmojiFile struct {
	Slots map[string]EmojiSlot `json:"slots"`
}

var defaultIconSlots = map[string]EmojiSlot{
	"brand":      {Icon: "✦", Alt: "✨", Description: "Brand sparkle / welcome / extracted / stop footer"},
	"bolt":       {Icon: "⌁", Alt: "⚡", Description: "Tagline / speed / Telegram API / HD quality"},
	"music":      {Icon: "♪", Alt: "🎵", Description: "Music note / track title / playback"},
	"notes":      {Icon: "♫", Alt: "🎶", Description: "Queue / total plays / guest song card"},
	"headphones": {Icon: "◉", Alt: "🎧", Description: "Start greeting / song downloader / listening room"},
	"play":       {Icon: "▸", Alt: "▶️", Description: "Playing / stream resumed"},
	"pause":      {Icon: "❚❚", Alt: "⏸️", Description: "Paused badge / stream paused"},
	"skip":       {Icon: "‣‣", Alt: "⏭️", Description: "Skipped / queue finished"},
	"stop":       {Icon: "■", Alt: "⏹️", Description: "Playback stopped / cancelled"},
	"muted":      {Icon: "⊘", Alt: "🔇", Description: "Voice chat inactive or ended"},
	"loop":       {Icon: "↻", Alt: "🔁", Description: "Loop mode / autoplay"},
	"shuffle":    {Icon: "⇄", Alt: "🔀", Description: "Shuffle queue"},
	"seek":       {Icon: "»", Alt: "⏩", Description: "Seek forward / back"},
	"queue_add":  {Icon: "+", Alt: "➕", Description: "Added to queue"},
	"empty":      {Icon: "∅", Alt: "📭", Description: "Empty queue"},
	"search":     {Icon: "⌕", Alt: "🔍", Description: "Search query / results"},
	"time":       {Icon: "◷", Alt: "⏱️", Description: "Duration / uptime / timestamp"},
	"ping":       {Icon: "◈", Alt: "🏓", Description: "Ping latency check"},
	"stats":      {Icon: "▦", Alt: "📊", Description: "Live stats card"},
	"db":         {Icon: "❖", Alt: "🍃", Description: "MongoDB status"},
	"speaker":    {Icon: "◎", Alt: "🔊", Description: "Voice engine / active VCs"},
	"cpu":        {Icon: "▣", Alt: "💾", Description: "Goroutines / Go heap memory"},
	"users":      {Icon: "◈", Alt: "👥", Description: "Users / group tools / chat info"},
	"user":       {Icon: "•", Alt: "👤", Description: "User profile / member / requester"},
	"chat":       {Icon: "◈", Alt: "💬", Description: "Groups / chats"},
	"id":         {Icon: "#", Alt: "🆔", Description: "Telegram IDs / File ID"},
	"tag":        {Icon: "#", Alt: "🏷️", Description: "Title / payload / hashtags"},
	"name":       {Icon: "▪", Alt: "📛", Description: "Display name row"},
	"link":       {Icon: "↗", Alt: "🔗", Description: "Username / support / extract link"},
	"globe":      {Icon: "◎", Alt: "🌐", Description: "Platform / language"},
	"shield":     {Icon: "❖", Alt: "🛡️", Description: "Admin / role / permission"},
	"crown":      {Icon: "♛", Alt: "👑", Description: "Group admins / VIP / sudo"},
	"key":        {Icon: "⚿", Alt: "🔑", Description: "Authorized users"},
	"settings":   {Icon: "⚙", Alt: "🎛️", Description: "Play mode / config"},
	"ok":         {Icon: "✓", Alt: "✅", Description: "Success / online / ready"},
	"warn":       {Icon: "△", Alt: "⚠️", Description: "Warning / pending / disabled"},
	"error":      {Icon: "✕", Alt: "❌", Description: "Error / failed"},
	"ban":        {Icon: "⊘", Alt: "🚫", Description: "Blacklisted / blocked / gban / access restricted"},
	"trash":      {Icon: "✕", Alt: "🗑️", Description: "Removed auth / sudo"},
	"broom":      {Icon: "⌫", Alt: "🧹", Description: "Clear queue"},
	"reload":     {Icon: "↻", Alt: "♻️", Description: "Reload admins / config"},
	"broadcast":  {Icon: "⌁", Alt: "📢", Description: "Channel play / broadcast / tagall"},
	"logs":       {Icon: "≡", Alt: "📜", Description: "Logging / structured logs"},
	"lyrics":     {Icon: "✎", Alt: "📝", Description: "Lyrics card / usage"},
	"art":        {Icon: "▣", Alt: "🖼️", Description: "Track artwork / thumbnail"},
	"playlist":   {Icon: "◎", Alt: "📀", Description: "Playlist tracks queued"},
	"mic":        {Icon: "◈", Alt: "🎤", Description: "Artist name"},
	"ai":         {Icon: "◈", Alt: "🤖", Description: "AI GPT / bot group membership log"},
	"sticker":    {Icon: "◈", Alt: "🧩", Description: "Sticker metadata / pack"},
	"font":       {Icon: "Aa", Alt: "🔤", Description: "Stylized fonts"},
	"game":       {Icon: "✦", Alt: "🎮", Description: "Mini games / coin / fun"},
	"rocket":     {Icon: "▸", Alt: "🚀", Description: "PM start logger"},
	"gem":        {Icon: "◆", Alt: "💎", Description: "Telegram Premium indicator"},
	"wait":       {Icon: "◌", Alt: "⏳", Description: "Loading track"},
	"reply":      {Icon: "↳", Alt: "↩️", Description: "Replied user ID"},
	"hug":        {Icon: "♡", Alt: "🫂", Description: "Action /hug"},
	"pat":        {Icon: "✧", Alt: "🫶", Description: "Action /pat"},
	"slap":       {Icon: "⌁", Alt: "👋", Description: "Action /slap"},
	"kiss":       {Icon: "♥", Alt: "😘", Description: "Action /kiss"},

	// Button icon slots
	"btn_add_group": {Icon: "+", Alt: "➕", Description: "Button: Add Me in your Group"},
	"btn_room":      {Icon: "◉", Alt: "🎧", Description: "Button: Listening Room / Go VC-LESS"},
	"btn_updates":   {Icon: "⌁", Alt: "📢", Description: "Button: Updates"},
	"btn_support":   {Icon: "◈", Alt: "💬", Description: "Button: Support"},
	"btn_dev":       {Icon: "♛", Alt: "👑", Description: "Button: Developer"},
	"btn_source":    {Icon: "✦", Alt: "💻", Description: "Button: Source Code"},
	"btn_help":      {Icon: "≡", Alt: "📖", Description: "Button: Help & Commands"},
	"btn_play":      {Icon: "▷", Alt: "▶️", Description: "Button: Play / Resume"},
	"btn_pause":     {Icon: "ɪɪ", Alt: "⏸️", Description: "Button: Pause"},
	"btn_skip":      {Icon: "‣‣ɪ", Alt: "⏭️", Description: "Button: Skip"},
	"btn_stop":      {Icon: "▢", Alt: "⏹️", Description: "Button: Stop"},
	"btn_prev":      {Icon: "<", Alt: "◀️", Description: "Button: Previous"},
	"btn_next":      {Icon: ">", Alt: "▶️", Description: "Button: Next"},
	"btn_autoplay":  {Icon: "↻", Alt: "🔁", Description: "Button: Autoplay"},
	"btn_shuffle":   {Icon: "⇄", Alt: "🔀", Description: "Button: Shuffle"},
	"btn_queue":     {Icon: "♫", Alt: "🎶", Description: "Button: Queue"},
	"btn_lyrics":    {Icon: "✎", Alt: "📝", Description: "Button: Lyrics"},
	"btn_clear":     {Icon: "⌫", Alt: "🧹", Description: "Button: Clear Queue"},
	"btn_close":     {Icon: "✕", Alt: "❌", Description: "Button: Close / Exit"},
	"btn_copy":      {Icon: "▣", Alt: "📋", Description: "Button: Copy"},
	"btn_refresh":   {Icon: "↻", Alt: "🔄", Description: "Button: Refresh"},
	"btn_stats":     {Icon: "▦", Alt: "📊", Description: "Button: Live Stats"},
	"btn_ping":      {Icon: "◈", Alt: "🏓", Description: "Button: Ping"},
	"btn_profile":   {Icon: "•", Alt: "👤", Description: "Button: Profile"},
	"btn_id":        {Icon: "#", Alt: "🆔", Description: "Button: Show IDs"},
	"btn_admins":    {Icon: "♛", Alt: "🛡️", Description: "Button: Admins"},
	"btn_chatinfo":  {Icon: "◈", Alt: "💬", Description: "Button: Chat Info"},
	"btn_back":      {Icon: "←", Alt: "⬅️", Description: "Button: Back"},
	"btn_home":      {Icon: "⌂", Alt: "🏠", Description: "Button: Home"},
	"btn_share":     {Icon: "↗", Alt: "📤", Description: "Button: Share"},
	"btn_open":      {Icon: "↗", Alt: "🔗", Description: "Button: Open Link / Group"},
	"btn_download":  {Icon: "♪", Alt: "🎵", Description: "Button: Get MP3 in PM"},
}

var (
	iconMu        sync.RWMutex
	saveMu        sync.Mutex
	activeCfg     *config.Config
	iconSlots     = cloneDefaultSlots()
	emojiIDIndex  = make(map[string]EmojiSlot)
	tgEmojiTagRe  = regexp.MustCompile(`<tg-emoji\b[^>]*\bemoji-id="([^"]*)"[^>]*>(.*?)</tg-emoji>`)
	tgEmojiBareRe = regexp.MustCompile(`</?tg-emoji[^>]*>`)
)

func cloneDefaultSlots() map[string]EmojiSlot {
	out := make(map[string]EmojiSlot, len(defaultIconSlots))
	for k, v := range defaultIconSlots {
		out[k] = v
	}
	return out
}

func rebuildEmojiIDIndexLocked() {
	idx := make(map[string]EmojiSlot, len(iconSlots))
	for _, s := range iconSlots {
		if IsValidCustomEmojiID(s.EmojiID) {
			if _, exists := idx[s.EmojiID]; !exists {
				idx[s.EmojiID] = s
			}
		}
	}
	emojiIDIndex = idx
}

// IsValidCustomEmojiID validates that id is a non-empty ASCII numeric custom emoji ID.
func IsValidCustomEmojiID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
}

// InitIcons attaches cfg and loads custom emoji IDs from cfg.ResolvedEmojiConfigPath() if present.
func InitIcons(cfg *config.Config) error {
	iconMu.Lock()
	activeCfg = cfg
	iconSlots = cloneDefaultSlots()
	rebuildEmojiIDIndexLocked()
	iconMu.Unlock()

	if cfg == nil {
		return nil
	}
	path := cfg.ResolvedEmojiConfigPath()
	return LoadEmojiConfig(path)
}

// LoadEmojiConfig reads custom emoji slots from path (or relative parent paths when running subpackage tests).
// Missing files leave default monochrome icons active without returning an error.
func LoadEmojiConfig(path string) error {
	resolved, data, err := readEmojiJSON(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var parsed EmojiFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("parse emoji config %s: %w", resolved, err)
	}

	iconMu.Lock()
	defer iconMu.Unlock()
	merged := cloneDefaultSlots()
	for rawKey, entry := range parsed.Slots {
		key := normalizeSlotKey(rawKey)
		if key == "" {
			continue
		}
		base := merged[key]
		if strings.TrimSpace(entry.Icon) != "" {
			base.Icon = strings.TrimSpace(entry.Icon)
		}
		if id := strings.TrimSpace(entry.EmojiID); IsValidCustomEmojiID(id) {
			base.EmojiID = id
		} else {
			base.EmojiID = ""
		}
		if strings.TrimSpace(entry.Alt) != "" {
			base.Alt = strings.TrimSpace(entry.Alt)
		}
		if strings.TrimSpace(entry.Description) != "" {
			base.Description = strings.TrimSpace(entry.Description)
		}
		if base.Icon == "" {
			base.Icon = "•"
		}
		if base.Alt == "" {
			base.Alt = "✨"
		}
		merged[key] = base
	}
	iconSlots = merged
	rebuildEmojiIDIndexLocked()
	slog.Debug("loaded emoji config", "path", resolved, "configured_ids", countConfiguredLocked())
	return nil
}

func readEmojiJSON(path string) (string, []byte, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = "assets/emojis.json"
	}
	if data, err := os.ReadFile(path); err == nil {
		return path, data, nil
	}
	if !filepath.IsAbs(path) {
		for _, prefix := range []string{"..", filepath.Join("..", "..")} {
			cand := filepath.Join(prefix, path)
			if data, err := os.ReadFile(cand); err == nil {
				return cand, data, nil
			}
		}
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			for _, base := range []string{exeDir, filepath.Dir(exeDir)} {
				cand := filepath.Join(base, path)
				if data, openErr := os.ReadFile(cand); openErr == nil {
					return cand, data, nil
				}
			}
		}
	}
	return path, nil, os.ErrNotExist
}

// SaveEmojiConfig atomically writes the current slot registry to path.
func SaveEmojiConfig(path string) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	return saveEmojiConfigLocked(path)
}

func saveEmojiConfigLocked(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		path = "assets/emojis.json"
	}

	iconMu.RLock()
	snapshot := EmojiFile{Slots: make(map[string]EmojiSlot, len(iconSlots))}
	for k, v := range iconSlots {
		snapshot.Slots[k] = v
	}
	iconMu.RUnlock()

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	cleanupTmp := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmpFile.Write(data); err != nil {
		cleanupTmp()
		return err
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		cleanupTmp()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// SetSlotCustomEmoji updates a single slot's custom emoji ID (and optional alt emoji), then saves if path != "".
func SetSlotCustomEmoji(path, slot, emojiID, alt string) (EmojiSlot, error) {
	key := normalizeSlotKey(slot)
	emojiID = strings.TrimSpace(emojiID)
	alt = strings.TrimSpace(alt)

	if !IsKnownSlot(key) {
		return EmojiSlot{}, fmt.Errorf("unknown slot %q", slot)
	}
	if emojiID != "" && !IsValidCustomEmojiID(emojiID) {
		return EmojiSlot{}, fmt.Errorf("invalid custom emoji_id %q (must be digits only)", emojiID)
	}

	saveMu.Lock()
	defer saveMu.Unlock()

	iconMu.Lock()
	entry := iconSlots[key]
	entry.EmojiID = emojiID
	if alt != "" {
		entry.Alt = alt
	}
	if entry.Alt == "" {
		entry.Alt = "✨"
	}
	iconSlots[key] = entry
	rebuildEmojiIDIndexLocked()
	iconMu.Unlock()

	if strings.TrimSpace(path) != "" {
		if err := saveEmojiConfigLocked(path); err != nil {
			return entry, err
		}
	}
	return entry, nil
}

// ClearAllCustomEmojis resets every slot's custom emoji ID and persists to path if non-empty.
func ClearAllCustomEmojis(path string) error {
	saveMu.Lock()
	defer saveMu.Unlock()

	iconMu.Lock()
	for k, s := range iconSlots {
		s.EmojiID = ""
		iconSlots[k] = s
	}
	rebuildEmojiIDIndexLocked()
	iconMu.Unlock()

	if strings.TrimSpace(path) != "" {
		return saveEmojiConfigLocked(path)
	}
	return nil
}

// IsKnownSlot reports whether slot exists in the default icon registry.
func IsKnownSlot(slot string) bool {
	key := normalizeSlotKey(slot)
	_, ok := defaultIconSlots[key]
	return ok
}

// ListEmojiSlotKeys returns sorted slot names (text slots first, then btn_* slots).
func ListEmojiSlotKeys() []string {
	iconMu.RLock()
	keys := make([]string, 0, len(iconSlots))
	for k := range iconSlots {
		keys = append(keys, k)
	}
	iconMu.RUnlock()

	sort.Slice(keys, func(i, j int) bool {
		bi := strings.HasPrefix(keys[i], "btn_")
		bj := strings.HasPrefix(keys[j], "btn_")
		if bi != bj {
			return !bi
		}
		return keys[i] < keys[j]
	})
	return keys
}

// GetEmojiSlot returns a copy of the named slot.
func GetEmojiSlot(slot string) (EmojiSlot, bool) {
	key := normalizeSlotKey(slot)
	iconMu.RLock()
	s, ok := iconSlots[key]
	iconMu.RUnlock()
	return s, ok
}

// CountConfiguredEmojiIDs returns (configuredCount, totalCount).
func CountConfiguredEmojiIDs() (int, int) {
	iconMu.RLock()
	defer iconMu.RUnlock()
	return countConfiguredLocked(), len(iconSlots)
}

func countConfiguredLocked() int {
	n := 0
	for _, s := range iconSlots {
		if IsValidCustomEmojiID(s.EmojiID) {
			n++
		}
	}
	return n
}

func normalizeSlotKey(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func resolveConfig(cfg *config.Config) *config.Config {
	if cfg != nil {
		return cfg
	}
	iconMu.RLock()
	c := activeCfg
	iconMu.RUnlock()
	return c
}

// IsPremiumEmojiActive reports whether Telegram Premium custom emoji rendering is enabled for cfg.
func IsPremiumEmojiActive(cfg *config.Config) bool {
	c := resolveConfig(cfg)
	return c != nil && c.IsPremiumEmojiEnabled()
}

// IconText returns the clean monochrome icon glyph for plain-text contexts (toasts, alerts, button labels).
func IconText(_ *config.Config, slot string) string {
	key := normalizeSlotKey(slot)
	iconMu.RLock()
	s, ok := iconSlots[key]
	iconMu.RUnlock()
	if !ok || strings.TrimSpace(s.Icon) == "" {
		return "•"
	}
	return s.Icon
}

// IconHTML returns <tg-emoji emoji-id="...">alt</tg-emoji> when Premium Emoji is enabled and the slot has an ID,
// or the escaped monochrome icon glyph otherwise.
func IconHTML(cfg *config.Config, slot string) string {
	key := normalizeSlotKey(slot)
	iconMu.RLock()
	s, ok := iconSlots[key]
	iconMu.RUnlock()
	if !ok {
		return "•"
	}
	if IsPremiumEmojiActive(cfg) && IsValidCustomEmojiID(s.EmojiID) {
		alt := strings.TrimSpace(s.Alt)
		if alt == "" {
			alt = "✨"
		}
		return fmt.Sprintf(`<tg-emoji emoji-id="%s">%s</tg-emoji>`, s.EmojiID, EscapeHTML(alt))
	}
	if strings.TrimSpace(s.Icon) == "" {
		return "•"
	}
	return EscapeHTML(s.Icon)
}

// FormatIconHeading combines a safe icon HTML prefix with an HTML-escaped heading title.
func FormatIconHeading(cfg *config.Config, slot, plainTitle string) string {
	icon := IconHTML(cfg, slot)
	if strings.TrimSpace(plainTitle) == "" {
		return icon
	}
	if icon == "" {
		return EscapeHTML(plainTitle)
	}
	return icon + " " + EscapeHTML(plainTitle)
}

// ButtonIconID returns the custom emoji ID for a button slot when Premium Emoji is enabled, or "".
func ButtonIconID(cfg *config.Config, slot string) string {
	if !IsPremiumEmojiActive(cfg) {
		return ""
	}
	key := normalizeSlotKey(slot)
	iconMu.RLock()
	s, ok := iconSlots[key]
	iconMu.RUnlock()
	if !ok || !IsValidCustomEmojiID(s.EmojiID) {
		return ""
	}
	return s.EmojiID
}

// ButtonLabel returns plain label when a custom button icon is active, or "icon label" in monochrome mode.
func ButtonLabel(cfg *config.Config, btnSlot, fallbackIconSlot, label string) string {
	if ButtonIconID(cfg, btnSlot) != "" || fallbackIconSlot == "" {
		return label
	}
	return IconText(cfg, fallbackIconSlot) + " " + label
}

// LookupAltByEmojiID returns the standard fallback Unicode emoji associated with emojiID (default "✨").
func LookupAltByEmojiID(emojiID string) string {
	iconMu.RLock()
	s, ok := emojiIDIndex[strings.TrimSpace(emojiID)]
	iconMu.RUnlock()
	if ok && strings.TrimSpace(s.Alt) != "" {
		return strings.TrimSpace(s.Alt)
	}
	return "✨"
}

// LookupIconByEmojiID returns the monochrome icon associated with emojiID if known.
func LookupIconByEmojiID(emojiID string) (string, bool) {
	iconMu.RLock()
	s, ok := emojiIDIndex[strings.TrimSpace(emojiID)]
	iconMu.RUnlock()
	if ok && strings.TrimSpace(s.Icon) != "" {
		return s.Icon, true
	}
	return "", false
}

// ContainsCustomEmojiHTML reports whether htmlStr contains <tg-emoji> tags.
func ContainsCustomEmojiHTML(htmlStr string) bool {
	return strings.Contains(htmlStr, "<tg-emoji")
}

// MarkupHasCustomEmojiIcons reports whether any button in markup specifies IconCustomEmojiId.
func MarkupHasCustomEmojiIcons(markup gotgbot.InlineKeyboardMarkup) bool {
	for _, row := range markup.InlineKeyboard {
		for _, btn := range row {
			if btn.IconCustomEmojiId != "" {
				return true
			}
		}
	}
	return false
}

// StripCustomEmojiHTML replaces <tg-emoji emoji-id="...">alt</tg-emoji> tags with their monochrome icon
// (if known for that ID) or inner fallback text so RichMessages recover cleanly if custom emojis fail.
func StripCustomEmojiHTML(raw string) string {
	if !ContainsCustomEmojiHTML(raw) {
		return raw
	}
	out := tgEmojiTagRe.ReplaceAllStringFunc(raw, func(match string) string {
		parts := tgEmojiTagRe.FindStringSubmatch(match)
		if len(parts) == 3 {
			if mono, ok := LookupIconByEmojiID(parts[1]); ok {
				return EscapeHTML(mono)
			}
			return parts[2]
		}
		return ""
	})
	return tgEmojiBareRe.ReplaceAllString(out, "")
}

// StripButtonCustomEmojiIDs clones markup with IconCustomEmojiId cleared on every button.
func StripButtonCustomEmojiIDs(markup gotgbot.InlineKeyboardMarkup) gotgbot.InlineKeyboardMarkup {
	if len(markup.InlineKeyboard) == 0 {
		return markup
	}
	rows := make([][]gotgbot.InlineKeyboardButton, len(markup.InlineKeyboard))
	for i, row := range markup.InlineKeyboard {
		newRow := make([]gotgbot.InlineKeyboardButton, len(row))
		copy(newRow, row)
		for j := range newRow {
			newRow[j].IconCustomEmojiId = ""
		}
		rows[i] = newRow
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// IsCustomEmojiError reports whether err indicates Telegram rejected custom emoji IDs or entities.
func IsCustomEmojiError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "custom_emoji") ||
		strings.Contains(low, "custom emoji") ||
		strings.Contains(low, "emoji_id") ||
		strings.Contains(low, "document_invalid") ||
		strings.Contains(low, "sticker_document_invalid")
}

// ShouldFallbackCustomEmoji reports whether err indicates Telegram rejected custom emojis
// (either directly via custom emoji errors or via HTML entity parse errors when html contains <tg-emoji>).
func ShouldFallbackCustomEmoji(err error, html string) bool {
	if err == nil {
		return false
	}
	if IsCustomEmojiError(err) {
		return true
	}
	return ContainsCustomEmojiHTML(html) && strings.Contains(strings.ToLower(err.Error()), "parse entities")
}

// isIconOnlyButtonText reports whether label is purely a symbol/control icon without words.
func isIconOnlyButtonText(label string) bool {
	switch strings.TrimSpace(label) {
	case "▷", "ɪɪ", "‣‣ɪ", "▢", "▶", "⏸", "⏭", "⏹", "|◁", "▷|", "|◀", "▶|", "< •", "• >":
		return true
	default:
		return false
	}
}

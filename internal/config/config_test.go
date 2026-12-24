package config

import (
	"testing"
)

func TestDynamicBotIdentityAndOwnerID(t *testing.T) {
	t.Setenv("BOT_TOKEN", "test-token")
	t.Setenv("OWNER_ID", "987654321")
	t.Setenv("BOT_NAME", "")
	t.Setenv("OWNER_URL", "")
	t.Setenv("SUPPORT_URL", "https://t.me/TestSupport")
	t.Setenv("UPDATES_URL", "https://t.me/TestUpdates")
	t.Setenv("JOIN_URL", "https://t.me/TestJoin")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	cfg.SetBotIdentity(555, "Anaya Live", "AnayaMusicBot")
	if got := cfg.BotName(); got != "Anaya Live" {
		t.Fatalf("expected dynamic bot name %q, got %q", "Anaya Live", got)
	}
	if got := cfg.BotUsername(); got != "AnayaMusicBot" {
		t.Fatalf("expected bot username AnayaMusicBot, got %q", got)
	}
	if got := cfg.OwnerIDText(); got != "987654321" {
		t.Fatalf("expected OwnerIDText 987654321, got %q", got)
	}
	if got := cfg.EffectiveOwnerURL(); got != "tg://user?id=987654321" {
		t.Fatalf("expected EffectiveOwnerURL tg://user?id=987654321, got %q", got)
	}
	if !cfg.IsOwner(987654321) || !cfg.IsStaticSudo(987654321) {
		t.Fatal("expected owner to be both owner and static sudo")
	}

	// Even if BOT_NAME is set in .env, Telegram GetMe() FirstName takes precedence.
	t.Setenv("BOT_NAME", "OldEnvName")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load with BOT_NAME failed: %v", err)
	}
	cfg2.SetBotIdentity(556, "New Live Bot", "NewLiveBot")
	if got := cfg2.BotName(); got != "New Live Bot" {
		t.Fatalf("expected Telegram FirstName to win over BOT_NAME, got %q", got)
	}
}

func TestAnayaAPIConfigDefaultsAndNormalization(t *testing.T) {
	t.Setenv("BOT_TOKEN", "test-token")
	t.Setenv("ANAYA_API_BASE", "")
	t.Setenv("ANAYA_API_BACKUP", "")
	t.Setenv("ANAYA_API_KEY", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.AnayaAPIBase != "" || cfg.AnayaAPIBackup != "" || cfg.AnayaAPIKey != "" {
		t.Fatalf("expected blank default ANAYA API config vars, got base=%q backup=%q key=%q",
			cfg.AnayaAPIBase, cfg.AnayaAPIBackup, cfg.AnayaAPIKey)
	}

	t.Setenv("ANAYA_API_BASE", "anaya-api.example.com/")
	t.Setenv("ANAYA_API_BACKUP", "https://backup-anaya.example.com/")
	t.Setenv("ANAYA_API_KEY", "  anayaapi_test_123  ")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load with ANAYA API env failed: %v", err)
	}
	if cfg2.AnayaAPIBase != "https://anaya-api.example.com" {
		t.Fatalf("unexpected AnayaAPIBase: %q", cfg2.AnayaAPIBase)
	}
	if cfg2.AnayaAPIBackup != "https://backup-anaya.example.com" {
		t.Fatalf("unexpected AnayaAPIBackup: %q", cfg2.AnayaAPIBackup)
	}
	if cfg2.AnayaAPIKey != "anayaapi_test_123" {
		t.Fatalf("unexpected AnayaAPIKey: %q", cfg2.AnayaAPIKey)
	}
}

func TestPremiumEmojiConfigDefaultsAndToggle(t *testing.T) {
	t.Setenv("BOT_TOKEN", "test-token")
	t.Setenv("PREMIUM_EMOJI_ENABLED", "")
	t.Setenv("PREMIUM_EMOJI", "")
	t.Setenv("EMOJI_CONFIG_PATH", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.IsPremiumEmojiEnabled() {
		t.Fatal("expected PremiumEmojiEnabled default false")
	}
	if cfg.ResolvedEmojiConfigPath() != "assets/emojis.json" {
		t.Fatalf("unexpected default EmojiConfigPath: %q", cfg.ResolvedEmojiConfigPath())
	}

	cfg.SetPremiumEmojiEnabled(true)
	if !cfg.IsPremiumEmojiEnabled() {
		t.Fatal("expected IsPremiumEmojiEnabled true after SetPremiumEmojiEnabled(true)")
	}

	t.Setenv("PREMIUM_EMOJI_ENABLED", "true")
	t.Setenv("EMOJI_CONFIG_PATH", "custom/emojis.json")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load with premium emoji env failed: %v", err)
	}
	if !cfg2.IsPremiumEmojiEnabled() || cfg2.ResolvedEmojiConfigPath() != "custom/emojis.json" {
		t.Fatalf("unexpected premium emoji config: enabled=%v path=%q", cfg2.IsPremiumEmojiEnabled(), cfg2.ResolvedEmojiConfigPath())
	}
}

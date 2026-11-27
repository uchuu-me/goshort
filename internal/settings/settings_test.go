package settings_test

import (
	"context"
	"testing"

	"github.com/anIcedAntFA/goshort/internal/settings"
	"github.com/anIcedAntFA/goshort/internal/storage"
)

func newSettingsService(t *testing.T) (*settings.Service, *storage.SQLiteStorage) {
	t.Helper()
	store, err := storage.NewSQLiteStorage(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("NewSQLiteStorage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := settings.New(context.Background(), store, settings.Defaults())
	if err != nil {
		t.Fatalf("settings.New: %v", err)
	}
	return svc, store
}

func TestDefaults(t *testing.T) {
	t.Parallel()
	svc, _ := newSettingsService(t)
	v := svc.Get()

	if v.RegistrationEnabled {
		t.Error("registration must be disabled by default")
	}
	if !v.LinkPreviewsEnabled {
		t.Error("link previews must be enabled by default")
	}
	if v.DefaultRedirectStatus != 302 {
		t.Errorf("default redirect = %d, want 302", v.DefaultRedirectStatus)
	}
	if v.Language != "ru" {
		t.Errorf("language = %q, want ru", v.Language)
	}
}

func TestSaveAndReload(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, store := newSettingsService(t)

	next := svc.Get()
	next.RegistrationEnabled = true
	next.LinkPreviewsEnabled = false
	next.DefaultRedirectStatus = 301
	next.DefaultExpiry = "30d"
	if err := svc.Save(ctx, next); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := settings.New(ctx, store, settings.Defaults())
	if err != nil {
		t.Fatalf("settings.New reload: %v", err)
	}
	got := reloaded.Get()
	if !got.RegistrationEnabled || got.LinkPreviewsEnabled {
		t.Errorf("toggles not persisted: %+v", got)
	}
	if got.DefaultRedirectStatus != 301 || got.DefaultExpiry != "30d" {
		t.Errorf("values not persisted: %+v", got)
	}
}

func TestSaveRejectsInvalidValues(t *testing.T) {
	t.Parallel()
	svc, _ := newSettingsService(t)
	v := svc.Get()

	v.DefaultRedirectStatus = 200
	if err := svc.Save(context.Background(), v); err == nil {
		t.Error("expected error for invalid redirect status")
	}

	v = svc.Get()
	v.DefaultExpiry = "forever"
	if err := svc.Save(context.Background(), v); err == nil {
		t.Error("expected error for invalid expiry")
	}
}

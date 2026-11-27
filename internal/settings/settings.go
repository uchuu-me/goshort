// Package settings stores admin-editable runtime settings in the database.
// Values are cached in memory and read on each request where relevant.
package settings

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/anIcedAntFA/goshort/internal/shortener"
)

// Setting keys persisted in the settings table.
const (
	KeyRegistrationEnabled   = "registration_enabled"
	KeyLinkPreviewsEnabled   = "link_previews_enabled"
	KeyDefaultRedirectStatus = "default_redirect_status"
	KeyDefaultExpiry         = "default_expiry"
	KeyLanguage              = "language"
	KeySiteName              = "site_name"
)

// Values is the typed snapshot of all runtime settings.
type Values struct {
	RegistrationEnabled   bool
	LinkPreviewsEnabled   bool
	DefaultRedirectStatus int
	DefaultExpiry         string
	Language              string
	SiteName              string
}

// Defaults returns the shipped defaults: registration off, link previews on,
// 302 redirects, no expiry, Russian UI.
func Defaults() Values {
	return Values{
		RegistrationEnabled:   false,
		LinkPreviewsEnabled:   true,
		DefaultRedirectStatus: shortener.DefaultRedirectStatus,
		DefaultExpiry:         "0",
		Language:              "ru",
		SiteName:              "GoShort",
	}
}

// Store is the persistence contract implemented by storage.SQLiteStorage.
type Store interface {
	LoadSettings(ctx context.Context) (map[string]string, error)
	SaveSetting(ctx context.Context, key, value string) error
}

// Service keeps a concurrency-safe in-memory copy of settings.
type Service struct {
	store Store

	mu     sync.RWMutex
	values Values
}

// New loads settings, applies missing defaults, and persists them.
func New(ctx context.Context, store Store, defaults Values) (*Service, error) {
	defaults = normalise(defaults)

	raw, err := store.LoadSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}

	values, merged := merge(defaults, raw)
	svc := &Service{store: store, values: values}

	for key, value := range merged {
		if _, exists := raw[key]; exists {
			continue
		}
		if err := store.SaveSetting(ctx, key, value); err != nil {
			return nil, fmt.Errorf("seed setting %s: %w", key, err)
		}
	}

	return svc, nil
}

// Get returns the current snapshot.
func (s *Service) Get() Values {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.values
}

// RegistrationEnabled reports whether self-registration is allowed.
func (s *Service) RegistrationEnabled() bool { return s.Get().RegistrationEnabled }

// LinkPreviewsEnabled reports whether link previews are fetched on create.
func (s *Service) LinkPreviewsEnabled() bool { return s.Get().LinkPreviewsEnabled }

// DefaultRedirectStatus returns the configured default redirect code.
func (s *Service) DefaultRedirectStatus() int { return s.Get().DefaultRedirectStatus }

// DefaultExpiry returns the configured default expiry duration (or "0").
func (s *Service) DefaultExpiry() string { return s.Get().DefaultExpiry }

// Save validates and persists a full settings snapshot.
func (s *Service) Save(ctx context.Context, next Values) error {
	next = normalise(next)
	if err := validate(next); err != nil {
		return err
	}

	encoded := encode(next)
	for key, value := range encoded {
		if err := s.store.SaveSetting(ctx, key, value); err != nil {
			return fmt.Errorf("save setting %s: %w", key, err)
		}
	}

	s.mu.Lock()
	s.values = next
	s.mu.Unlock()
	return nil
}

// merge parses raw DB values on top of defaults and reports the encoded map
// that should be persisted for missing keys.
func merge(defaults Values, raw map[string]string) (Values, map[string]string) {
	v := defaults
	if b, ok := parseBool(raw[KeyRegistrationEnabled]); ok {
		v.RegistrationEnabled = b
	}
	if b, ok := parseBool(raw[KeyLinkPreviewsEnabled]); ok {
		v.LinkPreviewsEnabled = b
	}
	if n, ok := parseInt(raw[KeyDefaultRedirectStatus]); ok && validStatus(n) {
		v.DefaultRedirectStatus = n
	}
	if e, ok := raw[KeyDefaultExpiry]; ok && validExpiry(e) {
		v.DefaultExpiry = e
	}
	if l, ok := raw[KeyLanguage]; ok && validLanguage(l) {
		v.Language = l
	}
	if n, ok := raw[KeySiteName]; ok && n != "" {
		v.SiteName = n
	}

	encoded := encode(v)
	missing := make(map[string]string, len(encoded))
	for key, value := range encoded {
		if _, exists := raw[key]; !exists {
			missing[key] = value
		}
	}
	return v, missing
}

func encode(v Values) map[string]string {
	return map[string]string{
		KeyRegistrationEnabled:   strconv.FormatBool(v.RegistrationEnabled),
		KeyLinkPreviewsEnabled:   strconv.FormatBool(v.LinkPreviewsEnabled),
		KeyDefaultRedirectStatus: strconv.Itoa(v.DefaultRedirectStatus),
		KeyDefaultExpiry:         v.DefaultExpiry,
		KeyLanguage:              v.Language,
		KeySiteName:              v.SiteName,
	}
}

func normalise(v Values) Values {
	if v.DefaultRedirectStatus == 0 {
		v.DefaultRedirectStatus = shortener.DefaultRedirectStatus
	}
	if v.DefaultExpiry == "" {
		v.DefaultExpiry = "0"
	}
	if v.Language == "" {
		v.Language = "ru"
	}
	if v.SiteName == "" {
		v.SiteName = "GoShort"
	}
	return v
}

func validate(v Values) error {
	if !validStatus(v.DefaultRedirectStatus) {
		return fmt.Errorf("недопустимый код редиректа: %d", v.DefaultRedirectStatus)
	}
	if !validExpiry(v.DefaultExpiry) {
		return fmt.Errorf("недопустимый срок жизни по умолчанию: %q", v.DefaultExpiry)
	}
	if !validLanguage(v.Language) {
		return fmt.Errorf("недопустимый язык: %q", v.Language)
	}
	if len([]rune(v.SiteName)) > 60 {
		return fmt.Errorf("название сайта длиннее 60 символов")
	}
	return nil
}

func validStatus(n int) bool {
	return n == 301 || n == 302 || n == 307 || n == 308
}

func validExpiry(s string) bool {
	if s == "" || s == "0" {
		return true
	}
	return shortener.ValidateExpiresIn(s) == nil
}

func validLanguage(s string) bool { return s == "ru" }

func parseBool(s string) (bool, bool) {
	v, err := strconv.ParseBool(s)
	return v, err == nil
}

func parseInt(s string) (int, bool) {
	v, err := strconv.Atoi(s)
	return v, err == nil
}

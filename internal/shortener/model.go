// Package shortener implements the core URL shortening business logic.
package shortener

import "time"

// Supported redirect statuses. 302 is the default because it keeps browsers
// from permanently caching a redirect, preserving click analytics.
const (
	DefaultRedirectStatus   = 302
	StatusMovedPermanently  = 301
	StatusFound             = 302
	StatusTemporaryRedirect = 307
	StatusPermanentRedirect = 308
)

// URL represents a shortened URL entry in the system.
type URL struct {
	ID             int64
	ShortCode      string
	OriginalURL    string
	IsCustom       bool
	CreatedAt      time.Time
	ExpiresAt      *time.Time
	ClickCount     int64
	Title          string
	Description    string
	RedirectStatus int
	// PasswordHash is never serialised to API clients. Use HasPassword instead.
	PasswordHash string
	OwnerID      *int64
}

// HasPassword reports whether the link is protected by a password.
func (u URL) HasPassword() bool { return u.PasswordHash != "" }

// PasswordProtected is kept as a descriptive alias used by the HTTP layer.
func (u URL) PasswordProtected() bool { return u.HasPassword() }

// CreateRequest holds the input data for creating a new shortened URL.
type CreateRequest struct {
	URL         string
	CustomAlias string
	ExpiresIn   string
	// RedirectStatus is one of 301, 302, 307, 308. Zero means the configured
	// default (302 unless changed in the admin panel).
	RedirectStatus int
	// Password optionally protects the redirect with a password.
	Password string
	// OwnerID links the URL to an account. Nil means an anonymous/API-key link.
	OwnerID *int64
}

// ListOptions configures pagination and, optionally, ownership filtering.
type ListOptions struct {
	Page    int
	PerPage int
	// OwnerID limits results to links owned by this user. Nil lists everything.
	OwnerID *int64
}

// UpdateRequest holds the input for updating a shortened URL.
// Empty/zero fields mean "leave unchanged" (partial update semantics).
type UpdateRequest struct {
	// ExpiresIn is a duration like "7d" or "12h"; "0" removes the expiry.
	ExpiresIn string
	// RedirectStatus is 0 (unchanged) or one of 301, 302, 307, 308.
	RedirectStatus int
	// Password nil means unchanged, empty string removes protection,
	// any other value sets a new password.
	Password *string
}

// Stats holds aggregate counters for dashboards and the MCP summary resource.
type Stats struct {
	Links       int
	TotalClicks int64
}

// BatchResult holds the outcome of a single item in a CreateBatch call.
// Exactly one of URL or Error is non-nil.
type BatchResult struct {
	URL   *URL
	Error error
}

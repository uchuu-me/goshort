package shortener

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/anIcedAntFA/goshort/internal/passhash"
)

// ServiceImpl implements the Service interface.
type ServiceImpl struct {
	store   Storage
	encoder Encoder
	preview PreviewFetcher
	checker URLChecker

	// defaultStatus/defaultExpiry are optional runtime providers wired to the
	// admin-editable settings. They are read on every Create call.
	defaultStatus func() int
	defaultExpiry func() string
}

// compile-time interface check.
var _ Service = (*ServiceImpl)(nil)

// NewService creates a new Service backed by the provided storage, encoder,
// preview fetcher, and URL safety checker.
func NewService(store Storage, enc Encoder, preview PreviewFetcher, checker URLChecker) *ServiceImpl {
	return &ServiceImpl{store: store, encoder: enc, preview: preview, checker: checker}
}

// SetDefaults wires runtime defaults for redirect status and expiry.
// Passing nil disables the corresponding provider.
func (s *ServiceImpl) SetDefaults(status func() int, expiry func() string) {
	s.defaultStatus = status
	s.defaultExpiry = expiry
}

// Create validates the request, resolves the short code, and persists the URL.
//
// Error wrapping convention:
//   - Validation errors (ValidateURL, ValidateAlias, ValidateExpiresIn) are returned
//     as-is — they carry sentinel values (ErrInvalidURL, etc.) and already include
//     context from the validator.
//   - Infrastructure errors (storage, encoder) are wrapped with call-site context
//     (e.g. "create url: increment counter: %w") for debugging.
func (s *ServiceImpl) Create(ctx context.Context, req CreateRequest) (*URL, error) {
	if err := ValidateURL(req.URL); err != nil {
		return nil, err
	}

	if err := s.checker.Check(ctx, req.URL); err != nil {
		return nil, err
	}

	status := DefaultRedirectStatus
	if s.defaultStatus != nil {
		if configured := s.defaultStatus(); configured != 0 {
			status = configured
		}
	}
	if req.RedirectStatus != 0 {
		status = req.RedirectStatus
	}
	if err := ValidateRedirectStatus(status); err != nil {
		return nil, err
	}

	expiresIn := req.ExpiresIn
	if expiresIn == "" && s.defaultExpiry != nil {
		expiresIn = s.defaultExpiry()
	}

	var expiresAt *time.Time
	if expiresIn != "" && expiresIn != "0" {
		if err := ValidateExpiresIn(expiresIn); err != nil {
			return nil, err
		}
		dur, err := parseExpiresIn(expiresIn)
		if err != nil {
			return nil, err
		}
		t := time.Now().Add(dur)
		expiresAt = &t
	}

	var passwordHash string
	if req.Password != "" {
		if err := ValidateLinkPassword(req.Password); err != nil {
			return nil, err
		}
		hash, err := passhash.Hash(req.Password)
		if err != nil {
			return nil, fmt.Errorf("hash link password: %w", err)
		}
		passwordHash = hash
	}

	shortCode, isCustom, err := s.resolveCode(ctx, req.CustomAlias)
	if err != nil {
		return nil, err
	}

	title, desc, _ := s.preview.Fetch(ctx, req.URL)

	created, err := s.store.CreateURL(ctx, &CreateParams{
		ShortCode:      shortCode,
		OriginalURL:    req.URL,
		IsCustom:       isCustom,
		ExpiresAt:      expiresAt,
		Title:          title,
		Description:    desc,
		RedirectStatus: status,
		PasswordHash:   passwordHash,
		OwnerID:        req.OwnerID,
	})
	if err != nil {
		return nil, fmt.Errorf("create url: %w", err)
	}

	return &created, nil
}

// resolveCode returns the short code and whether it is custom.
// For a custom alias it validates the alias and checks it is not already taken.
// For a generated code it increments the counter and encodes it.
func (s *ServiceImpl) resolveCode(ctx context.Context, alias string) (code string, isCustom bool, err error) {
	if alias == "" {
		counter, cErr := s.store.IncrementCounter(ctx)
		if cErr != nil {
			return "", false, fmt.Errorf("create url: increment counter: %w", cErr)
		}

		code, cErr = s.encoder.Encode(counter)
		if cErr != nil {
			return "", false, fmt.Errorf("create url: encode counter: %w", cErr)
		}

		return code, false, nil
	}

	if vErr := ValidateAlias(alias); vErr != nil {
		return "", false, vErr
	}

	_, err = s.store.GetByCode(ctx, alias)
	if err == nil {
		return "", false, fmt.Errorf("create url: alias %q: %w", alias, ErrAliasTaken)
	}

	if !errors.Is(err, ErrNotFound) {
		return "", false, fmt.Errorf("create url: check alias: %w", err)
	}

	return alias, true, nil
}

// GetByCode retrieves a URL by its short code.
// Returns ErrExpired if the URL has passed its expiration time.
func (s *ServiceImpl) GetByCode(ctx context.Context, code string) (*URL, error) {
	u, err := s.store.GetByCode(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("get by code: %w", err)
	}

	if u.ExpiresAt != nil && time.Now().After(*u.ExpiresAt) {
		return nil, fmt.Errorf("get by code %q: %w", code, ErrExpired)
	}

	return u, nil
}

// GetByCodeIncludingExpired retrieves a URL regardless of its expiry.
func (s *ServiceImpl) GetByCodeIncludingExpired(ctx context.Context, code string) (*URL, error) {
	u, err := s.store.GetByCode(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("get by code: %w", err)
	}
	return u, nil
}

// Delete removes a URL by its short code.
func (s *ServiceImpl) Delete(ctx context.Context, code string) error {
	if err := s.store.DeleteByCode(ctx, code); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	return nil
}

// List returns a paginated slice of URLs and the total count.
func (s *ServiceImpl) List(ctx context.Context, opts ListOptions) ([]URL, int, error) {
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PerPage <= 0 {
		opts.PerPage = 20
	}
	if opts.PerPage > 100 {
		opts.PerPage = 100
	}

	limit, offset := opts.PerPage, (opts.Page-1)*opts.PerPage

	var (
		urls  []URL
		total int
		err   error
	)
	if opts.OwnerID != nil {
		urls, err = s.store.ListURLsByOwner(ctx, *opts.OwnerID, limit, offset)
		if err != nil {
			return nil, 0, fmt.Errorf("list: %w", err)
		}
		total, err = s.store.CountURLsByOwner(ctx, *opts.OwnerID)
		if err != nil {
			return nil, 0, fmt.Errorf("list count: %w", err)
		}
		return urls, total, nil
	}

	urls, err = s.store.ListURLs(ctx, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list: %w", err)
	}

	total, err = s.store.CountURLs(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("list count: %w", err)
	}

	return urls, total, nil
}

// Stats returns aggregate counters used by dashboards and MCP resources.
func (s *ServiceImpl) Stats(ctx context.Context) (Stats, error) {
	total, err := s.store.CountURLs(ctx)
	if err != nil {
		return Stats{}, fmt.Errorf("stats count: %w", err)
	}
	clicks, err := s.store.TotalClicks(ctx)
	if err != nil {
		return Stats{}, fmt.Errorf("stats clicks: %w", err)
	}
	return Stats{Links: total, TotalClicks: clicks}, nil
}

// IncrementClicks atomically increments the click counter for a URL.
func (s *ServiceImpl) IncrementClicks(ctx context.Context, code string) error {
	if err := s.store.IncrementClicks(ctx, code); err != nil {
		return fmt.Errorf("increment clicks: %w", err)
	}

	return nil
}

const batchMaxSize = 50

// CreateBatch creates up to 50 shortened URLs in one call.
// Per-item errors are collected into BatchResult.Error; the batch always
// processes every item regardless of individual failures.
func (s *ServiceImpl) CreateBatch(ctx context.Context, reqs []CreateRequest) ([]BatchResult, error) {
	if len(reqs) == 0 {
		return nil, ErrBatchEmpty
	}
	if len(reqs) > batchMaxSize {
		return nil, ErrBatchTooLarge
	}

	results := make([]BatchResult, len(reqs))
	for i, req := range reqs {
		u, err := s.Create(ctx, req)
		results[i] = BatchResult{URL: u, Error: err}
	}

	return results, nil
}

// Update updates mutable fields of a shortened URL.
// Use ExpiresIn="0" to remove the expiry (set to null).
func (s *ServiceImpl) Update(ctx context.Context, code string, req UpdateRequest) (*URL, error) {
	// Validate the supplied fields before touching storage so malformed input
	// is reported even when the code does not exist.
	if req.ExpiresIn != "" && req.ExpiresIn != "0" {
		if err := ValidateExpiresIn(req.ExpiresIn); err != nil {
			return nil, err
		}
		if _, err := parseExpiresIn(req.ExpiresIn); err != nil {
			return nil, err
		}
	}
	if req.RedirectStatus != 0 {
		if err := ValidateRedirectStatus(req.RedirectStatus); err != nil {
			return nil, err
		}
	}
	if req.Password != nil && *req.Password != "" {
		if err := ValidateLinkPassword(*req.Password); err != nil {
			return nil, err
		}
	}

	current, err := s.store.GetByCode(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}

	expiresAt := current.ExpiresAt
	if req.ExpiresIn != "" {
		if req.ExpiresIn == "0" {
			expiresAt = nil
		} else {
			dur, err := parseExpiresIn(req.ExpiresIn)
			if err != nil {
				return nil, err
			}
			t := time.Now().Add(dur)
			expiresAt = &t
		}
	}

	status := current.RedirectStatus
	if req.RedirectStatus != 0 {
		status = req.RedirectStatus
	}
	if status == 0 {
		status = DefaultRedirectStatus
	}

	passwordHash := current.PasswordHash
	if req.Password != nil {
		if *req.Password == "" {
			passwordHash = ""
		} else {
			hash, err := passhash.Hash(*req.Password)
			if err != nil {
				return nil, fmt.Errorf("hash link password: %w", err)
			}
			passwordHash = hash
		}
	}

	u, err := s.store.UpdateURL(ctx, code, &UpdateParams{
		ExpiresAt:      expiresAt,
		RedirectStatus: status,
		PasswordHash:   passwordHash,
	})
	if err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}

	return u, nil
}

func parseExpiresIn(s string) (time.Duration, error) {
	unit := s[len(s)-1]
	n, err := strconv.ParseInt(s[:len(s)-1], 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("parse expires_in %q: %w", s, ErrInvalidExpires)
	}

	switch unit {
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("parse expires_in %q: unsupported unit %q: %w", s, string(unit), ErrInvalidExpires)
	}
}

// Package auth implements account registration, login, sessions and roles.
// Password hashes use PBKDF2-HMAC-SHA256 (see internal/passhash).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/anIcedAntFA/goshort/internal/passhash"
)

// Roles supported by the application.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	// DefaultAdminEmail is used when admin.email is not configured.
	DefaultAdminEmail = "admin@goshort.local"
	// DefaultAdminPassword is only used on first boot when no password is set.
	DefaultAdminPassword = "admin"
)

// Sentinel errors returned by the auth service.
var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidEmail       = errors.New("invalid email")
	ErrInactive           = errors.New("account disabled")
	ErrUserNotFound       = errors.New("user not found")
	ErrWeakPassword       = errors.New("weak password")
)

// User is an account record (never exposes the hash to templates).
type User struct {
	ID           int64
	Email        string
	PasswordHash string
	Role         string
	IsActive     bool
	CreatedAt    time.Time
}

// IsAdmin reports whether the user has the admin role.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Session is a persisted login session.
type Session struct {
	TokenHash string
	UserID    int64
	CSRF      string
	ExpiresAt time.Time
}

// Store is the persistence contract implemented by storage.SQLiteStorage.
type Store interface {
	CreateUser(ctx context.Context, email, passwordHash, role string) (User, error)
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	GetUserByID(ctx context.Context, id int64) (*User, error)
	ListUsers(ctx context.Context, limit, offset int) ([]User, error)
	CountUsers(ctx context.Context) (int, error)
	CountAdmins(ctx context.Context) (int, error)
	UpdateUserPassword(ctx context.Context, id int64, hash string) error
	UpdateUserRole(ctx context.Context, id int64, role string) error
	SetUserActive(ctx context.Context, id int64, active bool) error
	DeleteUser(ctx context.Context, id int64) error

	CreateSession(ctx context.Context, tokenHash string, userID int64, csrf string, expiresAt time.Time) error
	GetSession(ctx context.Context, tokenHash string) (*Session, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteUserSessions(ctx context.Context, userID int64) error
	DeleteExpiredSessions(ctx context.Context) (int64, error)
	CountSessions(ctx context.Context) (int, error)
}

// Service provides account and session operations.
type Service struct {
	store      Store
	sessionTTL time.Duration
}

// NewService creates an auth service with the given session lifetime.
func NewService(store Store, sessionTTL time.Duration) *Service {
	if sessionTTL <= 0 {
		sessionTTL = 30 * 24 * time.Hour
	}
	return &Service{store: store, sessionTTL: sessionTTL}
}

var emailRe = regexp.MustCompile(`^[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}$`)

// NormalizeEmail trims and lowercases an email address and validates it.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 || !emailRe.MatchString(email) {
		return "", ErrInvalidEmail
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return "", ErrInvalidEmail
	}
	return email, nil
}

// Register creates a self-service account with the user role.
func (s *Service) Register(ctx context.Context, email, password string) (*User, error) {
	return s.createUser(ctx, email, password, RoleUser)
}

// CreateUser creates an account with an explicit role (admin action).
func (s *Service) CreateUser(ctx context.Context, email, password, role string) (*User, error) {
	if role != RoleAdmin && role != RoleUser {
		return nil, fmt.Errorf("неизвестная роль %q", role)
	}
	return s.createUser(ctx, email, password, role)
}

func (s *Service) createUser(ctx context.Context, email, password, role string) (*User, error) {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if err := passhash.ValidatePassword(password); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWeakPassword, err)
	}

	if _, err := s.store.GetUserByEmail(ctx, normalized); err == nil {
		return nil, ErrEmailTaken
	} else if !errors.Is(err, ErrUserNotFound) {
		return nil, fmt.Errorf("check email: %w", err)
	}

	hash, err := passhash.Hash(password)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.store.CreateUser(ctx, normalized, hash, role)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return &user, nil
}

// Authenticate verifies an email/password pair and returns the account.
func (s *Service) Authenticate(ctx context.Context, email, password string) (*User, error) {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		// Keep the response indistinguishable from a wrong password.
		return nil, ErrInvalidCredentials
	}

	user, err := s.store.GetUserByEmail(ctx, normalized)
	if errors.Is(err, ErrUserNotFound) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	if !passhash.Verify(password, user.PasswordHash) {
		return nil, ErrInvalidCredentials
	}
	if !user.IsActive {
		return nil, ErrInactive
	}
	return user, nil
}

// Login authenticates and creates a new session, returning the raw token and CSRF secret.
func (s *Service) Login(ctx context.Context, email, password string) (*User, string, string, error) {
	user, err := s.Authenticate(ctx, email, password)
	if err != nil {
		return nil, "", "", err
	}
	token, csrf, err := s.CreateSession(ctx, user.ID)
	if err != nil {
		return nil, "", "", err
	}
	return user, token, csrf, nil
}

// CreateSession generates a random session token and persists only its hash.
func (s *Service) CreateSession(ctx context.Context, userID int64) (token, csrf string, err error) {
	token, err = randomToken()
	if err != nil {
		return "", "", err
	}
	csrf, err = randomToken()
	if err != nil {
		return "", "", err
	}
	expiresAt := time.Now().Add(s.sessionTTL)
	if err := s.store.CreateSession(ctx, hashToken(token), userID, csrf, expiresAt); err != nil {
		return "", "", fmt.Errorf("create session: %w", err)
	}
	return token, csrf, nil
}

// SessionUser is the result of a successful cookie login.
type SessionUser struct {
	User      *User
	CSRF      string
	ExpiresAt time.Time
}

// ValidateSession resolves a raw session token to an active user.
func (s *Service) ValidateSession(ctx context.Context, token string) (*SessionUser, error) {
	if token == "" {
		return nil, ErrInvalidCredentials
	}
	session, err := s.store.GetSession(ctx, hashToken(token))
	if errors.Is(err, ErrUserNotFound) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	if time.Now().After(session.ExpiresAt) {
		_ = s.store.DeleteSession(ctx, session.TokenHash)
		return nil, ErrInvalidCredentials
	}

	user, err := s.store.GetUserByID(ctx, session.UserID)
	if errors.Is(err, ErrUserNotFound) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("get session user: %w", err)
	}
	if !user.IsActive {
		return nil, ErrInactive
	}

	return &SessionUser{User: user, CSRF: session.CSRF, ExpiresAt: session.ExpiresAt}, nil
}

// Logout removes a session by its raw token.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if err := s.store.DeleteSession(ctx, hashToken(token)); err != nil && !errors.Is(err, ErrUserNotFound) {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// ChangePassword verifies the current password and stores a new one.
func (s *Service) ChangePassword(ctx context.Context, userID int64, current, next string) error {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if !passhash.Verify(current, user.PasswordHash) {
		return ErrInvalidCredentials
	}
	if err := passhash.ValidatePassword(next); err != nil {
		return fmt.Errorf("%w: %v", ErrWeakPassword, err)
	}
	hash, err := passhash.Hash(next)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := s.store.UpdateUserPassword(ctx, userID, hash); err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	return nil
}

// ResetPassword sets a new password without checking the old one (admin action).
func (s *Service) ResetPassword(ctx context.Context, userID int64, next string) error {
	if err := passhash.ValidatePassword(next); err != nil {
		return fmt.Errorf("%w: %v", ErrWeakPassword, err)
	}
	hash, err := passhash.Hash(next)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	return s.store.UpdateUserPassword(ctx, userID, hash)
}

// EnsureAdmin creates or repairs the bootstrap admin account.
// When password is empty and the account does not exist yet, the documented
// default password is used and usingDefault is true (callers should warn).
func (s *Service) EnsureAdmin(ctx context.Context, email, password string) (created, usingDefault bool, err error) {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		normalized = DefaultAdminEmail
	}

	user, getErr := s.store.GetUserByEmail(ctx, normalized)
	exists := getErr == nil
	if getErr != nil && !errors.Is(getErr, ErrUserNotFound) {
		return false, false, fmt.Errorf("look up admin: %w", getErr)
	}

	if !exists {
		pw := password
		if pw == "" {
			pw = DefaultAdminPassword
			usingDefault = true
		}
		hash, hErr := passhash.Hash(pw)
		if hErr != nil {
			return false, false, fmt.Errorf("hash admin password: %w", hErr)
		}
		if _, cErr := s.store.CreateUser(ctx, normalized, hash, RoleAdmin); cErr != nil {
			return false, false, fmt.Errorf("create admin: %w", cErr)
		}
		return true, usingDefault, nil
	}

	if user.Role != RoleAdmin {
		if uErr := s.store.UpdateUserRole(ctx, user.ID, RoleAdmin); uErr != nil {
			return false, false, fmt.Errorf("promote admin: %w", uErr)
		}
	}
	if !user.IsActive {
		if uErr := s.store.SetUserActive(ctx, user.ID, true); uErr != nil {
			return false, false, fmt.Errorf("enable admin: %w", uErr)
		}
	}

	// The configured password is a first-boot bootstrap value. Once the account
	// exists, the password is managed in the panel so restarts do not undo it.
	usingDefault = passhash.Verify(DefaultAdminPassword, user.PasswordHash)

	return false, usingDefault, nil
}

// ListUsers returns a page of accounts and the total count.
func (s *Service) ListUsers(ctx context.Context, page, perPage int) ([]User, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	users, err := s.store.ListUsers(ctx, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.store.CountUsers(ctx)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// CountUsers returns the number of registered accounts.
func (s *Service) CountUsers(ctx context.Context) (int, error) { return s.store.CountUsers(ctx) }

// CountAdmins returns the number of active administrator accounts.
func (s *Service) CountAdmins(ctx context.Context) (int, error) { return s.store.CountAdmins(ctx) }

// CountSessions returns the number of unexpired sessions.
func (s *Service) CountSessions(ctx context.Context) (int, error) { return s.store.CountSessions(ctx) }

// CleanupExpiredSessions removes expired sessions and returns the count removed.
func (s *Service) CleanupExpiredSessions(ctx context.Context) (int64, error) {
	return s.store.DeleteExpiredSessions(ctx)
}

// UpdateRole changes a user's role.
func (s *Service) UpdateRole(ctx context.Context, userID int64, role string) error {
	if role != RoleAdmin && role != RoleUser {
		return fmt.Errorf("неизвестная роль %q", role)
	}
	return s.store.UpdateUserRole(ctx, userID, role)
}

// SetActive enables or disables an account and revokes its sessions when disabled.
func (s *Service) SetActive(ctx context.Context, userID int64, active bool) error {
	if err := s.store.SetUserActive(ctx, userID, active); err != nil {
		return err
	}
	if !active {
		_ = s.store.DeleteUserSessions(ctx, userID)
	}
	return nil
}

// DeleteUser removes an account. The last active admin cannot be deleted.
func (s *Service) DeleteUser(ctx context.Context, userID int64) error {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user.Role == RoleAdmin {
		admins, err := s.store.CountAdmins(ctx)
		if err != nil {
			return err
		}
		if admins <= 1 {
			return errors.New("нельзя удалить последнего администратора")
		}
	}
	return s.store.DeleteUser(ctx, userID)
}

// GetUser returns one account by ID.
func (s *Service) GetUser(ctx context.Context, id int64) (*User, error) {
	return s.store.GetUserByID(ctx, id)
}

// RevokeSessions removes every session belonging to an account.
func (s *Service) RevokeSessions(ctx context.Context, userID int64) error {
	return s.store.DeleteUserSessions(ctx, userID)
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

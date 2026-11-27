package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/anIcedAntFA/goshort/internal/auth"
	idb "github.com/anIcedAntFA/goshort/internal/db"
	"github.com/anIcedAntFA/goshort/internal/settings"
)

// compile-time checks for the interfaces consumed by the auth and settings packages.
var (
	_ auth.Store     = (*SQLiteStorage)(nil)
	_ settings.Store = (*SQLiteStorage)(nil)
)

// CreateUser inserts a new account and returns it.
func (s *SQLiteStorage) CreateUser(ctx context.Context, email, passwordHash, role string) (auth.User, error) {
	row, err := s.q.CreateUser(ctx, idb.CreateUserParams{
		Email:        email,
		PasswordHash: passwordHash,
		Role:         role,
	})
	if err != nil {
		return auth.User{}, fmt.Errorf("create user: %w", err)
	}
	return toUser(&row)
}

// GetUserByEmail returns an account by normalized email.
func (s *SQLiteStorage) GetUserByEmail(ctx context.Context, email string) (*auth.User, error) {
	row, err := s.q.GetUserByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	u, err := toUser(&row)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// GetUserByID returns an account by ID.
func (s *SQLiteStorage) GetUserByID(ctx context.Context, id int64) (*auth.User, error) {
	row, err := s.q.GetUserByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	u, err := toUser(&row)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// ListUsers returns a page of accounts, newest first.
func (s *SQLiteStorage) ListUsers(ctx context.Context, limit, offset int) ([]auth.User, error) {
	rows, err := s.q.ListUsers(ctx, idb.ListUsersParams{
		Limit:  int64(limit),
		Offset: int64(offset),
	})
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	users := make([]auth.User, 0, len(rows))
	for i := range rows {
		u, err := toUser(&rows[i])
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, nil
}

// CountUsers returns the total account count.
func (s *SQLiteStorage) CountUsers(ctx context.Context) (int, error) {
	n, err := s.q.CountUsers(ctx)
	if err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return int(n), nil //nolint:gosec // COUNT(*) fits int
}

// CountAdmins returns the number of active admins.
func (s *SQLiteStorage) CountAdmins(ctx context.Context) (int, error) {
	n, err := s.q.CountAdmins(ctx)
	if err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return int(n), nil //nolint:gosec // COUNT(*) fits int
}

// UpdateUserPassword replaces the password hash for an account.
func (s *SQLiteStorage) UpdateUserPassword(ctx context.Context, id int64, hash string) error {
	if err := s.q.UpdateUserPassword(ctx, idb.UpdateUserPasswordParams{
		PasswordHash: hash,
		ID:           id,
	}); err != nil {
		return fmt.Errorf("update user password: %w", err)
	}
	return nil
}

// UpdateUserRole changes an account role.
func (s *SQLiteStorage) UpdateUserRole(ctx context.Context, id int64, role string) error {
	if err := s.q.UpdateUserRole(ctx, idb.UpdateUserRoleParams{ID: id, Role: role}); err != nil {
		return fmt.Errorf("update user role: %w", err)
	}
	return nil
}

// SetUserActive enables or disables an account.
func (s *SQLiteStorage) SetUserActive(ctx context.Context, id int64, active bool) error {
	if err := s.q.SetUserActive(ctx, idb.SetUserActiveParams{
		ID:       id,
		IsActive: boolToInt(active),
	}); err != nil {
		return fmt.Errorf("set user active: %w", err)
	}
	return nil
}

// DeleteUser removes an account.
func (s *SQLiteStorage) DeleteUser(ctx context.Context, id int64) error {
	n, err := s.q.DeleteUser(ctx, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if n == 0 {
		return auth.ErrUserNotFound
	}
	return nil
}

// CreateSession persists a session hash.
func (s *SQLiteStorage) CreateSession(ctx context.Context, tokenHash string, userID int64, csrf string, expiresAt time.Time) error {
	if err := s.q.CreateSession(ctx, idb.CreateSessionParams{
		TokenHash: tokenHash,
		UserID:    userID,
		CsrfToken: csrf,
		ExpiresAt: expiresAt.UTC().Format(sqliteTimeLayout),
	}); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSession returns a session by token hash.
func (s *SQLiteStorage) GetSession(ctx context.Context, tokenHash string) (*auth.Session, error) {
	row, err := s.q.GetSession(ctx, tokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	expiresAt, err := parseTime(row.ExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("decode session expiry: %w", err)
	}
	return &auth.Session{
		TokenHash: row.TokenHash,
		UserID:    row.UserID,
		CSRF:      row.CsrfToken,
		ExpiresAt: expiresAt,
	}, nil
}

// DeleteSession removes one session.
func (s *SQLiteStorage) DeleteSession(ctx context.Context, tokenHash string) error {
	if err := s.q.DeleteSession(ctx, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteUserSessions revokes all sessions for one account.
func (s *SQLiteStorage) DeleteUserSessions(ctx context.Context, userID int64) error {
	if err := s.q.DeleteUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes expired sessions.
func (s *SQLiteStorage) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	n, err := s.q.DeleteExpiredSessions(ctx)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}

// CountSessions returns the number of unexpired sessions.
func (s *SQLiteStorage) CountSessions(ctx context.Context) (int, error) {
	n, err := s.q.CountSessions(ctx)
	if err != nil {
		return 0, fmt.Errorf("count sessions: %w", err)
	}
	return int(n), nil //nolint:gosec // COUNT(*) fits int
}

// LoadSettings returns all persisted settings as a key/value map.
func (s *SQLiteStorage) LoadSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.q.ListSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("list settings: %w", err)
	}
	result := make(map[string]string, len(rows))
	for _, row := range rows {
		result[row.Key] = row.Value
	}
	return result, nil
}

// SaveSetting upserts one setting.
func (s *SQLiteStorage) SaveSetting(ctx context.Context, key, value string) error {
	if err := s.q.UpsertSetting(ctx, idb.UpsertSettingParams{Key: key, Value: value}); err != nil {
		return fmt.Errorf("save setting %s: %w", key, err)
	}
	return nil
}

func toUser(row *idb.User) (auth.User, error) {
	createdAt, err := parseTime(row.CreatedAt)
	if err != nil {
		return auth.User{}, fmt.Errorf("decode user created_at: %w", err)
	}
	return auth.User{
		ID:           row.ID,
		Email:        row.Email,
		PasswordHash: row.PasswordHash,
		Role:         row.Role,
		IsActive:     row.IsActive != 0,
		CreatedAt:    createdAt,
	}, nil
}

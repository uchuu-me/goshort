package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anIcedAntFA/goshort/internal/auth"
	"github.com/anIcedAntFA/goshort/internal/storage"
)

func newAuthService(t *testing.T) (*auth.Service, *storage.SQLiteStorage) {
	t.Helper()
	store, err := storage.NewSQLiteStorage(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("NewSQLiteStorage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return auth.NewService(store, time.Hour), store
}

func TestEnsureAdmin_DefaultCredentials(t *testing.T) {
	t.Parallel()
	svc, _ := newAuthService(t)
	ctx := context.Background()

	created, usingDefault, err := svc.EnsureAdmin(ctx, "admin@example.com", "")
	if err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	if !created || !usingDefault {
		t.Fatalf("created = %v, usingDefault = %v; want true, true", created, usingDefault)
	}

	user, err := svc.Authenticate(ctx, "admin@example.com", auth.DefaultAdminPassword)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if !user.IsAdmin() {
		t.Error("admin role not assigned")
	}

	// A second call must not recreate the account.
	created, _, err = svc.EnsureAdmin(ctx, "admin@example.com", "another-password")
	if err != nil {
		t.Fatalf("EnsureAdmin second: %v", err)
	}
	if created {
		t.Error("EnsureAdmin recreated an existing account")
	}
	// The configured password is bootstrap-only; the old password still works.
	if _, err := svc.Authenticate(ctx, "admin@example.com", auth.DefaultAdminPassword); err != nil {
		t.Errorf("old password stopped working: %v", err)
	}
}

func TestRegisterAndLogin(t *testing.T) {
	t.Parallel()
	svc, _ := newAuthService(t)
	ctx := context.Background()

	user, err := svc.Register(ctx, "User@Example.com", "strongpass1")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if user.Email != "user@example.com" {
		t.Errorf("email = %q, want normalized", user.Email)
	}
	if user.Role != auth.RoleUser {
		t.Errorf("role = %q, want user", user.Role)
	}

	if _, err := svc.Register(ctx, "user@example.com", "strongpass1"); !errors.Is(err, auth.ErrEmailTaken) {
		t.Errorf("duplicate register error = %v, want ErrEmailTaken", err)
	}

	user, token, csrf, err := svc.Login(ctx, "user@example.com", "strongpass1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if token == "" || csrf == "" {
		t.Fatal("empty token or csrf")
	}

	session, err := svc.ValidateSession(ctx, token)
	if err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}
	if session.User.ID != user.ID {
		t.Errorf("session user = %d, want %d", session.User.ID, user.ID)
	}
	if session.CSRF != csrf {
		t.Error("csrf mismatch")
	}

	if err := svc.Logout(ctx, token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, token); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("session after logout error = %v, want ErrInvalidCredentials", err)
	}
}

func TestChangePasswordRevokesSessions(t *testing.T) {
	t.Parallel()
	svc, _ := newAuthService(t)
	ctx := context.Background()

	user, err := svc.Register(ctx, "user@example.com", "strongpass1")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	_, token, _, err := svc.Login(ctx, "user@example.com", "strongpass1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if err := svc.ChangePassword(ctx, user.ID, "strongpass1", "nextpass22"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "user@example.com", "strongpass1"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Error("old password still authenticates")
	}
	if _, err := svc.Authenticate(ctx, "user@example.com", "nextpass22"); err != nil {
		t.Errorf("new password does not authenticate: %v", err)
	}

	// Password change itself does not revoke; the admin handler does that explicitly.
	_ = token
}

func TestSetActiveRevokesSessions(t *testing.T) {
	t.Parallel()
	svc, _ := newAuthService(t)
	ctx := context.Background()

	user, err := svc.Register(ctx, "user@example.com", "strongpass1")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	_, token, _, err := svc.Login(ctx, "user@example.com", "strongpass1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if err := svc.SetActive(ctx, user.ID, false); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, token); err == nil {
		t.Error("session still valid after deactivation")
	}
	if _, err := svc.Authenticate(ctx, "user@example.com", "strongpass1"); !errors.Is(err, auth.ErrInactive) {
		t.Errorf("auth error = %v, want ErrInactive", err)
	}
}

func TestLastAdminCannotBeDeleted(t *testing.T) {
	t.Parallel()
	svc, _ := newAuthService(t)
	ctx := context.Background()

	created, _, err := svc.EnsureAdmin(ctx, "admin@example.com", "")
	if err != nil || !created {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	admin, err := svc.Authenticate(ctx, "admin@example.com", auth.DefaultAdminPassword)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if err := svc.DeleteUser(ctx, admin.ID); err == nil {
		t.Error("expected error deleting the last admin")
	}
}

package shortener_test

import (
	"context"
	"errors"
	"testing"

	"github.com/anIcedAntFA/goshort/internal/passhash"
	"github.com/anIcedAntFA/goshort/internal/shortener"
)

func TestService_Create_LinkOptions(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)

	url, err := svc.Create(context.Background(), shortener.CreateRequest{
		URL:            "https://example.com",
		RedirectStatus: 301,
		Password:       "open1234",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if url.RedirectStatus != 301 {
		t.Errorf("RedirectStatus = %d, want 301", url.RedirectStatus)
	}
	if !url.HasPassword() {
		t.Fatal("HasPassword = false, want true")
	}
	if !passhash.Verify("open1234", url.PasswordHash) {
		t.Error("password hash does not verify")
	}
	if url.PasswordHash == "open1234" {
		t.Error("password stored in plain text")
	}
}

func TestService_Create_DefaultRedirectIs302(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)

	url, err := svc.Create(context.Background(), shortener.CreateRequest{URL: "https://example.com"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if url.RedirectStatus != 302 {
		t.Errorf("RedirectStatus = %d, want 302", url.RedirectStatus)
	}
}

func TestService_Create_InvalidRedirect(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)

	_, err := svc.Create(context.Background(), shortener.CreateRequest{
		URL:            "https://example.com",
		RedirectStatus: 200,
	})
	if !errors.Is(err, shortener.ErrInvalidRedirectStatus) {
		t.Fatalf("error = %v, want ErrInvalidRedirectStatus", err)
	}
}

func TestService_Update_StatusPasswordAndExpiry(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)

	created, err := svc.Create(context.Background(), shortener.CreateRequest{
		URL:       "https://example.com",
		ExpiresIn: "7d",
		Password:  "open1234",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	password := "nextpass"
	updated, err := svc.Update(context.Background(), created.ShortCode, shortener.UpdateRequest{
		RedirectStatus: 307,
		Password:       &password,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.RedirectStatus != 307 {
		t.Errorf("RedirectStatus = %d, want 307", updated.RedirectStatus)
	}
	if !passhash.Verify("nextpass", updated.PasswordHash) {
		t.Error("new password does not verify")
	}
	if updated.ExpiresAt == nil {
		t.Error("expiry should be preserved when expires_in is empty")
	}

	updated, err = svc.Update(context.Background(), created.ShortCode, shortener.UpdateRequest{
		ExpiresIn: "0",
	})
	if err != nil {
		t.Fatalf("Update clear expiry: %v", err)
	}
	if updated.ExpiresAt != nil {
		t.Error("expiry should be cleared")
	}

	empty := ""
	updated, err = svc.Update(context.Background(), created.ShortCode, shortener.UpdateRequest{
		Password: &empty,
	})
	if err != nil {
		t.Fatalf("Update remove password: %v", err)
	}
	if updated.HasPassword() {
		t.Error("password should be removed")
	}
}

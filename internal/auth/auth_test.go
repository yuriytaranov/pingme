package auth_test

import (
	"errors"
	"testing"
	"time"

	"pingme/internal/auth"
)

func TestValidateInitDataAndSessionToken(t *testing.T) {
	botToken := "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	raw := auth.BuildInitDataForTesting(botToken, auth.TelegramUser{
		ID:           424242,
		FirstName:    "Alex",
		Username:     "alex",
		LanguageCode: "ru",
	}, now.Add(-5*time.Minute))

	u, err := auth.ValidateInitData(raw, botToken, time.Hour, now)
	if err != nil {
		t.Fatalf("expected valid initData, got %v", err)
	}
	if u.ID != 424242 || u.Username != "alex" {
		t.Fatalf("unexpected user: %+v", u)
	}

	// Tampered token or payload must fail
	if _, err := auth.ValidateInitData(raw, "wrong-token", time.Hour, now); !errors.Is(err, auth.ErrInvalidInitData) {
		t.Fatalf("expected ErrInvalidInitData for wrong bot token, got %v", err)
	}

	// Expired auth_date must fail
	if _, err := auth.ValidateInitData(raw, botToken, time.Minute, now); !errors.Is(err, auth.ErrExpiredInitData) {
		t.Fatalf("expected ErrExpiredInitData, got %v", err)
	}

	// Session token round-trip
	tok, err := auth.IssueSessionToken("secret-key", 7, 424242, time.Hour, now)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	claims, err := auth.VerifySessionToken("secret-key", tok, now.Add(30*time.Minute))
	if err != nil || claims.UserID != 7 || claims.TelegramID != 424242 {
		t.Fatalf("verify token failed: %+v err=%v", claims, err)
	}
	if _, err := auth.VerifySessionToken("secret-key", tok, now.Add(2*time.Hour)); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("expected expired token error, got %v", err)
	}
}

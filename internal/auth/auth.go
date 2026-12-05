package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidInitData = errors.New("invalid telegram initData")
	ErrExpiredInitData = errors.New("expired telegram initData")
	ErrInvalidToken    = errors.New("invalid or expired session token")
)

type TelegramUser struct {
	ID           int64  `json:"id"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	Username     string `json:"username"`
	LanguageCode string `json:"language_code"`
}

type SessionClaims struct {
	UserID     int64 `json:"uid"`
	TelegramID int64 `json:"tid"`
	ExpiresAt  int64 `json:"exp"`
}

// ValidateInitData verifies Telegram Mini App initData according to official HMAC-SHA256 algorithm:
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app
func ValidateInitData(rawInitData string, botToken string, maxAge time.Duration, now time.Time) (*TelegramUser, error) {
	rawInitData = strings.TrimSpace(rawInitData)
	if rawInitData == "" {
		return nil, fmt.Errorf("%w: empty initData", ErrInvalidInitData)
	}
	if botToken == "" {
		return nil, fmt.Errorf("%w: bot token is not configured", ErrInvalidInitData)
	}

	vals, err := url.ParseQuery(rawInitData)
	if err != nil {
		return nil, fmt.Errorf("%w: parse query: %v", ErrInvalidInitData, err)
	}

	gotHashHex := vals.Get("hash")
	if gotHashHex == "" {
		return nil, fmt.Errorf("%w: missing hash", ErrInvalidInitData)
	}
	gotHash, err := hex.DecodeString(gotHashHex)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid hash hex", ErrInvalidInitData)
	}

	authDateStr := vals.Get("auth_date")
	if authDateStr == "" {
		return nil, fmt.Errorf("%w: missing auth_date", ErrInvalidInitData)
	}
	authDate, err := strconv.ParseInt(authDateStr, 10, 64)
	if err != nil || authDate <= 0 {
		return nil, fmt.Errorf("%w: invalid auth_date", ErrInvalidInitData)
	}

	nowUnix := now.UTC().Unix()
	if authDate > nowUnix+60 {
		return nil, fmt.Errorf("%w: auth_date is in the future", ErrInvalidInitData)
	}
	if maxAge > 0 && nowUnix-authDate > int64(maxAge.Seconds()) {
		return nil, ErrExpiredInitData
	}

	keys := make([]string, 0, len(vals))
	for k := range vals {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, vals.Get(k)))
	}
	dataCheckString := strings.Join(pairs, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	secretKey := secretMAC.Sum(nil)

	dataMAC := hmac.New(sha256.New, secretKey)
	dataMAC.Write([]byte(dataCheckString))
	expectedHash := dataMAC.Sum(nil)

	if !hmac.Equal(gotHash, expectedHash) {
		return nil, fmt.Errorf("%w: signature mismatch", ErrInvalidInitData)
	}

	userRaw := vals.Get("user")
	if userRaw == "" {
		return nil, fmt.Errorf("%w: missing user payload", ErrInvalidInitData)
	}
	var tgUser TelegramUser
	if err := json.Unmarshal([]byte(userRaw), &tgUser); err != nil || tgUser.ID == 0 {
		return nil, fmt.Errorf("%w: invalid user payload", ErrInvalidInitData)
	}
	return &tgUser, nil
}

// BuildInitDataForTesting generates valid signed Telegram Mini App initData for tests.
func BuildInitDataForTesting(botToken string, user TelegramUser, authDate time.Time) string {
	userBytes, _ := json.Marshal(user)
	vals := url.Values{}
	vals.Set("auth_date", strconv.FormatInt(authDate.UTC().Unix(), 10))
	vals.Set("query_id", "AAHdF6IQAAAAAN0XohDhrOrc")
	vals.Set("user", string(userBytes))

	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, vals.Get(k)))
	}
	dataCheckString := strings.Join(pairs, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	secretKey := secretMAC.Sum(nil)

	dataMAC := hmac.New(sha256.New, secretKey)
	dataMAC.Write([]byte(dataCheckString))
	vals.Set("hash", hex.EncodeToString(dataMAC.Sum(nil)))

	return vals.Encode()
}

func IssueSessionToken(secret string, userID, telegramID int64, ttl time.Duration, now time.Time) (string, error) {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	claims := SessionClaims{
		UserID:     userID,
		TelegramID: telegramID,
		ExpiresAt:  now.UTC().Add(ttl).Unix(),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	pEnc := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(pEnc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return pEnc + "." + sig, nil
}

func VerifySessionToken(secret string, token string, now time.Time) (*SessionClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 {
		return nil, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	expectedSig := mac.Sum(nil)

	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(gotSig, expectedSig) {
		return nil, ErrInvalidToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var claims SessionClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, ErrInvalidToken
	}
	if claims.UserID <= 0 || claims.ExpiresAt <= now.UTC().Unix() {
		return nil, ErrInvalidToken
	}
	return &claims, nil
}

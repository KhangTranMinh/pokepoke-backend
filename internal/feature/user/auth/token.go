package auth

// Access token dạng JWT: ba phần header.payload.chữ_ký. Payload ai cũng đọc được (chỉ là base64), nhưng không ai
// sửa được nếu không có khóa bí mật của server. Đừng bao giờ để dữ liệu nhạy cảm trong payload.
// Claims dùng ở đây: sub = user id, sid = session id, iss = môi trường phát hành, exp = hạn dùng.

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

const (
	// Audience is the "aud" claim of every access token.
	Audience = "pokepoke-api"
	// DefaultAccessTokenTTL is how long an access token lives (ACCESS_TOKEN_TTL).
	DefaultAccessTokenTTL = 15 * time.Minute
	// tokenLeeway tolerates clock skew when checking exp.
	tokenLeeway = 30 * time.Second
	// maxAccessTokenLen: anything longer cannot be one of our tokens.
	maxAccessTokenLen = 4096
)

// TokenIssuer signs and verifies access tokens.
type TokenIssuer interface {
	// Issue returns a signed access token for the session and its expiry.
	Issue(userID, sessionID string) (token string, expiresAt time.Time, err error)
	// Verify returns the caller of a valid token. ErrTokenExpired for one that
	// is only too old, ErrUnauthorized for anything else.
	Verify(token string) (Principal, error)
}

// SigningKey is one HMAC key, selected by the token header "kid".
type SigningKey struct {
	ID     string
	Secret []byte
}

// JWTIssuer is the HS256 JWT TokenIssuer (design.md §7.1).
type JWTIssuer struct {
	signing SigningKey
	keys    map[string][]byte
	issuer  string
	ttl     time.Duration
	clock   clock.Clock
	parser  *jwt.Parser
}

type accessClaims struct {
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

// NewJWTIssuer builds the issuer. The first key signs; every key verifies.
func NewJWTIssuer(keys []SigningKey, issuer string, ttl time.Duration, clk clock.Clock) (*JWTIssuer, error) {
	// An empty issuer would silently disable the "iss" check.
	if len(keys) == 0 || issuer == "" || ttl <= 0 {
		return nil, errors.New("auth: JWT issuer needs a signing key, an issuer and a positive TTL")
	}
	byID := make(map[string][]byte, len(keys))
	for _, k := range keys {
		byID[k.ID] = k.Secret
	}
	return &JWTIssuer{
		signing: keys[0], keys: byID, issuer: issuer, ttl: ttl, clock: clk,
		// Kiểm chặt: chỉ nhận HS256 (chặn trò đổi thuật toán thành "none"), đúng iss (token của dev không dùng được ở prod),
		// đúng aud, bắt buộc có exp, cho lệch đồng hồ 30 giây.
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithIssuer(issuer),
			jwt.WithAudience(Audience),
			jwt.WithExpirationRequired(),
			jwt.WithLeeway(tokenLeeway),
			jwt.WithTimeFunc(clk.Now),
		),
	}, nil
}

// Issue implements TokenIssuer. exp has whole-second precision, like the claim.
func (i *JWTIssuer) Issue(userID, sessionID string) (string, time.Time, error) {
	now := i.clock.Now().UTC().Truncate(time.Second)
	expires := now.Add(i.ttl)
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims{
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: i.issuer, Audience: jwt.ClaimStrings{Audience}, Subject: userID,
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(expires),
		},
	})
	t.Header[jwt.HeaderKeyID] = i.signing.ID
	signed, err := t.SignedString(i.signing.Secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}
	return signed, expires, nil
}

// Verify implements TokenIssuer.
func (i *JWTIssuer) Verify(token string) (Principal, error) {
	if token == "" || len(token) > maxAccessTokenLen {
		return Principal{}, ErrUnauthorized
	}
	var c accessClaims
	// Thư viện gọi lại hàm này để hỏi "dùng khóa nào kiểm chữ ký?". kid trong header cho biết khóa.
	_, err := i.parser.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header[jwt.HeaderKeyID].(string)
		key, ok := i.keys[kid]
		if !ok {
			return nil, errors.New("unknown kid")
		}
		return key, nil
	})
	switch {
	case err == nil && c.Subject != "" && c.SessionID != "":
		return Principal{UserID: c.Subject, SessionID: c.SessionID}, nil
	// The signature is checked before the claims, so "expired" is only reported
	// for a token we signed; it must not be wrong in any other way.
	case errors.Is(err, jwt.ErrTokenExpired) && !errors.Is(err, jwt.ErrTokenInvalidIssuer) &&
		!errors.Is(err, jwt.ErrTokenInvalidAudience) && !errors.Is(err, jwt.ErrTokenRequiredClaimMissing):
		return Principal{}, ErrTokenExpired
	default:
		return Principal{}, ErrUnauthorized
	}
}

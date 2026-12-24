package auth

// Kiểm Google ID token. Không được tin thông tin user do app gửi lên (ai cũng gọi API được bằng curl);
// chỉ tin nội dung có chữ ký của Google và phát hành cho đúng app của mình (claim aud).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/api/idtoken"
)

// Errors of Google verification.
var (
	// ErrInvalidGoogleToken: bad signature / issuer / audience / expired /
	// email not verified. The reason is in the wrapped error (logged, never sent).
	ErrInvalidGoogleToken = errors.New("auth: invalid google token")
	// ErrAccountConflict: the email belongs to a user without this Google identity.
	ErrAccountConflict = errors.New("auth: account conflict")
	// ErrReauthFailed: the reauth proof is missing, wrong, someone else's or too old.
	ErrReauthFailed = errors.New("auth: reauth failed")
	// ErrNotConfigured: Google sign-in has no GOOGLE_CLIENT_IDS.
	ErrNotConfigured = errors.New("auth: google sign-in not configured")
)

// GoogleClaims is what the service uses of a verified ID token.
type GoogleClaims struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	IssuedAt      time.Time
}

// GoogleVerifier verifies a Google ID token. Implementations return an error
// wrapping ErrInvalidGoogleToken for every rejection.
type GoogleVerifier interface {
	Verify(ctx context.Context, idToken string) (GoogleClaims, error)
}

// IDTokenVerifier is the real verifier (google.golang.org/api/idtoken).
//
// idtoken.Validate checks the signature (Google's published keys) and exp, but
// NOT the issuer, and it checks aud only against one value; with an empty
// audience it skips that check. So Verify calls it with an empty audience and
// checks iss and "aud in ClientIDs" itself, and requires email_verified.
type IDTokenVerifier struct {
	ClientIDs []string // GOOGLE_CLIENT_IDS of this environment

	validate func(ctx context.Context, token, audience string) (*idtoken.Payload, error) // test seam
}

var googleIssuers = []string{"accounts.google.com", "https://accounts.google.com"}

// Verify implements GoogleVerifier.
//
// aud là Web client ID, đúng giá trị `serverClientId` mà app truyền cho Credential Manager.
// Đăng nhập bị 401 invalid_google_token thường do hai bên cấu hình hai client ID khác nhau.
func (v *IDTokenVerifier) Verify(ctx context.Context, token string) (GoogleClaims, error) {
	validate := v.validate
	if validate == nil {
		validate = idtoken.Validate
	}
	p, err := validate(ctx, token, "")
	if err != nil {
		return GoogleClaims{}, fmt.Errorf("%w: %w", ErrInvalidGoogleToken, err)
	}
	bad := func(format string, a ...any) (GoogleClaims, error) {
		return GoogleClaims{}, fmt.Errorf("%w: %s", ErrInvalidGoogleToken, fmt.Sprintf(format, a...))
	}
	if !slices.Contains(googleIssuers, p.Issuer) {
		return bad("issuer %q", p.Issuer)
	}
	if !slices.Contains(v.ClientIDs, p.Audience) {
		return bad("audience %q is not a configured client id", p.Audience)
	}
	if p.Subject == "" {
		return bad("missing sub")
	}
	email, _ := p.Claims["email"].(string)
	if email == "" {
		return bad("missing email")
	}
	if !claimTrue(p.Claims["email_verified"]) {
		return bad("email not verified")
	}
	name, _ := p.Claims["name"].(string)
	return GoogleClaims{Subject: p.Subject, Email: email, EmailVerified: true, Name: name, IssuedAt: time.Unix(p.IssuedAt, 0)}, nil
}

// claimTrue reads a boolean claim that Google may send as a bool or as "true".
func claimTrue(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true")
	}
	return false
}

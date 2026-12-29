package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238's default, the only one every authenticator app knows
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Rombond/budgestify/backend/internal/store"
)

// Two-factor (ADR 0028): the codes of RFC 6238 with the settings every authenticator app assumes.
const (
	totpPeriod    = 30 // seconds
	totpSkew      = 1  // steps accepted before and after now, for clocks that differ
	recoveryCodes = 10
	// wrong codes of one User in codeFailWindow. Reached only by someone who has the password, and long enough that guessing
	// 6 digits stays hopeless.
	codeFailsPerUser = 20
	codeFailWindow   = 24 * time.Hour
)

// Errors of Two-factor.
var (
	ErrCodeRequired   = errors.New("a two-factor code is required")
	ErrCodeInvalid    = errors.New("wrong or used two-factor code")
	ErrTwoFactorState = errors.New("two-factor is not in the state this needs")
)

var base32Plain = base32.StdEncoding.WithPadding(base32.NoPadding)

// totp is the code of a time step.
func totp(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) //nolint:gosec // a time step is positive
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0xf
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:at+4])&0x7fffffff)%1_000_000)
}

// totpStep is the time step whose code this is, 0 for none.
func totpStep(secret []byte, code string, now time.Time) int64 {
	found, current := int64(0), now.Unix()/totpPeriod
	for step := current - totpSkew; step <= current+totpSkew; step++ {
		if subtle.ConstantTimeCompare([]byte(totp(secret, step)), []byte(code)) == 1 {
			found = step
		}
	}
	return found
}

// plainCode drops what people type or paste around a code.
func plainCode(code string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\u00a0", "").Replace(code))
}

func twoFactorContext(userID string) string { return "two-factor:" + userID }

// openSecret is the User's stored secret, sealed again when the server's key changed.
func (s *Service) openSecret(ctx context.Context, userID, sealed string) ([]byte, error) {
	text, stale, err := s.box.Open(sealed, twoFactorContext(userID))
	if err != nil {
		return nil, fmt.Errorf("two-factor secret: %w", err)
	}
	if stale {
		if err := s.st.ResealTwoFactor(ctx, userID, sealed, s.box.Seal(text, twoFactorContext(userID))); err != nil {
			return nil, err
		}
	}
	return base32Plain.DecodeString(text)
}

func (s *Service) reserveCode(userID string) (release func(), err error) {
	wait, release := s.codes.reserve(s.now(), limitedKey{key: userID, max: codeFailsPerUser})
	if wait > 0 {
		return nil, &RateLimitedError{RetryAfter: wait}
	}
	return release, nil
}

// spendCode checks a code of u, or one of their Recovery codes, and uses it up: ErrCodeInvalid, *RateLimitedError.
func (s *Service) spendCode(ctx context.Context, u User, code string) error {
	release, err := s.reserveCode(u.ID)
	if err != nil {
		return err
	}
	code = plainCode(code)
	if len(code) == 6 {
		t, err := s.st.TwoFactor(ctx, u.ID)
		if err != nil {
			return err
		}
		secret, err := s.openSecret(ctx, u.ID, t.Secret)
		if err != nil {
			return err
		}
		step := totpStep(secret, code, s.now())
		if step == 0 {
			return ErrCodeInvalid
		}
		err = s.st.UseTwoFactorStep(ctx, u.ID, step)
		if errors.Is(err, store.ErrNotFound) {
			return ErrCodeInvalid
		}
		if err != nil {
			return err
		}
	} else if err := s.st.UseRecoveryCode(ctx, u.ID, hashToken(code)); errors.Is(err, store.ErrNotFound) {
		return ErrCodeInvalid
	} else if err != nil {
		return err
	}
	release()
	return nil
}

// TwoFactorState is what a User sees of their Two-factor.
type TwoFactorState struct {
	Enabled, Required bool
	RecoveryCodesLeft int
}

// TwoFactorState returns u's.
func (s *Service) TwoFactorState(ctx context.Context, u User) (TwoFactorState, error) {
	n, err := s.st.RecoveryCodesLeft(ctx, u.ID)
	return TwoFactorState{Enabled: u.TwoFactor, Required: s.requireTwoFactor, RecoveryCodesLeft: n}, err
}

// MustTurnOnTwoFactor reports that this server wants Two-factor of u and that they do not have it yet. A User without a
// password only logs in through the provider, which has its own.
func (s *Service) MustTurnOnTwoFactor(u User) bool {
	return s.requireTwoFactor && u.PasswordHash != "" && !u.TwoFactor
}

// StartTwoFactor makes a secret for u's authenticator app; it changes nothing until ConfirmTwoFactor. token and current as
// in ChangePassword, same errors; ErrTwoFactorState when it is on.
func (s *Service) StartTwoFactor(ctx context.Context, u User, token, current string) (secret, uri string, err error) {
	if u.TwoFactor {
		return "", "", ErrTwoFactorState
	}
	if err := s.confirmUser(ctx, u, token, current); err != nil {
		return "", "", err
	}
	raw := make([]byte, sha1.Size)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	secret = base32Plain.EncodeToString(raw)
	err = s.st.StartTwoFactor(ctx, u.ID, s.box.Seal(secret, twoFactorContext(u.ID)))
	if errors.Is(err, store.ErrNotFound) {
		return "", "", ErrTwoFactorState
	}
	// spaces as %20: some apps show the + of a form
	return secret, "otpauth://totp/" + url.PathEscape("Budgestify:"+u.Login) + "?secret=" + secret + "&issuer=Budgestify", err
}

// ConfirmTwoFactor turns u's Two-factor on with a first code and returns their Recovery codes: ErrTwoFactorState when it
// was not started, ErrCodeInvalid, *RateLimitedError.
func (s *Service) ConfirmTwoFactor(ctx context.Context, u User, code string) ([]string, error) {
	t, err := s.st.TwoFactor(ctx, u.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && t.Confirmed) {
		return nil, ErrTwoFactorState
	}
	if err != nil {
		return nil, err
	}
	release, err := s.reserveCode(u.ID)
	if err != nil {
		return nil, err
	}
	secret, err := s.openSecret(ctx, u.ID, t.Secret)
	if err != nil {
		return nil, err
	}
	step := totpStep(secret, plainCode(code), s.now())
	if step == 0 {
		return nil, ErrCodeInvalid
	}
	release()
	codes, hashes := make([]string, recoveryCodes), make([]string, recoveryCodes)
	for i := range codes {
		raw := make([]byte, 10) // 80 bits: a plain hash is enough to store it
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		c := base32Plain.EncodeToString(raw)
		codes[i], hashes[i] = c[:4]+"-"+c[4:8]+"-"+c[8:12]+"-"+c[12:], hashToken(c)
	}
	err = s.st.ConfirmTwoFactor(ctx, u.ID, t.Secret, step, hashes, s.now().Unix())
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrTwoFactorState
	}
	return codes, err
}

// DisableTwoFactor turns u's Two-factor off: errors as ChangePassword, ErrCodeInvalid, ErrTwoFactorState when it is off.
func (s *Service) DisableTwoFactor(ctx context.Context, u User, token, current, code string) error {
	if !u.TwoFactor {
		return ErrTwoFactorState
	}
	if err := s.confirmUser(ctx, u, token, current); err != nil {
		return err
	}
	if err := s.spendCode(ctx, u, code); err != nil {
		return err
	}
	return s.st.DisableTwoFactor(ctx, u.ID)
}

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB uint32 = 32 * 1024 // 32 MiB: strong resistance with low Host daemon RAM footprint
	argonTime      uint32 = 3
	argonThreads   uint8  = 1
	argonKeyLen    uint32 = 32
	argonSaltLen          = 16

	// Unambiguous uppercase alphanumeric alphabet (excludes 0/O, 1/I/L).
	accessCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

// HashPassword hashes a plaintext password with Argon2id and a 16-byte CSPRNG salt.
func HashPassword(password string) (string, error) {
	if len(password) == 0 {
		return "", errors.New("auth: password must not be empty")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemoryKiB,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyPassword verifies a plaintext password against a PHC-encoded Argon2id hash in constant time.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("auth: invalid argon2id hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("auth: unsupported argon2id version")
	}

	mem, timeCost, threads, err := parseArgonParams(parts[3])
	if err != nil {
		return false, err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("auth: decode salt: %w", err)
	}
	wantHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(wantHash) == 0 {
		return false, errors.New("auth: decode hash failed")
	}

	gotHash := argon2.IDKey([]byte(password), salt, timeCost, mem, threads, uint32(len(wantHash)))
	return subtle.ConstantTimeCompare(gotHash, wantHash) == 1, nil
}

func parseArgonParams(raw string) (mem uint32, timeCost uint32, threads uint8, err error) {
	fields := strings.Split(raw, ",")
	if len(fields) != 3 {
		return 0, 0, 0, errors.New("auth: invalid argon2id params")
	}
	for _, f := range fields {
		kv := strings.SplitN(f, "=", 2)
		if len(kv) != 2 {
			return 0, 0, 0, errors.New("auth: malformed argon2id param")
		}
		n, parseErr := strconv.ParseUint(kv[1], 10, 32)
		if parseErr != nil || n == 0 {
			return 0, 0, 0, errors.New("auth: invalid argon2id numeric param")
		}
		switch kv[0] {
		case "m":
			mem = uint32(n)
		case "t":
			timeCost = uint32(n)
		case "p":
			if n > 255 {
				return 0, 0, 0, errors.New("auth: invalid argon2id threads")
			}
			threads = uint8(n)
		default:
			return 0, 0, 0, errors.New("auth: unknown argon2id param")
		}
	}
	if mem == 0 || timeCost == 0 || threads == 0 {
		return 0, 0, 0, errors.New("auth: incomplete argon2id params")
	}
	return mem, timeCost, threads, nil
}

// GenerateAccessCode mints a human-readable, high-entropy 12-character code (XXXX-XXXX-XXXX).
func GenerateAccessCode() (string, error) {
	maxIdx := big.NewInt(int64(len(accessCodeAlphabet)))
	var b strings.Builder
	b.Grow(14)
	for i := 0; i < 12; i++ {
		if i == 4 || i == 8 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", fmt.Errorf("auth: generate access code: %w", err)
		}
		b.WriteByte(accessCodeAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// NormalizeAccessCode strips whitespace/hyphens and uppercases a dynamic access code for comparison.
func NormalizeAccessCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CompareAccessCodes checks two dynamic access codes in constant time after normalization.
func CompareAccessCodes(candidate, active string) bool {
	a := NormalizeAccessCode(candidate)
	b := NormalizeAccessCode(active)
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// GenerateOpaqueToken creates a 256-bit random session token and its SHA-256 hex digest.
func GenerateOpaqueToken() (rawToken string, tokenHash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("auth: generate session token: %w", err)
	}
	rawToken = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(rawToken))
	return rawToken, hex.EncodeToString(sum[:]), nil
}

// SignSessionCookie returns "<rawToken>.<base64url(hmac-sha256(secret, rawToken))>".
func SignSessionCookie(secret []byte, rawToken string) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(rawToken))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return rawToken + "." + sig
}

// VerifySessionCookie verifies the HMAC signature on a session cookie value and returns its SHA-256 token hash.
func VerifySessionCookie(secret []byte, cookieValue string) (rawToken string, tokenHash string, ok bool) {
	parts := strings.Split(cookieValue, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	rawToken = parts[0]
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", false
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(rawToken))
	wantSig := mac.Sum(nil)
	if subtle.ConstantTimeCompare(gotSig, wantSig) != 1 {
		return "", "", false
	}
	sum := sha256.Sum256([]byte(rawToken))
	return rawToken, hex.EncodeToString(sum[:]), true
}

// GenerateSigningKey returns a fresh 32-byte CSPRNG key for HMAC cookie signing.
func GenerateSigningKey() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("auth: generate signing key: %w", err)
	}
	return key, nil
}

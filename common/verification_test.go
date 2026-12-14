package common

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestVerificationCodeDiscardsAfterTooManyWrongAttempts protects the limit that
// stops a six-character code from being guessed for the whole validity window.
func TestVerificationCodeDiscardsAfterTooManyWrongAttempts(t *testing.T) {
	const key = "guess-limit@example.com"
	const code = "abc123"
	DeleteKey(key, PasswordResetPurpose)
	RegisterVerificationCodeWithKey(key, code, PasswordResetPurpose)
	t.Cleanup(func() { DeleteKey(key, PasswordResetPurpose) })

	for range verificationMaxFailedAttempts - 1 {
		assert.False(t, VerifyCodeWithKey(key, "wrong1", PasswordResetPurpose))
	}
	// The right code still works while the limit has not been reached.
	assert.True(t, VerifyCodeWithKey(key, code, PasswordResetPurpose))

	// ConsumeCodeWithKey counts wrong attempts too and discards the code.
	DeleteKey(key, PasswordResetPurpose)
	RegisterVerificationCodeWithKey(key, code, PasswordResetPurpose)
	for range verificationMaxFailedAttempts {
		assert.False(t, ConsumeCodeWithKey(key, "wrong1", PasswordResetPurpose))
	}
	assert.False(t, ConsumeCodeWithKey(key, code, PasswordResetPurpose), "the code is gone after too many wrong attempts")

	// A new code for the same key starts from zero again.
	RegisterVerificationCodeWithKey(key, "def456", PasswordResetPurpose)
	assert.True(t, ConsumeCodeWithKey(key, "def456", PasswordResetPurpose))
}

func TestEncryptDecryptSecretRoundTrip(t *testing.T) {
	prevSecret := CryptoSecret
	CryptoSecret = "unit-test-crypto-secret-value"
	t.Cleanup(func() { CryptoSecret = prevSecret })

	enc, err := EncryptSecret("sk-live-payment-secret")
	require.NoError(t, err)
	assert.NotEqual(t, "sk-live-payment-secret", enc)
	assert.Contains(t, enc, secretBoxPrefix)

	// Re-encrypting an already-encrypted payload is a no-op.
	encAgain, err := EncryptSecret(enc)
	require.NoError(t, err)
	assert.Equal(t, enc, encAgain)

	dec, err := DecryptSecret(enc)
	require.NoError(t, err)
	assert.Equal(t, "sk-live-payment-secret", dec)

	// Legacy plaintext values pass through unchanged.
	legacy, err := DecryptSecret("legacy-plaintext-key")
	require.NoError(t, err)
	assert.Equal(t, "legacy-plaintext-key", legacy)
}

func TestValidateTOTPCodeWithStepRejectsReplay(t *testing.T) {
	key, err := GenerateTOTPSecret("alice")
	require.NoError(t, err)

	baseTime := time.Unix(1_700_000_100, 0)
	code, err := totp.GenerateCode(key.Secret(), baseTime)
	require.NoError(t, err)

	step, ok := validateTOTPCodeAtTime(key.Secret(), code, 0, baseTime)
	require.True(t, ok)
	assert.Equal(t, baseTime.Unix()/30, step)

	// Replaying the same code against lastUsedStep >= step must fail.
	_, ok = validateTOTPCodeAtTime(key.Secret(), code, step, baseTime)
	assert.False(t, ok)

	// Next 30-second window succeeds and advances the step.
	nextTime := baseTime.Add(30 * time.Second)
	nextCode, err := totp.GenerateCode(key.Secret(), nextTime)
	require.NoError(t, err)
	nextStep, ok := validateTOTPCodeAtTime(key.Secret(), nextCode, step, nextTime)
	require.True(t, ok)
	assert.Equal(t, step+1, nextStep)
}

func TestRedisVerificationCodeAndCooldown(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	prevRDB, prevEnabled := RDB, RedisEnabled
	RDB, RedisEnabled = client, true
	t.Cleanup(func() {
		RDB, RedisEnabled = prevRDB, prevEnabled
	})

	const key = "redis-user@example.com"
	RegisterVerificationCodeWithKey(key, "123456", EmailVerificationPurpose)
	// Wrong attempts discard the code after reaching the cap.
	for range verificationMaxFailedAttempts {
		assert.False(t, ConsumeCodeWithKey(key, "000000", EmailVerificationPurpose))
	}
	assert.False(t, ConsumeCodeWithKey(key, "123456", EmailVerificationPurpose))

	// Fresh code is single-use via ConsumeCodeWithKey.
	RegisterVerificationCodeWithKey(key, "654321", EmailVerificationPurpose)
	assert.True(t, VerifyCodeWithKey(key, "654321", EmailVerificationPurpose))
	assert.True(t, ConsumeCodeWithKey(key, "654321", EmailVerificationPurpose))
	assert.False(t, ConsumeCodeWithKey(key, "654321", EmailVerificationPurpose))

	// Cooldown blocks immediate resends and unlocks after ReleaseVerificationCooldown.
	assert.True(t, AcquireVerificationCooldown(key, EmailVerificationPurpose, 30*time.Second))
	assert.False(t, AcquireVerificationCooldown(key, EmailVerificationPurpose, 30*time.Second))
	ReleaseVerificationCooldown(key, EmailVerificationPurpose)
	assert.True(t, AcquireVerificationCooldown(key, EmailVerificationPurpose, 30*time.Second))
}

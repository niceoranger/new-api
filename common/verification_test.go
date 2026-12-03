package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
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

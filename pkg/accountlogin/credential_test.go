package accountlogin

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCredentialLine(t *testing.T) {
	const secret = "JBSWY3DPEHPK3PXP"
	cred, err := ParseCredentialLine("user@example.com----p@ss-word----" + secret)
	require.NoError(t, err)
	assert.Equal(t, "user@example.com", cred.Email)
	assert.Equal(t, "p@ss-word", cred.Password)
	assert.Equal(t, secret, cred.TOTPSecret)
	code, err := cred.TOTPCode(time.Unix(0, 0))
	require.NoError(t, err)
	assert.Len(t, code, 6)

	jsonLine, err := common.Marshal(map[string]string{
		"email":       "json@example.com",
		"password":    "json-pass",
		"totp_secret": secret,
	})
	require.NoError(t, err)
	cred, err = ParseCredentialLine(string(jsonLine))
	require.NoError(t, err)
	assert.Equal(t, "json@example.com", cred.Email)
	assert.Equal(t, "json-pass", cred.Password)
	assert.Equal(t, secret, cred.TOTPSecret)

	cred, err = ParseCredentialLine("uri@example.com----pass----otpauth://totp/Test:uri@example.com?secret=" + secret + "&issuer=Test")
	require.NoError(t, err)
	assert.Equal(t, secret, cred.TOTPSecret)

	cred, err = ParseCredentialLine("dash@example.com—p@ss—word—" + secret)
	require.NoError(t, err)
	assert.Equal(t, "dash@example.com", cred.Email)
	assert.Equal(t, "p@ss—word", cred.Password)
	assert.Equal(t, secret, cred.TOTPSecret)

	cred, err = ParseCredentialLine("endash@example.com–pass–" + secret)
	require.NoError(t, err)
	assert.Equal(t, "endash@example.com", cred.Email)
	assert.Equal(t, "pass", cred.Password)
	assert.Equal(t, secret, cred.TOTPSecret)

	cred, err = ParseCredentialLine("totp-only@example.com----pass")
	require.NoError(t, err)
	assert.Empty(t, cred.TOTPSecret)

	for name, line := range map[string]string{
		"empty":       "   ",
		"no parts":    "user@example.com",
		"bad email":   "user----pass",
		"no password": "user@example.com----",
		"bad json":    `{"email":`,
		"bad totp":    "user@example.com----pass----not-base32!",
		"bad em dash": "user@example.com—pass—not-base32!",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseCredentialLine(line)
			require.Error(t, err)
		})
	}
}

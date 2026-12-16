package accountlogin

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/pquerna/otp/totp"
)

// Credential is one account login input. Password and TOTPSecret are used only
// for this login and are never written to output files or logs.
type Credential struct {
	Email      string
	Password   string
	TOTPSecret string
}

type credentialJSON struct {
	Email      string `json:"email"`
	Password   string `json:"password"`
	TOTPSecret string `json:"totp_secret"`
	TwoFA      string `json:"2fa_secret"`
}

// ParseCredentialLine parses one input line. The line is either
// email----password----totp_secret (the trailing TOTP secret is optional), or a
// JSON object with email, password and totp_secret/2fa_secret.
func ParseCredentialLine(line string) (Credential, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Credential{}, errors.New("empty credential line")
	}
	var email, pass, secret string
	if strings.HasPrefix(line, "{") {
		var parsed credentialJSON
		if err := common.UnmarshalJsonStr(line, &parsed); err != nil {
			return Credential{}, errors.New("credential line is not valid JSON")
		}
		email = strings.TrimSpace(parsed.Email)
		pass = parsed.Password
		secret = parsed.TOTPSecret
		if secret == "" {
			secret = parsed.TwoFA
		}
	} else {
		parts := strings.SplitN(line, "----", 3)
		if len(parts) < 2 {
			return Credential{}, errors.New("credential line must be email----password----2fa_secret")
		}
		email = strings.TrimSpace(parts[0])
		pass = parts[1]
		if len(parts) == 3 {
			secret = parts[2]
		}
	}
	if !strings.Contains(email, "@") || strings.TrimSpace(email) != email {
		return Credential{}, errors.New("credential email is invalid")
	}
	if pass == "" {
		return Credential{}, errors.New("credential password is empty")
	}
	secret, err := normalizeTOTPSecret(secret)
	if err != nil {
		return Credential{}, err
	}
	return Credential{Email: email, Password: pass, TOTPSecret: secret}, nil
}

func normalizeTOTPSecret(raw string) (string, error) {
	secret := strings.TrimSpace(raw)
	if secret == "" {
		return "", nil
	}
	if strings.HasPrefix(strings.ToLower(secret), "otpauth://") {
		parsed, err := url.Parse(secret)
		if err != nil {
			return "", errors.New("TOTP secret URI is invalid")
		}
		secret = parsed.Query().Get("secret")
		if secret == "" {
			return "", errors.New("TOTP secret URI has no secret")
		}
	}
	secret = strings.ToUpper(secret)
	secret = strings.NewReplacer(" ", "", "-", "").Replace(secret)
	if _, err := totp.GenerateCode(secret, time.Now()); err != nil {
		return "", errors.New("TOTP secret is invalid")
	}
	return secret, nil
}

// TOTPCode generates the current six-digit code for the credential's secret.
func (c Credential) TOTPCode(now time.Time) (string, error) {
	if c.TOTPSecret == "" {
		return "", errors.New("no TOTP secret available")
	}
	code, err := totp.GenerateCode(c.TOTPSecret, now)
	if err != nil {
		return "", errors.New("TOTP secret is invalid")
	}
	return code, nil
}

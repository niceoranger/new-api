package accountlogin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type pageInput struct {
	Tag          string `json:"tag"`
	Type         string `json:"type"`
	Name         string `json:"name"`
	ID           string `json:"id"`
	Placeholder  string `json:"placeholder"`
	Autocomplete string `json:"autocomplete"`
	InputMode    string `json:"inputmode"`
	MaxLength    int    `json:"maxlength"`
	Aria         string `json:"aria"`
	Value        string `json:"value"`
}

type pageAction struct {
	Text     string `json:"text"`
	Type     string `json:"type"`
	Tag      string `json:"tag"`
	Disabled bool   `json:"disabled"`
}

type pageSnapshot struct {
	URL      string       `json:"url"`
	Title    string       `json:"title"`
	Ready    string       `json:"ready"`
	Inputs   []pageInput  `json:"inputs"`
	Actions  []pageAction `json:"actions"`
	BodyText string       `json:"bodyText"`
}

const pageSnapshotExpression = `(() => {
  const visible = (el) => {
    if (!el) return false;
    const style = window.getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };
  const inputs = Array.from(document.querySelectorAll('input, textarea')).filter(visible).map((el) => ({
    tag: el.tagName.toLowerCase(),
    type: (el.getAttribute('type') || (el.tagName.toLowerCase() === 'textarea' ? 'textarea' : 'text')).toLowerCase(),
    name: el.getAttribute('name') || '',
    id: el.id || '',
    placeholder: el.getAttribute('placeholder') || '',
    autocomplete: (el.getAttribute('autocomplete') || '').toLowerCase(),
    inputmode: (el.getAttribute('inputmode') || '').toLowerCase(),
    maxlength: el.maxLength || 0,
    aria: el.getAttribute('aria-label') || '',
    value: el.value || ''
  }));
  const actions = Array.from(document.querySelectorAll('button, [role="button"], input[type="submit"], a[href], [role="link"]')).filter(visible).map((el) => ({
    text: (el.innerText || el.value || el.getAttribute('aria-label') || '').trim().slice(0, 120),
    type: (el.getAttribute('type') || '').toLowerCase(),
    tag: el.tagName.toLowerCase(),
    disabled: !!el.disabled
  }));
  const bodyText = document.body ? (document.body.innerText || '').slice(0, 4000) : '';
  return JSON.stringify({
    url: location.href,
    title: document.title || '',
    ready: document.readyState || '',
    inputs: inputs,
    actions: actions,
    bodyText: bodyText
  });
})()`

// LoginCodex logs in to a ChatGPT/Codex account in a local Chrome/Chromium
// browser, completes the Codex OAuth PKCE flow, and returns a Codex auth.json
// credential. Passwords and TOTP secrets are only used in memory.
func LoginCodex(ctx context.Context, cred Credential, opts Options) (*CodexLoginResult, error) {
	opts = opts.withDefaults()
	if strings.TrimSpace(cred.Email) == "" || cred.Password == "" {
		return nil, errors.New("email and password are required")
	}
	verifier, challenge, err := generatePKCE()
	if err != nil {
		return nil, err
	}
	state, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	loginCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	session, err := launchBrowser(loginCtx, opts)
	if err != nil {
		return nil, err
	}
	defer session.Close()

	if err := session.navigate(loginCtx, codexAuthorizeURL(opts, state, challenge)); err != nil {
		return nil, err
	}
	code, err := driveCodexLogin(loginCtx, session, opts, cred, state)
	if err != nil {
		return nil, err
	}
	exchangeCtx, exchangeCancel := context.WithTimeout(ctx, 45*time.Second)
	defer exchangeCancel()
	return exchangeCodexCode(exchangeCtx, opts, code, verifier)
}

type loginDriver struct {
	session      *browserSession
	opts         Options
	cred         Credential
	state        string
	lastKind     string
	lastActionAt time.Time
	lastTOTP     string
	lastTOTPAt   time.Time
	totpAttempts int
	emailStuckAt time.Time
	challengeAt  time.Time
	methodClicks map[string]time.Time
	lastProgress string
}

func (d *loginDriver) progress(message string) {
	if d.opts.Progress == nil || message == "" || message == d.lastProgress {
		return
	}
	d.lastProgress = message
	d.opts.Progress(message)
}

func driveCodexLogin(ctx context.Context, session *browserSession, opts Options, cred Credential, state string) (string, error) {
	driver := &loginDriver{
		session:      session,
		opts:         opts,
		cred:         cred,
		state:        state,
		methodClicks: make(map[string]time.Time),
	}
	for {
		if err := ctx.Err(); err != nil {
			if driver.lastProgress != "" {
				return "", fmt.Errorf("login timed out at %s", driver.lastProgress)
			}
			return "", errors.New("login timed out")
		}
		for _, seen := range session.seenURLSnapshot() {
			if code, done, err := callbackFromURL(seen, opts.RedirectURI, state); done {
				return code, err
			}
		}
		raw, err := session.evaluateString(ctx, pageSnapshotExpression)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			if !sleepContext(ctx, 350*time.Millisecond) {
				return "", ctx.Err()
			}
			continue
		}
		var snap pageSnapshot
		if raw != "" {
			if err := common.UnmarshalJsonStr(raw, &snap); err != nil {
				if !sleepContext(ctx, 350*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
		}
		if snap.URL != "" {
			if code, done, err := callbackFromURL(snap.URL, opts.RedirectURI, state); done {
				return code, err
			}
		}
		if isDeviceLimitPage(snap) {
			return "", errors.New("device limit reached: OpenAI counts this browser as a device that already holds its limit of paid accounts")
		}
		emailInput, passwordInput, otpInput := classifyLoginInputs(snap)
		if emailInput == nil && passwordInput == nil && otpInput == nil && isVerificationChallenge(snap) {
			if driver.challengeAt.IsZero() {
				driver.challengeAt = time.Now()
			}
			if time.Since(driver.challengeAt) >= opts.ChallengeGrace {
				return "", errors.New("verification challenge detected (Cloudflare/CAPTCHA); manual verification is required")
			}
			if !sleepContext(ctx, 400*time.Millisecond) {
				return "", ctx.Err()
			}
			continue
		}
		driver.challengeAt = time.Time{}

		now := time.Now()
		switch {
		case passwordInput != nil:
			driver.progress("password")
			driver.emailStuckAt = time.Time{}
			if driver.lastKind == "password" && now.Sub(driver.lastActionAt) < 2*time.Second {
				if !sleepContext(ctx, 400*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			if err := fillAndSubmit(ctx, session, "password", cred.Password); err != nil {
				if !sleepContext(ctx, 400*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			driver.lastKind, driver.lastActionAt = "password", now
			if !sleepContext(ctx, 650*time.Millisecond) {
				return "", ctx.Err()
			}
		case otpInput != nil:
			if cred.TOTPSecret == "" {
				return "", errors.New("account requires TOTP but no 2FA secret was provided")
			}
			driver.progress("totp")
			driver.emailStuckAt = time.Time{}
			if driver.lastKind == "totp" && driver.lastTOTP != "" && now.Sub(driver.lastTOTPAt) < 2*time.Second {
				if !sleepContext(ctx, 400*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			code, err := cred.TOTPCode(now)
			if err != nil {
				return "", err
			}
			if code == driver.lastTOTP && now.Sub(driver.lastTOTPAt) < 25*time.Second {
				if driver.lastTOTPAt.Add(25*time.Second).After(now) && driver.totpAttempts > 0 {
					if !sleepContext(ctx, 500*time.Millisecond) {
						return "", ctx.Err()
					}
					continue
				}
			}
			if driver.totpAttempts >= 3 {
				return "", errors.New("TOTP code was rejected")
			}
			if err := fillAndSubmit(ctx, session, "otp", code); err != nil {
				if !sleepContext(ctx, 400*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			driver.lastKind, driver.lastActionAt = "totp", now
			driver.lastTOTP, driver.lastTOTPAt = code, now
			driver.totpAttempts++
			if !sleepContext(ctx, 700*time.Millisecond) {
				return "", ctx.Err()
			}
		case emailInput != nil:
			driver.progress("email")
			driver.emailStuckAt = time.Time{}
			if driver.lastKind == "email" && now.Sub(driver.lastActionAt) < 2*time.Second {
				if !sleepContext(ctx, 400*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			if err := fillAndSubmit(ctx, session, "email", cred.Email); err != nil {
				if !sleepContext(ctx, 400*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			driver.lastKind, driver.lastActionAt = "email", now
			if !sleepContext(ctx, 650*time.Millisecond) {
				return "", ctx.Err()
			}
		default:
			if clicked, err := clickVerificationMethod(ctx, session, snap); err == nil && clicked != "" {
				key := snap.URL + "|" + clicked
				if at, seen := driver.methodClicks[key]; seen && now.Sub(at) < 3*time.Second {
					if !sleepContext(ctx, 350*time.Millisecond) {
						return "", ctx.Err()
					}
					continue
				}
				if len(driver.methodClicks) >= 8 {
					return "", errors.New("could not reach a supported verification method")
				}
				driver.methodClicks[key] = now
				driver.progress("verification method")
				if !sleepContext(ctx, 700*time.Millisecond) {
					return "", ctx.Err()
				}
				continue
			}
			if mentionsEmailVerification(snap) {
				if driver.emailStuckAt.IsZero() {
					driver.emailStuckAt = now
				}
				if now.Sub(driver.emailStuckAt) >= 4*time.Second {
					return "", errors.New("email verification code is required; only authenticator TOTP is supported")
				}
			}
			if !sleepContext(ctx, 400*time.Millisecond) {
				return "", ctx.Err()
			}
		}
	}
}

func classifyLoginInputs(snap pageSnapshot) (email, password, otp *pageInput) {
	for index := range snap.Inputs {
		input := &snap.Inputs[index]
		kind := classifyInput(*input)
		switch kind {
		case "password":
			if password == nil {
				password = input
			}
		case "otp":
			if otp == nil {
				otp = input
			}
		case "email":
			if email == nil {
				email = input
			}
		}
	}
	if email == nil && password == nil && otp == nil {
		lowerBody := strings.ToLower(snap.BodyText)
		for index := range snap.Inputs {
			input := &snap.Inputs[index]
			if kind := classifyInput(*input); kind != "" {
				continue
			}
			if input.Type != "text" || input.Tag == "textarea" {
				continue
			}
			text := strings.ToLower(input.Name + " " + input.ID + " " + input.Placeholder + " " + input.Aria + " " + input.Autocomplete)
			switch {
			case strings.Contains(lowerBody, "password") || strings.Contains(lowerBody, "密码") || strings.Contains(lowerBody, "パスワード"):
				password = input
			case strings.Contains(lowerBody, "email") || strings.Contains(lowerBody, "邮箱") || strings.Contains(lowerBody, "メール"):
				email = input
			case strings.Contains(text, "code") || strings.Contains(text, "otp"):
				otp = input
			}
			if email != nil || password != nil || otp != nil {
				break
			}
		}
	}
	return email, password, otp
}

func classifyInput(input pageInput) string {
	inputType := strings.ToLower(strings.TrimSpace(input.Type))
	if inputType == "password" {
		return "password"
	}
	text := strings.ToLower(strings.Join([]string{
		input.Name, input.ID, input.Placeholder, input.Aria, input.Autocomplete,
	}, " "))
	if strings.Contains(input.Autocomplete, "one-time-code") {
		return "otp"
	}
	if input.MaxLength >= 4 && input.MaxLength <= 8 {
		if input.InputMode == "numeric" || inputType == "tel" || inputType == "number" || containsOTPWord(text) {
			return "otp"
		}
	}
	if containsOTPWord(text) && (inputType == "text" || inputType == "tel" || inputType == "number") {
		return "otp"
	}
	if inputType == "email" || strings.Contains(text, "email") || strings.Contains(text, "e-mail") ||
		strings.Contains(text, "邮箱") || strings.Contains(text, "メール") {
		return "email"
	}
	if inputType == "text" && (strings.Contains(text, "username") || strings.Contains(text, "account") || strings.Contains(text, "login")) {
		return "email"
	}
	return ""
}

func containsOTPWord(text string) bool {
	for _, word := range []string{"code", "otp", "verification", "verify", "验证码", "驗證碼", "コード"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func fillAndSubmit(ctx context.Context, session *browserSession, kind, value string) error {
	kindJSON, err := common.Marshal(kind)
	if err != nil {
		return err
	}
	valueJSON, err := common.Marshal(value)
	if err != nil {
		return err
	}
	expression := fmt.Sprintf(`(() => {
  const kind = %s;
  const value = %s;
  const visible = (el) => {
    if (!el) return false;
    const style = window.getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };
  const classify = (el) => {
    const type = (el.getAttribute('type') || 'text').toLowerCase();
    const text = [el.getAttribute('name'), el.id, el.getAttribute('placeholder'), el.getAttribute('aria-label'), el.getAttribute('autocomplete')].join(' ').toLowerCase();
    if (type === 'password') return 'password';
    if ((el.getAttribute('autocomplete') || '').toLowerCase().includes('one-time-code')) return 'otp';
    const max = el.maxLength || 0;
    const inputmode = (el.getAttribute('inputmode') || '').toLowerCase();
    const otpWord = /code|otp|verif|验证码|驗證碼|コード/.test(text);
    if (max >= 4 && max <= 8 && (inputmode === 'numeric' || type === 'tel' || type === 'number' || otpWord)) return 'otp';
    if (otpWord && (type === 'text' || type === 'tel' || type === 'number')) return 'otp';
    if (type === 'email' || /email|e-mail|邮箱|メール/.test(text)) return 'email';
    if (type === 'text' && /username|account|login/.test(text)) return 'email';
    return '';
  };
  const inputs = Array.from(document.querySelectorAll('input, textarea')).filter(visible).filter((el) => !el.disabled);
  const input = inputs.find((el) => classify(el) === kind);
  if (!input) return JSON.stringify({filled: false, clicked: ''});
  const proto = input.tagName.toLowerCase() === 'textarea' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  const descriptor = Object.getOwnPropertyDescriptor(proto, 'value');
  if (descriptor && descriptor.set) descriptor.set.call(input, value);
  else input.value = value;
  input.dispatchEvent(new Event('input', {bubbles: true}));
  input.dispatchEvent(new Event('change', {bubbles: true}));
  try { input.focus(); } catch (e) {}
  const skip = /google|apple|microsoft|github|sign up|create account|register|passkey|forgot|reset|phone|sso|use another|more options/i;
  const prefer = /continue|log ?in|sign ?in|verify|next|submit|confirm|继续|登录|验证|下一步|确认|登入|驗證|ログイン|続行|次へ|continuar|continuer|продолжить/i;
  const all = Array.from(document.querySelectorAll('button, input[type="submit"]')).filter(visible).filter((el) => !el.disabled);
  const submitButtons = all.filter((el) => (el.getAttribute('type') || '').toLowerCase() === 'submit');
  let button = null;
  for (const candidate of (submitButtons.length ? submitButtons : all)) {
    const text = (candidate.innerText || candidate.value || candidate.getAttribute('aria-label') || '').trim();
    if (skip.test(text)) continue;
    if (prefer.test(text) || submitButtons.length > 0) { button = candidate; break; }
  }
  if (!button) {
    for (const candidate of all) {
      const text = (candidate.innerText || candidate.value || candidate.getAttribute('aria-label') || '').trim();
      if (!skip.test(text)) { button = candidate; break; }
    }
  }
  let clicked = '';
  if (button) {
    clicked = (button.innerText || button.value || button.getAttribute('aria-label') || '').trim().slice(0, 80);
    button.click();
  } else {
    const form = input.closest('form');
    if (form) {
      if (typeof form.requestSubmit === 'function') form.requestSubmit();
      else form.dispatchEvent(new Event('submit', {bubbles: true, cancelable: true}));
      clicked = 'form';
    } else {
      input.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true}));
      input.dispatchEvent(new KeyboardEvent('keyup', {key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true}));
      clicked = 'enter';
    }
  }
  return JSON.stringify({filled: true, clicked: clicked});
})()`, string(kindJSON), string(valueJSON))
	raw, err := session.evaluateString(ctx, expression)
	if err != nil {
		return err
	}
	var outcome struct {
		Filled bool `json:"filled"`
	}
	if err := common.UnmarshalJsonStr(raw, &outcome); err != nil || !outcome.Filled {
		return fmt.Errorf("could not find the %s field", kind)
	}
	return nil
}

const methodPatterns = `[
  "authenticator|verification app|one-time code|验证器|身份验证器|认证应用|驗證器|認證應用|認証アプリ|aplicación de autenticación|application d'authentification|приложение-аутентификатор",
  "try another way|use another method|another method|other verification|more options|验证选项|尝试其他方法|使用其他方式|更多选项|更多選項|其他验证方式|別的驗證方式|別の方法|他の方法|使用其他方式|más opciones|otra forma|essayer une autre méthode|другой способ|дополнительные параметры",
  "^(continue|confirm|allow|approve|authorize|log ?in|sign ?in|继续|登录|确认|验证|同意|授权|授權|続行|ログイン|continuar|continuer|продолжить)$"
]`

func clickVerificationMethod(ctx context.Context, session *browserSession, snap pageSnapshot) (string, error) {
	if len(snap.Actions) == 0 {
		return "", nil
	}
	expression := `(() => {
  const patterns = ` + methodPatterns + `.map((value) => new RegExp(value, 'i'));
  const visible = (el) => {
    if (!el) return false;
    const style = window.getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };
  const candidates = Array.from(document.querySelectorAll('button, [role="button"], input[type="submit"], a[href], [role="link"]')).filter(visible).filter((el) => !el.disabled);
  for (const pattern of patterns) {
    for (const el of candidates) {
      const text = (el.innerText || el.value || el.getAttribute('aria-label') || '').trim();
      if (!text || !pattern.test(text)) continue;
      el.click();
      return JSON.stringify({clicked: text.slice(0, 80)});
    }
  }
  return JSON.stringify({clicked: ''});
})()`
	raw, err := session.evaluateString(ctx, expression)
	if err != nil {
		return "", err
	}
	var outcome struct {
		Clicked string `json:"clicked"`
	}
	if err := common.UnmarshalJsonStr(raw, &outcome); err != nil {
		return "", nil
	}
	return strings.TrimSpace(outcome.Clicked), nil
}

func callbackFromURL(rawURL, redirectURI, wantState string) (string, bool, error) {
	seen, err := url.Parse(rawURL)
	if err != nil || seen.Scheme == "" || seen.Host == "" {
		return "", false, nil
	}
	target, err := url.Parse(redirectURI)
	if err != nil {
		return "", false, nil
	}
	if !strings.EqualFold(seen.Scheme, target.Scheme) || !strings.EqualFold(seen.Host, target.Host) || seen.Path != target.Path {
		return "", false, nil
	}
	query := seen.Query()
	if code := strings.TrimSpace(query.Get("error")); code != "" {
		if isSafeErrorCode(code) {
			return "", true, fmt.Errorf("login was refused: %s", code)
		}
		return "", true, errors.New("login was refused")
	}
	authCode := strings.TrimSpace(query.Get("code"))
	if authCode == "" {
		return "", false, nil
	}
	if state := strings.TrimSpace(query.Get("state")); state != "" && wantState != "" && state != wantState {
		return "", true, errors.New("login callback state did not match")
	}
	return authCode, true, nil
}

func isSafeErrorCode(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, ch := range value {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' || ch == '.' {
			continue
		}
		return false
	}
	return true
}

func isVerificationChallenge(snap pageSnapshot) bool {
	text := strings.ToLower(snap.Title + " " + snap.BodyText + " " + snap.URL)
	for _, marker := range []string{
		"challenges.cloudflare.com", "cf-chl", "just a moment", "checking your browser",
		"verify you are human", "attention required", "正在进行安全验证", "正在进行安全驗證",
		"安全验证", "人机验证", "人機驗證", "ロボットではありません", "captcha", "recaptcha", "hcaptcha", "turnstile",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	// Cloudflare's translated title often has no inputs and only a short wait message.
	if len(snap.Inputs) == 0 && len(snap.Actions) == 0 {
		if strings.Contains(text, "cloudflare") || strings.Contains(text, "稍候") {
			return true
		}
	}
	return false
}

// isDeviceLimitPage reports the page OpenAI shows when its Sentinel warning
// blocks a sign-in from a device that already holds its limit of paid
// accounts. Nothing on the page continues this account's login. The page has
// its own route, which does not depend on the interface language.
func isDeviceLimitPage(snap pageSnapshot) bool {
	text := strings.ToLower(snap.URL + " " + snap.Title + " " + snap.BodyText)
	for _, marker := range []string{
		"/device-limit", "device limit reached", "paid account limit",
		"设备数量已达上限", "付费账户数量已达上限",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func mentionsEmailVerification(snap pageSnapshot) bool {
	text := strings.ToLower(snap.Title + " " + snap.BodyText)
	for _, marker := range []string{
		"check your inbox", "verify your email", "we sent an email", "we've sent an email",
		"email verification code", "enter the code we sent", "sent a verification code",
		"查收", "邮箱验证码", "邮箱验证码", "邮箱验证", "驗證碼已寄送", "メールを確認", "認証コードを送信",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

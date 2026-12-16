export const meta = {
  apiVersion: 1,
  key: "claude",
  name: "Claude",
  icon: "Claude.Color",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "Claude subscription accounts with OAuth sign-in and quota-aware rotation",
    zh: "Claude 订阅账号：OAuth 授权登录与按额度自动分流",
  },
  baseUrl: "https://api.anthropic.com",
  allowedHosts: ["platform.claude.com", "console.anthropic.com"],
  relay: [
    { incoming_path: "/v1/messages", upstream_path: "/v1/messages" },
    { incoming_path: "/v1/messages/count_tokens", upstream_path: "/v1/messages/count_tokens" },
  ],
};

// The public OAuth client Claude Code signs in with. It has no client secret
// and uses PKCE with the copy-code callback address.
const CLIENT_ID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e";
const AUTHORIZE_URL = "https://claude.ai/oauth/authorize";
const REDIRECT_URI = "https://platform.claude.com/oauth/code/callback";
const TOKEN_URLS = ["https://platform.claude.com/v1/oauth/token", "https://console.anthropic.com/v1/oauth/token"];
const SCOPE = "org:create_api_key user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload";
const OAUTH_BETA = "oauth-2025-04-20";
const CLAUDE_VERSION = "2.1.34";
const BALANCE_REFRESH_SECONDS = 300;
const MIN_REFRESH_SECONDS = 60;
const MAX_REFRESH_SECONDS = 86400;
const MAX_WINDOWS = 32;

function encodeQuery(pairs) {
  return pairs
    .map(function (pair) {
      return encodeURIComponent(pair[0]) + "=" + encodeURIComponent(String(pair[1]));
    })
    .join("&");
}

function parseBody(raw) {
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === "object" ? parsed : {};
    } catch (error) {
      return {};
    }
  }
  return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
}

function localized(en, zh) {
  return { en: en, zh: zh };
}

function requestHost(url) {
  const match = /^[a-z][a-z0-9+.-]*:\/\/([^/?#]+)/i.exec(String(url || ""));
  if (!match) return "";
  let authority = match[1];
  const at = authority.lastIndexOf("@");
  if (at >= 0) authority = authority.slice(at + 1);
  if (authority.charAt(0) === "[") {
    const end = authority.indexOf("]");
    return end > 0 ? authority.slice(0, end + 1).toLowerCase() : "";
  }
  return authority.split(":")[0].toLowerCase();
}

function hasHeader(headers, name) {
  const lower = String(name).toLowerCase();
  return Object.keys(headers || {}).some(function (key) {
    return key.toLowerCase() === lower;
  });
}

function headerValue(headers, name) {
  const lower = String(name).toLowerCase();
  const key = Object.keys(headers || {}).find(function (entry) {
    return entry.toLowerCase() === lower;
  });
  return key ? String(headers[key] || "") : "";
}

function errorCode(body) {
  const payload = parseBody(body);
  if (typeof payload.error === "string") return payload.error;
  if (payload.error && typeof payload.error === "object") {
    return String(payload.error.type || payload.error.code || "");
  }
  return String(payload.code || "");
}

function authorizationUrl(ctx) {
  const query = encodeQuery([
    ["code", "true"],
    ["response_type", "code"],
    ["client_id", CLIENT_ID],
    ["redirect_uri", REDIRECT_URI],
    ["scope", SCOPE],
    ["state", ctx.login.state],
    ["code_challenge", ctx.login.codeChallenge],
    ["code_challenge_method", "S256"],
  ]);
  return AUTHORIZE_URL + "?" + query;
}

function pasteStep(ctx) {
  return {
    type: "paste",
    url: authorizationUrl(ctx),
    hint: {
      en: "Sign in to Claude, then paste the full address bar URL from the redirect page",
      zh: "登录 Claude 后，把跳转页地址栏里的完整 URL 粘贴到这里",
    },
    session: { stage: "paste" },
  };
}

function postToken(payload) {
  for (let index = 0; index < TOKEN_URLS.length; index++) {
    const response = utils.fetch({
      url: TOKEN_URLS[index],
      method: "POST",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/json",
        "User-Agent": "claude-cli/" + CLAUDE_VERSION,
        "anthropic-beta": OAUTH_BETA,
      },
      body: JSON.stringify(payload),
    });
    if (response.status === 404 && index + 1 < TOKEN_URLS.length) continue;
    return response;
  }
  return { status: 0, body: {} };
}

function buildCredential(tokens, previous) {
  const base = previous || {};
  const body = parseBody(tokens);
  const accessToken = String(body.access_token || "");
  if (!accessToken) throw new Error("Claude token exchange returned no access token");
  const refreshToken = String(body.refresh_token || base.refresh_token || "");
  if (!refreshToken) throw new Error("Claude token exchange returned no refresh token");
  const account = body.account && typeof body.account === "object" ? body.account : {};
  const organization = body.organization && typeof body.organization === "object" ? body.organization : {};
  const expiresIn = Number(body.expires_in);
  let expiresAt = 0;
  if (isFinite(expiresIn) && expiresIn > 0) expiresAt = utils.unixNow() + Math.round(expiresIn);
  else expiresAt = Number(base.expires_at) > 0 ? Number(base.expires_at) : 0;
  const data = {};
  Object.keys(base).forEach(function (key) {
    data[key] = base[key];
  });
  data.access_token = accessToken;
  data.refresh_token = refreshToken;
  data.expires_at = expiresAt;
  const accountId = String(account.uuid || account.id || base.account_id || account.email_address || base.email || "");
  const email = String(account.email_address || account.email || base.email || "");
  const organizationId = String(organization.uuid || organization.id || base.organization_id || "");
  if (accountId) data.account_id = accountId;
  if (email) data.email = email;
  if (organizationId) data.organization_id = organizationId;
  const plan = String(account.subscription_type || body.subscription_type || base.subscription_type || "");
  if (plan) data.subscription_type = plan;
  return { data: data, expiresAt: expiresAt, email: email, accountId: accountId };
}

function doneStep(tokens, previous) {
  const credential = buildCredential(tokens, previous);
  const result = {
    type: "done",
    credential: credential.data,
    label: credential.email || credential.accountId || "Claude",
  };
  if (credential.accountId) result.accountId = credential.accountId;
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  return result;
}

export function login(ctx, input) {
  if (input === null) return pasteStep(ctx);
  if (input.callback) {
    const callback = input.callback || {};
    const code = String(callback.code || "").trim();
    if (!code) throw new Error("The Claude sign-in callback has no authorization code");
    const state = String(callback.state || ctx.login.state || "");
    const response = postToken({
      grant_type: "authorization_code",
      code: code,
      state: state,
      client_id: CLIENT_ID,
      redirect_uri: REDIRECT_URI,
      code_verifier: ctx.login.codeVerifier,
    });
    if (response.status !== 200) {
      throw new Error("Claude sign-in failed with status " + response.status);
    }
    return doneStep(response.body, ctx.credential);
  }
  throw new Error("Unsupported sign-in input");
}

function exchangeImportedRefreshToken(refreshToken) {
  const response = postToken({
    grant_type: "refresh_token",
    client_id: CLIENT_ID,
    refresh_token: refreshToken,
  });
  if (response.status !== 200) {
    const code = errorCode(response.body);
    const safeCode = /^[A-Za-z0-9_.-]{1,64}$/.test(code) ? code : "";
    throw new Error("Claude refresh token was rejected with status " + response.status + (safeCode ? ": " + safeCode : ""));
  }
  return response.body;
}

function importedResult(credential) {
  const result = {
    credential: credential.data,
    label: credential.email || credential.accountId || "Claude",
  };
  if (credential.accountId) result.accountId = credential.accountId;
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  return result;
}

export function importCredential(ctx, entry) {
  if (typeof entry === "string") {
    const token = entry.trim();
    if (!token) throw new Error("Claude credential is empty");
    return importedResult(
      buildCredential(exchangeImportedRefreshToken(token), {
        refresh_token: token,
      })
    );
  }
  if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
    throw new Error("Unsupported Claude credential");
  }
  const data = entry.credential && typeof entry.credential === "object" ? entry.credential : entry;
  const refreshToken = String(data.refresh_token || "").trim();
  const accessToken = String(data.access_token || "").trim();
  let expiresAt = Number(data.expires_at);
  if (!isFinite(expiresAt) || expiresAt <= 0) {
    const parsed = Date.parse(String(data.expires_at || ""));
    expiresAt = isNaN(parsed) ? 0 : Math.round(parsed / 1000);
  }
  const previous = {
    refresh_token: refreshToken,
    expires_at: expiresAt > 0 ? expiresAt : 0,
    account_id: String(data.account_id || ""),
    email: String(data.email || ""),
    organization_id: String(data.organization_id || ""),
    subscription_type: String(data.subscription_type || ""),
  };
  if (!refreshToken && !accessToken) {
    throw new Error("Claude credential is missing an access token or refresh token");
  }
  if (refreshToken && (!accessToken || (expiresAt > 0 && expiresAt <= utils.unixNow()))) {
    const tokens = exchangeImportedRefreshToken(refreshToken);
    return importedResult(buildCredential(tokens, previous));
  }
  return importedResult(buildCredential(data, previous));
}

export function refresh(ctx) {
  const data = ctx.credential || {};
  const refreshToken = String(data.refresh_token || "");
  if (!refreshToken) return { relogin: true };
  const response = postToken({
    grant_type: "refresh_token",
    client_id: CLIENT_ID,
    refresh_token: refreshToken,
  });
  if (response.status === 400 || response.status === 401 || response.status === 403) {
    const code = errorCode(response.body);
    if (response.status === 401 || code === "invalid_grant" || code === "invalid_token" || code === "unauthorized") {
      return { relogin: true };
    }
  }
  if (response.status !== 200) {
    throw new Error("Claude token refresh failed with status " + response.status);
  }
  const credential = buildCredential(response.body, data);
  const result = { credential: credential.data };
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  if (credential.email) result.label = credential.email;
  if (credential.accountId && credential.accountId === String(data.account_id || "")) {
    result.accountId = credential.accountId;
  }
  return result;
}

export function signRequest(ctx, request) {
  const data = ctx.credential || {};
  if (!data.access_token) return {};
  const host = requestHost(request.url);
  if (!host) return {};
  const baseHost = requestHost(ctx.baseUrl);
  if (host !== baseHost && host !== "api.anthropic.com" && !host.endsWith(".anthropic.com")) {
    return {};
  }
  const headers = {};
  if (!hasHeader(request.headers, "Authorization")) {
    headers.Authorization = "Bearer " + data.access_token;
  }
  const existingBeta = headerValue(request.headers, "anthropic-beta");
  const betas = [];
  const seen = {};
  [existingBeta, OAUTH_BETA].forEach(function (value) {
    String(value || "")
      .split(",")
      .forEach(function (part) {
        const trimmed = part.trim();
        if (trimmed && !seen[trimmed]) {
          seen[trimmed] = true;
          betas.push(trimmed);
        }
      });
  });
  if (betas.length > 0) headers["anthropic-beta"] = betas.join(",");
  if (!hasHeader(request.headers, "anthropic-version")) {
    headers["anthropic-version"] = "2023-06-01";
  }
  if (!hasHeader(request.headers, "User-Agent")) {
    headers["User-Agent"] = "claude-cli/" + CLAUDE_VERSION + " (external, cli)";
  }
  if (!hasHeader(request.headers, "x-app")) headers["x-app"] = "cli";
  return { headers: headers };
}

function numeric(value) {
  if (typeof value === "string" && value.trim() !== "") value = Number(value);
  return typeof value === "number" && isFinite(value) ? value : undefined;
}

function resetTime(value) {
  if (value == null || value === "") return 0;
  const number = numeric(value);
  if (number !== undefined) {
    if (number <= 0) return 0;
    return Math.round(number > 1e12 ? number / 1000 : number);
  }
  if (typeof value !== "string") return 0;
  const parsed = Date.parse(value.trim());
  return isNaN(parsed) ? 0 : Math.round(parsed / 1000);
}

function usageWindows(payload) {
  const windows = [];
  const entries = [
    ["five_hour", "5-hour window", "5 小时窗口"],
    ["seven_day", "Weekly window", "每周窗口"],
    ["seven_day_sonnet", "Weekly Sonnet window", "每周 Sonnet 窗口"],
    ["seven_day_opus", "Weekly Opus window", "每周 Opus 窗口"],
  ];
  for (let index = 0; index < entries.length && windows.length < MAX_WINDOWS; index++) {
    const entry = entries[index];
    const item = payload[entry[0]];
    if (!item || typeof item !== "object") continue;
    const used = numeric(item.utilization);
    if (used === undefined) continue;
    const window = {
      name: localized(entry[1], entry[2]),
      used: Math.max(0, used),
      limit: 100,
      unit: "%",
    };
    const resetAt = resetTime(item.resets_at);
    if (resetAt > 0) window.resetAt = resetAt;
    windows.push(window);
  }
  return windows;
}

function parseUsageResponse(response) {
  if (response.status !== 200) {
    return { error: "Claude usage request failed with status " + response.status };
  }
  const payload = parseBody(response.body);
  if (!payload || Object.keys(payload).length === 0) {
    return { error: "Claude usage response is empty" };
  }
  const windows = usageWindows(payload);
  if (windows.length === 0) {
    return { error: "Claude usage response has no quota windows" };
  }
  return { payload: payload, balance: { windows: windows } };
}

export function buildBalanceRequest() {
  return {
    method: "GET",
    path: "/api/oauth/usage",
    headers: { Accept: "application/json" },
  };
}

export function parseBalance(ctx, response) {
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { error: parsed.error };
  return parsed.balance;
}

function clampNext(seconds) {
  const value = Math.round(Number(seconds));
  if (!isFinite(value)) return BALANCE_REFRESH_SECONDS;
  return Math.max(MIN_REFRESH_SECONDS, Math.min(MAX_REFRESH_SECONDS, value));
}

function exhausted(payload) {
  const windows = usageWindows(payload);
  return windows.some(function (window) {
    return window.used >= window.limit;
  });
}

function secondsUntilReset(payload) {
  const now = utils.unixNow();
  const windows = usageWindows(payload);
  let soonest = 0;
  for (let index = 0; index < windows.length; index++) {
    const resetAt = windows[index].resetAt || 0;
    if (resetAt > now && (soonest === 0 || resetAt < soonest)) soonest = resetAt;
  }
  if (soonest === 0) return BALANCE_REFRESH_SECONDS;
  return clampNext(soonest - now);
}

export function scheduled(ctx) {
  const data = ctx.credential || {};
  const accessToken = String(data.access_token || "");
  if (!accessToken) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: ctx.baseUrl + "/api/oauth/usage",
    method: "GET",
    headers: {
      Accept: "application/json",
      Authorization: "Bearer " + accessToken,
      "anthropic-beta": OAUTH_BETA,
      "anthropic-version": "2023-06-01",
      "User-Agent": "claude-cli/" + CLAUDE_VERSION + " (external, cli)",
    },
  });
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = {
    next: BALANCE_REFRESH_SECONDS,
    balance: parsed.balance,
  };
  if (exhausted(parsed.payload)) {
    result.next = secondsUntilReset(parsed.payload);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized("Claude account quota is used up", "Claude 账号额度已用尽");
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized("Claude account quota is available again", "Claude 账号额度已恢复");
  }
  return result;
}

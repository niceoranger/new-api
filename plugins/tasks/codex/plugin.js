export const meta = {
  apiVersion: 1,
  key: "codex",
  name: "Codex",
  icon: "OpenAI",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "ChatGPT subscription accounts with device sign-in and quota-aware rotation",
    zh: "ChatGPT 订阅账号：设备码登录与按额度自动分流",
  },
  baseUrl: "https://chatgpt.com",
  allowedHosts: ["auth.openai.com"],
  relay: [
    { incoming_path: "/v1/responses", upstream_path: "/backend-api/codex/responses" },
    { incoming_path: "/v1/responses/compact", upstream_path: "/backend-api/codex/responses/compact" },
    { incoming_path: "/v1/alpha/search", upstream_path: "/backend-api/codex/alpha/search" },
  ],
};

// The Codex CLI OAuth client. Its authorization server only accepts the
// CLI's own redirect addresses, which is why the browser path uses paste.
const CLIENT_ID = "app_EMoamEEZ73f0CkXaXp7hrann";
const AUTH_BASE = "https://auth.openai.com";
const LOCAL_REDIRECT_URI = "http://127.0.0.1:1455/auth/callback";
const DEVICE_REDIRECT_URI = AUTH_BASE + "/deviceauth/callback";
const DEVICE_TTL_SECONDS = 900;
const BALANCE_REFRESH_SECONDS = 300;
const MIN_REFRESH_SECONDS = 60;
const MAX_REFRESH_SECONDS = 86400;
const MAX_WINDOWS = 32;
const ACCOUNTS_CHECK_PATH = "/backend-api/accounts/check/v4-2023-04-27";
const SUBSCRIPTION_CHECK_SECONDS = 86400;
const SUBSCRIPTION_RETRY_SECONDS = 3600;

function encodeQuery(pairs) {
  return pairs
    .map(function (pair) {
      return encodeURIComponent(pair[0]) + "=" + encodeURIComponent(pair[1]);
    })
    .join("&");
}

function fetchJSON(url, payload) {
  return utils.fetch({
    url: url,
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify(payload),
  });
}

function fetchForm(url, payload) {
  const pairs = [];
  Object.keys(payload).forEach(function (name) {
    pairs.push([name, payload[name]]);
  });
  return utils.fetch({
    url: url,
    method: "POST",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
      Accept: "application/json",
    },
    body: encodeQuery(pairs),
  });
}

function errorCode(body) {
  if (!body || typeof body !== "object") return "";
  if (typeof body.error === "string") return body.error;
  if (body.error && typeof body.error === "object" && typeof body.error.code === "string") {
    return body.error.code;
  }
  if (typeof body.code === "string") return body.code;
  return "";
}

function jwtClaims(token) {
  const parts = String(token || "").split(".");
  if (parts.length < 2) return {};
  try {
    const claims = JSON.parse(utils.base64URLDecode(parts[1]));
    return claims && typeof claims === "object" ? claims : {};
  } catch (e) {
    return {};
  }
}

function identityFromTokens(tokens) {
  const accessClaims = jwtClaims(tokens.access_token);
  const claims = jwtClaims(tokens.id_token);
  const auth = claims["https://api.openai.com/auth"] || accessClaims["https://api.openai.com/auth"] || {};
  const profile = claims["https://api.openai.com/profile"] || accessClaims["https://api.openai.com/profile"] || {};
  const exp = Number(accessClaims.exp);
  return {
    accountId: String(auth.chatgpt_account_id || ""),
    email: String(claims.email || profile.email || accessClaims.email || ""),
    plan: String(auth.chatgpt_plan_type || ""),
    expiresAt: isFinite(exp) && exp > 0 ? Math.round(exp) : 0,
  };
}

function buildCredential(tokens, previous) {
  const base = previous || {};
  const identity = identityFromTokens(tokens);
  const accountId = identity.accountId || String(base.account_id || "");
  if (!accountId) throw new Error("ChatGPT sign-in did not return a ChatGPT account id");
  const refreshToken = String(tokens.refresh_token || base.refresh_token || "");
  if (!refreshToken) throw new Error("ChatGPT sign-in did not return a refresh token");
  const data = {
    access_token: String(tokens.access_token || ""),
    refresh_token: refreshToken,
    id_token: String(tokens.id_token || base.id_token || ""),
    account_id: accountId,
    email: identity.email || String(base.email || ""),
    plan_type: identity.plan || String(base.plan_type || ""),
    expires_at: identity.expiresAt || 0,
  };
  return {
    data: data,
    headers: {
      Authorization: "Bearer " + data.access_token,
      "chatgpt-account-id": accountId,
    },
    expiresAt: identity.expiresAt,
  };
}

function doneStep(tokens, previous) {
  const credential = buildCredential(tokens, previous);
  const result = {
    type: "done",
    credential: credential.data,
    headers: credential.headers,
    accountId: credential.data.account_id,
    label: credential.data.email || credential.data.account_id,
  };
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  return result;
}

function exchangeAuthorizationCode(code, codeVerifier, redirectUri) {
  const response = fetchForm(AUTH_BASE + "/oauth/token", {
    grant_type: "authorization_code",
    client_id: CLIENT_ID,
    code: code,
    redirect_uri: redirectUri,
    code_verifier: codeVerifier,
  });
  if (response.status !== 200) {
    throw new Error("ChatGPT token exchange failed with status " + response.status);
  }
  const body = response.body;
  if (!body || typeof body !== "object" || !body.access_token) {
    throw new Error("ChatGPT token exchange returned an incomplete response");
  }
  return body;
}

function firstEntryValue(object, names) {
  if (!object || typeof object !== "object" || Array.isArray(object)) return "";
  for (let index = 0; index < names.length; index++) {
    const value = object[names[index]];
    if (value != null && String(value).trim() !== "") return String(value).trim();
  }
  return "";
}

function parseCodexEntry(entry) {
  if (typeof entry === "string") return { access_token: entry.trim() };
  if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
    throw new Error("Unsupported Codex credential");
  }
  const tokens = entry.tokens && typeof entry.tokens === "object" ? entry.tokens : {};
  return {
    access_token: firstEntryValue(tokens, ["access_token", "accessToken"]) || firstEntryValue(entry, ["access_token", "accessToken"]),
    refresh_token: firstEntryValue(tokens, ["refresh_token", "refreshToken"]) || firstEntryValue(entry, ["refresh_token", "refreshToken"]),
    id_token: firstEntryValue(tokens, ["id_token", "idToken"]) || firstEntryValue(entry, ["id_token", "idToken"]),
    account_id:
      firstEntryValue(tokens, ["account_id", "accountId"]) || firstEntryValue(entry, ["account_id", "accountId", "chatgpt_account_id", "chatgptAccountId"]),
    email: firstEntryValue(entry, ["email"]) || firstEntryValue(tokens, ["email"]),
    plan_type: firstEntryValue(entry, ["plan_type", "planType"]) || firstEntryValue(tokens, ["plan_type", "planType"]),
  };
}

function looksLikeAccessToken(value) {
  const text = String(value || "");
  if (text.split(".").length !== 3) return false;
  const claims = jwtClaims(text);
  return Boolean(claims.exp || claims.sub || claims["https://api.openai.com/auth"]);
}

function exchangeImportRefreshToken(refreshToken) {
  const response = fetchJSON(AUTH_BASE + "/oauth/token", {
    grant_type: "refresh_token",
    refresh_token: refreshToken,
    client_id: CLIENT_ID,
  });
  if (response.status !== 200) {
    const code = errorCode(response.body);
    const safeCode = /^[A-Za-z0-9_.-]{1,64}$/.test(code) ? code : "";
    throw new Error("ChatGPT refresh token was rejected with status " + response.status + (safeCode ? ": " + safeCode : ""));
  }
  const body = response.body || {};
  if (!body.access_token) {
    throw new Error("ChatGPT refresh returned no access token");
  }
  return {
    access_token: String(body.access_token),
    refresh_token: String(body.refresh_token || refreshToken),
    id_token: String(body.id_token || ""),
  };
}

function buildImportedCredential(tokens, previous) {
  const base = previous || {};
  const identity = identityFromTokens(tokens);
  const accountId = String(identity.accountId || base.account_id || "");
  if (!accountId) {
    throw new Error("Codex credential is missing a ChatGPT account id");
  }
  const accessToken = String(tokens.access_token || "");
  if (!accessToken) {
    throw new Error("Codex credential is missing an access token");
  }
  const refreshToken = String(tokens.refresh_token || base.refresh_token || "");
  const expiresAt = identity.expiresAt || 0;
  if (!refreshToken && expiresAt > 0 && expiresAt <= utils.unixNow()) {
    throw new Error("Codex access token has expired and has no refresh token");
  }
  const data = {
    access_token: accessToken,
    refresh_token: refreshToken,
    id_token: String(tokens.id_token || base.id_token || ""),
    account_id: accountId,
    email: identity.email || String(base.email || ""),
    plan_type: identity.plan || String(base.plan_type || ""),
    expires_at: expiresAt,
  };
  const result = {
    credential: data,
    headers: {
      Authorization: "Bearer " + data.access_token,
      "chatgpt-account-id": accountId,
    },
    accountId: accountId,
    label: data.email || accountId,
  };
  if (expiresAt > 0) result.expiresAt = expiresAt;
  return result;
}

function importCodexObject(entry) {
  const item = parseCodexEntry(entry);
  const tokens = {
    access_token: item.access_token,
    refresh_token: item.refresh_token,
    id_token: item.id_token,
    account_id: item.account_id,
    email: item.email,
    plan_type: item.plan_type,
  };
  const identity = identityFromTokens(tokens);
  const accountId = identity.accountId || item.account_id;
  const expired = identity.expiresAt > 0 && identity.expiresAt <= utils.unixNow() + 60;
  if (tokens.refresh_token && (!tokens.access_token || expired || !accountId)) {
    const fresh = exchangeImportRefreshToken(tokens.refresh_token);
    return buildImportedCredential(fresh, {
      account_id: item.account_id,
      email: item.email,
      plan_type: item.plan_type,
      refresh_token: tokens.refresh_token,
    });
  }
  if (!tokens.access_token && !tokens.refresh_token) {
    throw new Error("Codex credential is missing an access token or refresh token");
  }
  return buildImportedCredential(tokens, item);
}

export function importCredential(ctx, entry) {
  if (typeof entry === "string") {
    const text = entry.trim();
    if (!text) throw new Error("Codex credential is empty");
    if (looksLikeAccessToken(text)) {
      return buildImportedCredential({ access_token: text });
    }
    return buildImportedCredential(exchangeImportRefreshToken(text));
  }
  return importCodexObject(entry);
}

function parseInterval(raw) {
  const value = parseInt(String(raw == null ? "" : raw).trim(), 10);
  if (!isFinite(value) || value <= 0) return 5;
  return Math.max(1, Math.min(3600, value));
}

function authorizationUrl(ctx) {
  const query = encodeQuery([
    ["response_type", "code"],
    ["client_id", CLIENT_ID],
    ["redirect_uri", LOCAL_REDIRECT_URI],
    ["code_challenge", ctx.login.codeChallenge],
    ["code_challenge_method", "S256"],
    ["state", ctx.login.state],
    ["scope", "openid profile email offline_access api.connectors.read api.connectors.invoke"],
    ["id_token_add_organizations", "true"],
    ["codex_cli_simplified_flow", "true"],
    ["originator", "codex_cli_rs"],
  ]);
  return AUTH_BASE + "/oauth/authorize?" + query;
}

// Device sign-in is unavailable on the gateway: the administrator signs in
// through the browser, which only redirects to the CLI's localhost address,
// and pastes the address bar URL the browser ends on.
function pasteStep(ctx) {
  return {
    type: "paste",
    url: authorizationUrl(ctx),
    hint: {
      en: "Sign in to ChatGPT, then paste the full address bar URL from the redirect page",
      zh: "登录 ChatGPT 后，把跳转页地址栏里的完整 URL 粘贴到这里",
    },
    session: { stage: "paste" },
  };
}

export function login(ctx, input) {
  if (input === null) {
    const response = fetchJSON(AUTH_BASE + "/api/accounts/deviceauth/usercode", {
      client_id: CLIENT_ID,
    });
    if (response.status === 403 || response.status === 404) return pasteStep(ctx);
    if (response.status !== 200) {
      throw new Error("ChatGPT device code request failed with status " + response.status);
    }
    const body = response.body || {};
    const deviceAuthId = String(body.device_auth_id || "");
    const userCode = String(body.user_code || body.usercode || "");
    if (!deviceAuthId || !userCode) {
      throw new Error("ChatGPT device code response is incomplete");
    }
    const interval = parseInterval(body.interval);
    return {
      type: "device",
      userCode: userCode,
      verificationUri: AUTH_BASE + "/codex/device",
      interval: interval,
      expiresIn: DEVICE_TTL_SECONDS,
      session: {
        stage: "device",
        device_auth_id: deviceAuthId,
        user_code: userCode,
        interval: interval,
      },
    };
  }
  if (input.poll) {
    const session = ctx.login.session || {};
    if (session.stage !== "device") {
      throw new Error("This sign-in is not waiting for a device code");
    }
    const response = fetchJSON(AUTH_BASE + "/api/accounts/deviceauth/token", {
      device_auth_id: session.device_auth_id,
      user_code: session.user_code,
    });
    if (response.status === 403 || response.status === 404) {
      return { type: "pending", interval: parseInterval(session.interval) };
    }
    if (response.status !== 200) {
      throw new Error("ChatGPT device authorization failed with status " + response.status);
    }
    const body = response.body || {};
    const code = String(body.authorization_code || "");
    const codeVerifier = String(body.code_verifier || "");
    if (!code || !codeVerifier) {
      throw new Error("ChatGPT device authorization response is incomplete");
    }
    return doneStep(exchangeAuthorizationCode(code, codeVerifier, DEVICE_REDIRECT_URI), ctx.credential);
  }
  if (input.callback) {
    const code = String(input.callback.code || "");
    if (!code) throw new Error("The sign-in redirect has no authorization code");
    return doneStep(exchangeAuthorizationCode(code, ctx.login.codeVerifier, LOCAL_REDIRECT_URI), ctx.credential);
  }
  throw new Error("Unsupported sign-in input");
}

export function refresh(ctx) {
  const data = ctx.credential || {};
  const refreshToken = String(data.refresh_token || "");
  if (!refreshToken) return { relogin: true };
  const response = fetchJSON(AUTH_BASE + "/oauth/token", {
    grant_type: "refresh_token",
    refresh_token: refreshToken,
    client_id: CLIENT_ID,
  });
  if (response.status === 400 || response.status === 401 || response.status === 403) {
    const code = errorCode(response.body);
    if (response.status === 401 || code === "invalid_grant" || code === "invalid_token" || code === "refresh_token_reused" || code === "unauthorized") {
      return { relogin: true };
    }
    throw new Error("ChatGPT refresh failed with status " + response.status);
  }
  if (response.status !== 200) {
    throw new Error("ChatGPT refresh failed with status " + response.status);
  }
  const body = response.body || {};
  if (!body.access_token) throw new Error("ChatGPT refresh returned no access token");
  const credential = buildCredential(
    {
      access_token: body.access_token,
      refresh_token: body.refresh_token || refreshToken,
      id_token: body.id_token || data.id_token || "",
    },
    data
  );
  const result = { credential: credential.data, headers: credential.headers };
  if (credential.expiresAt > 0) result.expiresAt = credential.expiresAt;
  if (credential.data.email) result.label = credential.data.email;
  return result;
}

function hasHeader(headers, name) {
  const lower = name.toLowerCase();
  return Object.keys(headers || {}).some(function (key) {
    return key.toLowerCase() === lower;
  });
}

// Static headers the Codex backend expects, matching the built-in type-57
// channel. Credential headers carry Authorization and chatgpt-account-id.
export function signRequest(ctx, request) {
  const headers = {};
  if (!hasHeader(request.headers, "originator")) headers["originator"] = "codex_cli_rs";
  if (!hasHeader(request.headers, "OpenAI-Beta")) {
    headers["OpenAI-Beta"] = "responses=experimental";
  }
  return { headers: headers };
}

// The Codex backend rejects fields the standard Responses API accepts; keep
// the same normalization as relay/channel/codex/adaptor.go.
export function prepareRequest(ctx, request) {
  const path = request.path || ctx.path || "";
  if (path !== "/v1/responses") return;
  const body = request.body || {};
  const ops = [];
  const removed = ["max_output_tokens", "temperature", "frequency_penalty", "presence_penalty"];
  for (let index = 0; index < removed.length; index++) {
    const name = removed[index];
    if (Object.prototype.hasOwnProperty.call(body, name)) {
      ops.push({ op: "remove", path: "/" + name });
    }
  }
  if (body.store !== false) ops.push({ op: "add", path: "/store", value: false });
  if (body.instructions == null) ops.push({ op: "add", path: "/instructions", value: "" });
  if (ops.length === 0) return;
  return { effects: [{ type: "json.patch", ops: ops }] };
}

function localized(en, zh) {
  return { en: en, zh: zh };
}

function windowName(seconds, fallbackEn, fallbackZh) {
  const value = Number(seconds);
  if (isFinite(value) && value >= 86400) return localized("Weekly window", "每周窗口");
  if (isFinite(value) && value >= 3600) {
    const hours = Math.round(value / 3600);
    return localized(hours + "-hour window", hours + " 小时窗口");
  }
  return localized(fallbackEn, fallbackZh);
}

function collectWindows(windows, rateLimit, prefix, prefixZh) {
  if (!rateLimit || typeof rateLimit !== "object") return;
  const entries = [
    ["primary_window", "Primary window", "主窗口"],
    ["secondary_window", "Secondary window", "次窗口"],
  ];
  for (let index = 0; index < entries.length && windows.length < MAX_WINDOWS; index++) {
    const entry = entries[index];
    const window = rateLimit[entry[0]];
    if (!window || typeof window !== "object") continue;
    const used = Number(window.used_percent);
    if (!isFinite(used)) continue;
    const label = windowName(window.limit_window_seconds, entry[1], entry[2]);
    const name = prefix ? localized(prefix + " " + label.en, (prefixZh || prefix) + " " + label.zh) : label;
    const windowResult = {
      name: name,
      used: Math.max(0, used),
      limit: 100,
      unit: "%",
    };
    const resetAt = Number(window.reset_at);
    if (isFinite(resetAt) && resetAt > 0) windowResult.resetAt = Math.round(resetAt);
    windows.push(windowResult);
  }
}

function usageWindows(payload) {
  const windows = [];
  collectWindows(windows, payload.rate_limit, "", "");
  const additional = Array.isArray(payload.additional_rate_limits) ? payload.additional_rate_limits : [];
  for (let index = 0; index < additional.length && windows.length < MAX_WINDOWS; index++) {
    const item = additional[index] || {};
    const label = String(item.limit_name || "").trim();
    const rateLimit = item.rate_limit && typeof item.rate_limit === "object" ? item.rate_limit : item;
    collectWindows(windows, rateLimit, label, label);
  }
  return windows;
}

function usageBalance(payload) {
  const windows = usageWindows(payload);
  if (windows.length > 0) return { windows: windows };
  if (payload.unlimited === true || (payload.credits && payload.credits.unlimited === true)) {
    return { unlimited: true };
  }
  return null;
}

function parseUsageResponse(response) {
  if (response.status !== 200) {
    return { error: "ChatGPT usage request failed with status " + response.status };
  }
  let payload = response.body;
  if (typeof payload === "string") {
    try {
      payload = JSON.parse(payload);
    } catch (e) {
      return { error: "ChatGPT usage response is not valid JSON" };
    }
  }
  if (!payload || typeof payload !== "object") {
    return { error: "ChatGPT usage response is empty" };
  }
  const balance = usageBalance(payload);
  if (!balance) return { error: "ChatGPT usage response has no quota windows" };
  return { payload: payload, balance: balance };
}

export function buildBalanceRequest() {
  return { method: "GET", path: "/backend-api/wham/usage", headers: { Accept: "application/json" } };
}

export function parseBalance(ctx, response) {
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { error: parsed.error };
  return parsed.balance;
}

function usageExhausted(payload) {
  if (payload.spend_control && payload.spend_control.reached === true) return true;
  const rateLimit = payload.rate_limit || {};
  if (rateLimit.limit_reached === true) return true;
  const windows = usageWindows(payload);
  for (let index = 0; index < windows.length; index++) {
    if (windows[index].used >= windows[index].limit) return true;
  }
  return false;
}

function clampNext(seconds) {
  const value = Math.round(Number(seconds));
  if (!isFinite(value)) return BALANCE_REFRESH_SECONDS;
  return Math.max(MIN_REFRESH_SECONDS, Math.min(MAX_REFRESH_SECONDS, value));
}

// A provider time as unix seconds: a number in seconds or milliseconds, or a
// date string. Python timestamps carry microseconds, which Date.parse may not
// read, so they are cut to milliseconds first.
function timestampSeconds(value) {
  if (typeof value === "number") {
    if (!isFinite(value) || value <= 0) return 0;
    return Math.round(value > 1e12 ? value / 1000 : value);
  }
  if (typeof value !== "string") return 0;
  const parsed = Date.parse(value.trim().replace(/(\.\d{3})\d+/, "$1"));
  return isNaN(parsed) ? 0 : Math.round(parsed / 1000);
}

// The end of the paid subscription in an accounts/check response, which holds
// each workspace's entitlement by account id and repeats the default one under
// "default". Only the entry naming this account is read, so another workspace's
// cycle is never kept. expires_at is when paid access ends; the cancel and
// renewal dates stand in when the provider leaves it out.
function subscriptionEnd(payload, accountId) {
  const accounts = payload && typeof payload === "object" ? payload.accounts : null;
  if (!accounts || typeof accounts !== "object") return 0;
  const keys = Object.keys(accounts);
  for (let index = 0; index < keys.length; index++) {
    const key = keys[index];
    const node = accounts[key];
    const account = node && node.account && typeof node.account === "object" ? node.account : {};
    if (key !== accountId && String(account.account_id || "") !== accountId) continue;
    const entitlement = node && node.entitlement;
    if (!entitlement || typeof entitlement !== "object") return 0;
    const names = ["expires_at", "cancels_at", "renews_at"];
    for (let position = 0; position < names.length; position++) {
      const seconds = timestampSeconds(entitlement[names[position]]);
      if (seconds > 0) return seconds;
    }
    return 0;
  }
  return 0;
}

// Reads the subscription end into the credential's plugin data, which keeps
// when the next read is due: once a day, an hour after the known end passes so
// a renewal shows the same day, and an hour after a failed read. Returns the
// end in unix seconds, 0 for none, or undefined when the read failed and the
// stored end stays.
function refreshSubscription(updated, baseUrl, accessToken, accountId, now) {
  const response = utils.fetch({
    url: baseUrl + ACCOUNTS_CHECK_PATH,
    method: "GET",
    headers: {
      Authorization: "Bearer " + accessToken,
      "chatgpt-account-id": accountId,
      Accept: "application/json",
      originator: "codex_cli_rs",
    },
  });
  if (response.status !== 200) {
    updated.subscription_check_at = now + SUBSCRIPTION_RETRY_SECONDS;
    return undefined;
  }
  const expiresAt = subscriptionEnd(response.body, accountId);
  let next = now + SUBSCRIPTION_CHECK_SECONDS;
  if (expiresAt > now) next = Math.min(next, expiresAt + SUBSCRIPTION_RETRY_SECONDS);
  updated.subscription_check_at = next;
  return expiresAt;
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

// Keeps each account's quota reading current, records when its subscription
// ends, and lets an account whose quota is used up skip requests until its
// window resets.
export function scheduled(ctx) {
  const data = ctx.credential || {};
  const accessToken = String(data.access_token || "");
  const accountId = String(data.account_id || "");
  if (!accessToken || !accountId) return { next: BALANCE_REFRESH_SECONDS };
  const now = utils.unixNow();
  const updated = {};
  Object.keys(data).forEach(function (key) {
    updated[key] = data[key];
  });
  // The subscription is read on its own schedule. A failing read waits an hour
  // instead of failing the quota check with it.
  let changed = false;
  let subscriptionEndAt;
  if (!(Number(updated.subscription_check_at) > now)) {
    changed = true;
    try {
      subscriptionEndAt = refreshSubscription(updated, ctx.baseUrl, accessToken, accountId, now);
    } catch (e) {
      updated.subscription_check_at = now + SUBSCRIPTION_RETRY_SECONDS;
    }
  }
  const response = utils.fetch({
    url: ctx.baseUrl + "/backend-api/wham/usage",
    method: "GET",
    headers: {
      Authorization: "Bearer " + accessToken,
      "chatgpt-account-id": accountId,
      Accept: "application/json",
      originator: "codex_cli_rs",
    },
  });
  const parsed = parseUsageResponse(response);
  const result = { next: BALANCE_REFRESH_SECONDS };
  if (subscriptionEndAt !== undefined) result.subscriptionExpiresAt = subscriptionEndAt;
  if (changed) result.credential = updated;
  if (parsed.error) return result;
  const payload = parsed.payload;
  result.balance = parsed.balance;

  const planType = String(payload.plan_type || (payload.rate_limit && payload.rate_limit.plan_type) || "");
  const email = String(payload.email || "");
  if ((planType && planType !== String(data.plan_type || "")) || (email && email !== String(data.email || ""))) {
    if (planType) updated.plan_type = planType;
    if (email) updated.email = email;
    result.credential = updated;
  }

  if (usageExhausted(payload)) {
    result.next = secondsUntilReset(payload);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = {
        en: "ChatGPT account quota is used up",
        zh: "ChatGPT 账号额度已用尽",
      };
    }
    return result;
  }
  // A disable trigger only records the fresh quota; the next timer decides
  // whether the account has room again, so a failing request does not flap it.
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = {
      en: "ChatGPT account quota is available again",
      zh: "ChatGPT 账号额度已恢复",
    };
  }
  return result;
}

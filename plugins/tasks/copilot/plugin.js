export const meta = {
  apiVersion: 1,
  key: "copilot",
  name: "GitHub Copilot",
  icon: "GithubCopilot",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "GitHub Copilot subscription accounts with device sign-in and quota-aware rotation",
    zh: "GitHub Copilot 订阅账号：设备码登录与按额度自动分流",
  },
  baseUrl: "https://api.githubcopilot.com",
  allowedHosts: ["github.com", "api.github.com"],
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/chat/completions" },
    { incoming_path: "/v1/responses", upstream_path: "/responses" },
    { incoming_path: "/v1/embeddings", upstream_path: "/embeddings" },
    { incoming_path: "/v1/models", upstream_path: "/models" },
  ],
};

// GitHub Copilot's editor OAuth app and device authorization endpoints.
const CLIENT_ID = "Iv1.b507a08c87ecfe98";
const GITHUB_AUTH_BASE = "https://github.com";
const GITHUB_API_BASE = "https://api.github.com";
const DEVICE_TTL_SECONDS = 900;
const BALANCE_REFRESH_SECONDS = 300;
const MIN_REFRESH_SECONDS = 60;
const MAX_REFRESH_SECONDS = 86400;
const MAX_WINDOWS = 32;
const USER_AGENT = "GitHubCopilotChat/0.68.0";

const COPILOT_HEADERS = {
  "User-Agent": USER_AGENT,
  "Editor-Version": "vscode/1.140.0",
  "Editor-Plugin-Version": "copilot-chat/0.68.0",
  "Copilot-Integration-Id": "vscode-chat",
};

function encodeForm(payload) {
  const pairs = [];
  Object.keys(payload).forEach(function (name) {
    pairs.push(encodeURIComponent(name) + "=" + encodeURIComponent(String(payload[name])));
  });
  return pairs.join("&");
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

function parseInterval(raw) {
  const value = parseInt(String(raw == null ? "" : raw), 10);
  if (!isFinite(value) || value <= 0) return 5;
  return Math.max(1, Math.min(3600, value));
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

function githubHeaders(githubToken, authorization) {
  const headers = {
    Accept: "application/json",
    Authorization: authorization + " " + githubToken,
  };
  Object.keys(COPILOT_HEADERS).forEach(function (name) {
    headers[name] = COPILOT_HEADERS[name];
  });
  return headers;
}

function githubUser(githubToken) {
  const response = utils.fetch({
    url: GITHUB_API_BASE + "/user",
    method: "GET",
    headers: githubHeaders(githubToken, "token"),
  });
  if (response.status !== 200) {
    throw new Error("GitHub account request failed with status " + response.status);
  }
  const body = parseBody(response.body);
  return {
    login: String(body.login || "").trim(),
    email: String(body.email || "").trim(),
  };
}

function copilotPlan(githubToken) {
  const response = utils.fetch({
    url: GITHUB_API_BASE + "/copilot_internal/user",
    method: "GET",
    headers: githubHeaders(githubToken, "token"),
  });
  if (response.status !== 200) return "";
  return String(parseBody(response.body).copilot_plan || "").trim();
}

function exchangeCopilotToken(githubToken) {
  const response = utils.fetch({
    url: GITHUB_API_BASE + "/copilot_internal/v2/token",
    method: "GET",
    headers: githubHeaders(githubToken, "token"),
  });
  if (response.status !== 200) {
    throw new Error("GitHub Copilot token exchange failed with status " + response.status);
  }
  const body = parseBody(response.body);
  const token = String(body.token || "");
  if (!token) throw new Error("GitHub Copilot token exchange returned no token");
  const expires = Number(body.expires_at);
  return {
    token: token,
    expiresAt: isFinite(expires) && expires > 0 ? Math.round(expires) : 0,
  };
}

function finishLogin(githubToken, previous) {
  const base = previous || {};
  const user = githubUser(githubToken);
  const session = exchangeCopilotToken(githubToken);
  const plan = copilotPlan(githubToken);
  const data = {};
  Object.keys(base).forEach(function (key) {
    data[key] = base[key];
  });
  data.access_token = session.token;
  data.refresh_token = githubToken;
  data.expires_at = session.expiresAt || utils.unixNow() + 1500;
  data.login = user.login || String(base.login || "");
  data.email = user.email || String(base.email || "");
  if (plan) data.plan = plan;
  const label = data.email || data.login || "GitHub Copilot";
  const accountId = data.login || data.email || "";
  const result = {
    type: "done",
    credential: data,
    label: label,
  };
  if (accountId) result.accountId = accountId;
  result.expiresAt = data.expires_at;
  return result;
}

export function login(ctx, input) {
  if (input === null) {
    const response = utils.fetch({
      url: GITHUB_AUTH_BASE + "/login/device/code",
      method: "POST",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/x-www-form-urlencoded",
        "User-Agent": USER_AGENT,
      },
      body: encodeForm({ client_id: CLIENT_ID, scope: "read:user" }),
    });
    if (response.status !== 200) {
      throw new Error("GitHub device code request failed with status " + response.status);
    }
    const body = parseBody(response.body);
    const deviceCode = String(body.device_code || "");
    const userCode = String(body.user_code || "");
    const verificationUri = String(body.verification_uri || GITHUB_AUTH_BASE + "/login/device");
    if (!deviceCode || !userCode) {
      throw new Error("GitHub device code response is incomplete");
    }
    const interval = parseInterval(body.interval);
    const expiresIn = Math.max(60, Math.min(DEVICE_TTL_SECONDS, Number(body.expires_in) || DEVICE_TTL_SECONDS));
    return {
      type: "device",
      userCode: userCode,
      verificationUri: verificationUri,
      interval: interval,
      expiresIn: Math.round(expiresIn),
      session: {
        stage: "device",
        device_code: deviceCode,
        interval: interval,
      },
    };
  }
  if (input.poll) {
    const session = ctx.login.session || {};
    if (session.stage !== "device" || !session.device_code) {
      throw new Error("This sign-in is not waiting for a device code");
    }
    const response = utils.fetch({
      url: GITHUB_AUTH_BASE + "/login/oauth/access_token",
      method: "POST",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/x-www-form-urlencoded",
        "User-Agent": USER_AGENT,
      },
      body: encodeForm({
        client_id: CLIENT_ID,
        device_code: session.device_code,
        grant_type: "urn:ietf:params:oauth:grant-type:device_code",
      }),
    });
    const body = parseBody(response.body);
    const error = String(body.error || "");
    if (error === "authorization_pending" || error === "slow_down") {
      let interval = parseInterval(session.interval);
      if (error === "slow_down") interval = Math.min(60, interval + 5);
      return {
        type: "pending",
        interval: interval,
        session: {
          stage: "device",
          device_code: session.device_code,
          interval: interval,
        },
      };
    }
    if (error) {
      throw new Error("GitHub Copilot sign-in failed: " + error);
    }
    if (response.status !== 200) {
      throw new Error("GitHub Copilot sign-in failed with status " + response.status);
    }
    const githubToken = String(body.access_token || "");
    if (!githubToken) throw new Error("GitHub did not return an access token");
    return finishLogin(githubToken, ctx.credential);
  }
  throw new Error("Unsupported sign-in input");
}

export function importCredential(ctx, entry) {
  let token = entry;
  if (entry && typeof entry === "object" && !Array.isArray(entry)) {
    token = entry.token || entry.access_token || entry.github_token || entry.refresh_token || "";
  }
  const raw = String(token == null ? "" : token).trim();
  if (!raw || /\s/.test(raw)) {
    throw new Error("Enter a valid GitHub OAuth token");
  }
  return finishLogin(raw, null);
}

export function refresh(ctx) {
  const data = ctx.credential || {};
  const githubToken = String(data.refresh_token || "");
  if (!githubToken) return { relogin: true };
  const response = utils.fetch({
    url: GITHUB_API_BASE + "/copilot_internal/v2/token",
    method: "GET",
    headers: githubHeaders(githubToken, "token"),
  });
  if (response.status === 401) return { relogin: true };
  if (response.status !== 200) {
    throw new Error("GitHub Copilot token refresh failed with status " + response.status);
  }
  const body = parseBody(response.body);
  const token = String(body.token || "");
  if (!token) throw new Error("GitHub Copilot token refresh returned no token");
  const expires = Number(body.expires_at);
  const expiresAt = isFinite(expires) && expires > 0 ? Math.round(expires) : 0;
  const updated = {};
  Object.keys(data).forEach(function (key) {
    updated[key] = data[key];
  });
  updated.access_token = token;
  if (expiresAt > 0) updated.expires_at = expiresAt;
  const result = { credential: updated };
  if (expiresAt > 0) result.expiresAt = expiresAt;
  if (updated.email) result.label = updated.email;
  else if (updated.login) result.label = updated.login;
  return result;
}

export function signRequest(ctx, request) {
  const data = ctx.credential || {};
  if (!data.access_token && !data.refresh_token) return {};
  const host = requestHost(request.url);
  if (!host) return {};
  if (host === "api.github.com" || host === "github.com") {
    if (!data.refresh_token) return {};
    const headers = {};
    if (!hasHeader(request.headers, "Authorization")) {
      headers.Authorization = "token " + data.refresh_token;
    }
    if (!hasHeader(request.headers, "Accept")) headers.Accept = "application/json";
    Object.keys(COPILOT_HEADERS).forEach(function (name) {
      if (!hasHeader(request.headers, name)) headers[name] = COPILOT_HEADERS[name];
    });
    return { headers: headers };
  }
  const baseHost = requestHost(ctx.baseUrl);
  if (host === "api.githubcopilot.com" || host === baseHost) {
    const headers = {};
    if (!hasHeader(request.headers, "Authorization") && data.access_token) {
      headers.Authorization = "Bearer " + data.access_token;
    }
    Object.keys(COPILOT_HEADERS).forEach(function (name) {
      if (!hasHeader(request.headers, name)) headers[name] = COPILOT_HEADERS[name];
    });
    if (request.method === "POST" && !hasHeader(request.headers, "Openai-Intent")) {
      headers["Openai-Intent"] = "conversation-edits";
    }
    return { headers: headers };
  }
  return {};
}

function numeric(value) {
  if (typeof value === "string" && value.trim() !== "") value = Number(value);
  return typeof value === "number" && isFinite(value) ? value : undefined;
}

function nonNegative(value) {
  const number = numeric(value);
  return number !== undefined && number >= 0 ? number : undefined;
}

function resetTime(value) {
  if (value == null || value === "") return 0;
  if (typeof value === "number" || (typeof value === "string" && /^\d+(?:\.\d+)?$/.test(value.trim()))) {
    let number = Number(value);
    if (!isFinite(number) || number <= 0) return 0;
    if (number > 1e12) number = number / 1000;
    return Math.round(number);
  }
  if (typeof value !== "string") return 0;
  let text = value.trim();
  if (/^\d{4}-\d{2}-\d{2}$/.test(text)) text += "T00:00:00Z";
  const parsed = Date.parse(text);
  return isNaN(parsed) ? 0 : Math.round(parsed / 1000);
}

function usageWindows(payload) {
  const windows = [];
  const rootReset =
    resetTime(payload.quota_reset_date_utc) ||
    resetTime(payload.quota_reset_date) ||
    resetTime(payload.limited_user_reset_date) ||
    resetTime(payload.quota_reset_at);
  const names = {
    premium_interactions: localized("Premium requests", "高级请求"),
    chat: localized("Chat", "聊天"),
    completions: localized("Completions", "补全"),
  };
  const snapshots = payload.quota_snapshots;
  if (snapshots && typeof snapshots === "object" && !Array.isArray(snapshots)) {
    const ids = ["premium_interactions", "chat", "completions"];
    for (let index = 0; index < ids.length && windows.length < MAX_WINDOWS; index++) {
      const id = ids[index];
      const quota = snapshots[id];
      if (!quota || typeof quota !== "object") continue;
      const resetAt = resetTime(quota.quota_reset_at) || rootReset;
      const limit = nonNegative(quota.entitlement);
      const remaining = nonNegative(quota.quota_remaining);
      const legacyRemaining = nonNegative(quota.remaining);
      const percentRemaining = numeric(quota.percent_remaining);
      let used = undefined;
      if (limit !== undefined && limit > 0) {
        const left = remaining !== undefined ? remaining : legacyRemaining;
        if (left !== undefined) used = Math.max(0, Math.min(100, ((limit - left) / limit) * 100));
      }
      if (used === undefined && percentRemaining !== undefined) {
        used = Math.max(0, Math.min(100, 100 - percentRemaining));
      }
      if (quota.unlimited === true) {
        if (id === "premium_interactions" && quota.has_quota === false) used = 100;
        else if (used === undefined) used = 0;
      }
      if (used === undefined) continue;
      const window = {
        name: names[id],
        used: used,
        limit: 100,
        unit: "%",
      };
      if (resetAt > 0) window.resetAt = resetAt;
      windows.push(window);
    }
    if (windows.length > 0) return windows;
  }
  if (payload.monthly_quotas && payload.limited_user_quotas) {
    const ids = ["chat", "completions"];
    for (let index = 0; index < ids.length && windows.length < MAX_WINDOWS; index++) {
      const id = ids[index];
      const limit = nonNegative(payload.monthly_quotas[id]);
      const remaining = nonNegative(payload.limited_user_quotas[id]);
      if (limit === undefined || !(limit > 0) || remaining === undefined) continue;
      const window = {
        name: names[id],
        used: Math.max(0, Math.min(100, ((limit - remaining) / limit) * 100)),
        limit: 100,
        unit: "%",
      };
      if (rootReset > 0) window.resetAt = rootReset;
      windows.push(window);
    }
  }
  return windows;
}

function parseUsageResponse(response) {
  if (response.status !== 200) {
    return { error: "GitHub Copilot quota request failed with status " + response.status };
  }
  const payload = parseBody(response.body);
  if (!payload || Object.keys(payload).length === 0) {
    return { error: "GitHub Copilot quota response is empty" };
  }
  const windows = usageWindows(payload);
  if (windows.length === 0) {
    return { error: "GitHub Copilot quota response has no quota windows" };
  }
  return { payload: payload, balance: { windows: windows } };
}

export function buildBalanceRequest() {
  return {
    method: "GET",
    url: GITHUB_API_BASE + "/copilot_internal/user",
    headers: { Accept: "application/json", "User-Agent": USER_AGENT },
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
  if (windows.length === 0) return false;
  return windows.every(function (window) {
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
  const githubToken = String(data.refresh_token || "");
  if (!githubToken) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: GITHUB_API_BASE + "/copilot_internal/user",
    method: "GET",
    headers: githubHeaders(githubToken, "token"),
  });
  const parsed = parseUsageResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = {
    next: BALANCE_REFRESH_SECONDS,
    balance: parsed.balance,
  };
  const plan = String(parsed.payload.copilot_plan || "");
  if (plan && plan !== String(data.plan || "")) {
    const updated = {};
    Object.keys(data).forEach(function (key) {
      updated[key] = data[key];
    });
    updated.plan = plan;
    result.credential = updated;
  }
  if (exhausted(parsed.payload)) {
    result.next = secondsUntilReset(parsed.payload);
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized("GitHub Copilot account quota is used up", "GitHub Copilot 账号额度已用尽");
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized("GitHub Copilot account quota is available again", "GitHub Copilot 账号额度已恢复");
  }
  return result;
}

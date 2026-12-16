export const meta = {
  apiVersion: 1,
  key: "workbuddy",
  name: "WorkBuddy",
  icon: "CodeBuddy.Color",
  version: "1.0.0",
  author: { name: "QuantumNous" },
  description: {
    en: "Browser sign-in for WorkBuddy accounts with token refresh and quota-aware routing",
    zh: "WorkBuddy 国内版 账号浏览器登录、令牌刷新与按额度分流",
  },
  baseUrl: "https://copilot.tencent.com",
  relay: [
    { incoming_path: "/v1/chat/completions", upstream_path: "/v2/chat/completions" },
    { incoming_path: "/v1/messages", upstream_path: "/v1/messages" },
    { incoming_path: "/v1/messages/count_tokens", upstream_path: "/v1/messages/count_tokens" },
  ],
};

const BASE_URL = "https://copilot.tencent.com";
const BASE_HOST = "copilot.tencent.com";
const PLATFORM = "workbuddy";
const APP_VERSION = "5.13.1";
const APP_NAME = "WorkBuddy";
const CLI_VERSION = "2.185.0";
const SIGN_IN_INTERVAL = 2;
const SIGN_IN_TTL = 300;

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

function baseUrlOf(ctx) {
  return String((ctx && ctx.baseUrl) || BASE_URL).replace(/\/+$/, "");
}

function hasHeader(headers, name) {
  const lower = String(name).toLowerCase();
  return Object.keys(headers || {}).some(function (key) {
    return key.toLowerCase() === lower;
  });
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

function parseCode(value) {
  const number = parseInt(String(value == null ? 0 : value), 10);
  return isFinite(number) ? number : 0;
}

function envelopeData(env) {
  if (env && typeof env === "object" && env.data !== undefined) return env.data;
  return env;
}

function wbRequest(baseUrl, method, path, headers, body) {
  const merged = {
    Accept: "application/json",
    "Content-Type": "application/json",
    "User-Agent": "WorkBuddy/" + APP_VERSION,
  };
  const inputHeaders = headers || {};
  Object.keys(inputHeaders).forEach(function (name) {
    merged[name] = inputHeaders[name];
  });
  const request = {
    url: baseUrl + path,
    method: method,
    headers: merged,
  };
  if (body !== undefined) request.body = JSON.stringify(body);
  let response;
  try {
    response = utils.fetch(request);
  } catch (error) {
    return { status: 0, code: 0, transport: true, data: null };
  }
  const env = parseBody(response.body);
  const data = envelopeData(env);
  const object = data && typeof data === "object" && !Array.isArray(data) ? data : {};
  return {
    status: response.status,
    code: parseCode(env && env.code),
    transport: false,
    data: object,
  };
}

function withQuery(url, params) {
  const hashIndex = url.indexOf("#");
  let base = hashIndex >= 0 ? url.slice(0, hashIndex) : url;
  const hash = hashIndex >= 0 ? url.slice(hashIndex) : "";
  const query = params
    .map(function (pair) {
      return encodeURIComponent(pair[0]) + "=" + encodeURIComponent(String(pair[1]));
    })
    .join("&");
  if (query) base += (base.indexOf("?") >= 0 ? "&" : "?") + query;
  return base + hash;
}

function jwtClaims(token) {
  const parts = String(token || "").split(".");
  if (parts.length < 2) return {};
  try {
    const decoded = utils.base64URLDecode(parts[1]);
    const claims = JSON.parse(decoded);
    return claims && typeof claims === "object" ? claims : {};
  } catch (error) {
    return {};
  }
}

function expirySeconds(value) {
  const number = Number(value);
  if (!isFinite(number) || number <= 0) return 0;
  return Math.round(number > 1e12 ? number / 1000 : number);
}

function tokenExpiry(token, previous) {
  const expiresAt = expirySeconds(token.expiresAt);
  if (expiresAt > 0) return expiresAt;
  const expiresIn = Number(token.expiresIn);
  if (isFinite(expiresIn) && expiresIn > 0) {
    return utils.unixNow() + Math.round(expiresIn);
  }
  const exp = Number(jwtClaims(token.accessToken).exp);
  if (isFinite(exp) && exp > 0) return Math.round(exp);
  return Number(previous || 0) > 0 ? Number(previous) : 0;
}

function refreshTokenExpiry(token, refreshToken, previous) {
  const expiresAt = expirySeconds(token.refreshExpiresAt);
  if (expiresAt > 0) return expiresAt;
  const expiresIn = Number(token.refreshExpiresIn);
  if (isFinite(expiresIn) && expiresIn > 0) {
    return utils.unixNow() + Math.round(expiresIn);
  }
  if (token.refreshToken) {
    const exp = Number(jwtClaims(refreshToken).exp);
    if (isFinite(exp) && exp > 0) return Math.round(exp);
  }
  return Number(previous || 0) > 0 ? Number(previous) : 0;
}

function domainOf(baseUrl, token) {
  const fromToken = token && typeof token.domain === "string" ? token.domain.trim() : "";
  return fromToken || requestHost(baseUrl) || BASE_HOST;
}

function mergeCredential(previous, token, baseUrl) {
  const base = previous || {};
  const access = String((token && token.accessToken) || base.access_token || "");
  if (!access) throw new Error("WorkBuddy sign-in returned no access token");
  const refresh = String((token && token.refreshToken) || base.refresh_token || "");
  if (!refresh) throw new Error("WorkBuddy sign-in returned no refresh token");
  const updated = {};
  Object.keys(base).forEach(function (key) {
    updated[key] = base[key];
  });
  updated.access_token = access;
  updated.refresh_token = refresh;
  updated.expires_at = tokenExpiry(token || {}, base.expires_at);
  const refreshExpiresAt = refreshTokenExpiry(token || {}, refresh, base.refresh_expires_at);
  if (refreshExpiresAt > 0) updated.refresh_expires_at = refreshExpiresAt;
  const domain = domainOf(baseUrl, token);
  if (domain) updated.domain = domain;
  const tokenType = String((token && token.tokenType) || base.token_type || "");
  if (tokenType) updated.token_type = tokenType;
  if (token && token.uid) updated.uid = String(token.uid);
  return updated;
}

function enterpriseHeaders(credential) {
  const id = String((credential && credential.enterprise_id) || "").trim();
  return id ? { "X-Enterprise-Id": id, "X-Tenant-Id": id } : {};
}

function accountName(who, enterpriseId, enterpriseName) {
  const person = String(who.nickname || who.phoneNumber || who.uid || "").trim();
  if (!enterpriseId) return person || String(who.uid || "").trim();
  const team = String(enterpriseName || "").trim() || "enterprise " + enterpriseId.slice(-6);
  return person ? person + " · " + team : team;
}

function resolveEnterprise(baseUrl, accessToken, domain, who) {
  const ownId = String(who.enterpriseId || "").trim();
  const ownName = String(who.enterpriseName || "").trim();
  if (ownId && ownName) return { id: ownId, name: ownName };
  const type = String(who.type || "").trim().toLowerCase();
  if (!ownId && (!type || type === "personal")) return { id: "", name: "" };
  const response = wbRequest(baseUrl, "GET", "/v2/plugin/accounts", {
    Authorization: "Bearer " + accessToken,
    "X-Domain": domain,
    "X-No-User-Id": "true",
  });
  if (response.transport || response.status !== 200 || response.code !== 0) {
    return { id: ownId, name: ownName };
  }
  const accounts = Array.isArray(response.data.accounts) ? response.data.accounts : [];
  const mine = accounts.filter(function (item) {
    return (
      item &&
      item.uid === who.uid &&
      typeof item.enterpriseId === "string" &&
      item.enterpriseId.trim()
    );
  });
  if (ownId) {
    const found = mine.find(function (item) {
      return item.enterpriseId.trim() === ownId;
    });
    return { id: ownId, name: ownName || String((found && found.enterpriseName) || "").trim() };
  }
  const sameType = mine.filter(function (item) {
    return String(item.type || "").trim().toLowerCase() === type;
  });
  const last = mine.filter(function (item) {
    return item.lastLogin;
  });
  let pick;
  if (sameType.length === 1) pick = sameType[0];
  else if (last.length === 1) pick = last[0];
  else if (mine.length === 1) pick = mine[0];
  if (!pick) return { id: "", name: "" };
  return {
    id: pick.enterpriseId.trim(),
    name: String(pick.enterpriseName || "").trim(),
  };
}

function accountDone(baseUrl, token, who, previous) {
  const credential = mergeCredential(previous, token, baseUrl);
  const uid = String(who.uid || credential.uid || "").trim();
  if (!uid) throw new Error("WorkBuddy sign-in returned no account id");
  credential.uid = uid;
  const enterprise = resolveEnterprise(
    baseUrl,
    credential.access_token,
    credential.domain,
    who
  );
  credential.enterprise_id = enterprise.id;
  if (enterprise.name) credential.enterprise_name = enterprise.name;
  else delete credential.enterprise_name;
  const label = accountName(who, enterprise.id, enterprise.name) || uid;
  const accountId = "workbuddy:" + uid + (enterprise.id ? ":" + enterprise.id : "");
  credential.account_id = accountId;
  credential.label = label;
  credential.source = "browser";
  const result = {
    type: "done",
    credential: credential,
    accountId: accountId,
    label: label,
  };
  if (credential.expires_at > 0) result.expiresAt = credential.expires_at;
  return result;
}

function accountPoll(baseUrl, session, token) {
  const domain = domainOf(baseUrl, token);
  const headers = {
    Authorization: "Bearer " + token.accessToken,
    "X-Domain": domain,
    "X-No-User-Id": "true",
    "X-No-Enterprise-Id": "true",
  };
  const response = wbRequest(
    baseUrl,
    "GET",
    "/v2/plugin/login/account?state=" + encodeURIComponent(session.state),
    headers
  );
  if (
    response.transport ||
    response.status === 408 ||
    response.status === 429 ||
    response.code === 12151
  ) {
    return { pending: true };
  }
  if (response.status !== 200 || response.code !== 0) {
    throw new Error("WorkBuddy account request failed with status " + response.status);
  }
  return { pending: false, who: response.data };
}

function pendingStep(interval, session) {
  return {
    type: "pending",
    interval: interval,
    session: session,
  };
}

export function login(ctx, input) {
  const baseUrl = baseUrlOf(ctx);
  if (input === null) {
    const response = wbRequest(
      baseUrl,
      "POST",
      "/v2/plugin/auth/state?platform=" + encodeURIComponent(PLATFORM),
      {
        "X-No-Authorization": "true",
        "X-No-User-Id": "true",
        "X-No-Enterprise-Id": "true",
        "X-No-Department-Info": "true",
      },
      {}
    );
    if (response.transport || response.status !== 200 || response.code !== 0) {
      throw new Error("WorkBuddy sign-in request failed with status " + response.status);
    }
    const state = String((response.data && response.data.state) || "");
    const authUrl = String((response.data && response.data.authUrl) || "");
    if (!state || !authUrl || authUrl.indexOf("https://") !== 0) {
      throw new Error("WorkBuddy did not return a valid sign-in page");
    }
    const sessionId =
      utils.sha256(String(ctx.login.state || "") + "\n" + String(ctx.login.nonce || ""), "hex")
        .slice(0, 32) || String(ctx.login.state || "").slice(0, 32);
    const url = withQuery(authUrl, [
      ["version", APP_VERSION],
      ["loginSessionId", sessionId],
    ]);
    const session = {
      stage: "browser",
      state: state,
      expires_at: utils.unixNow() + SIGN_IN_TTL,
    };
    return {
      type: "browser",
      url: url,
      hint: {
        en: "Sign in to WorkBuddy in the browser; this finishes automatically.",
        zh: "在浏览器中登录 WorkBuddy，完成后会自动继续。",
      },
      interval: SIGN_IN_INTERVAL,
      expiresIn: SIGN_IN_TTL,
      session: session,
    };
  }
  if (input.poll) {
    const session = ctx.login.session || {};
    if (session.stage !== "browser" && session.stage !== "account") {
      throw new Error("This sign-in is not waiting for browser confirmation");
    }
    if (utils.unixNow() >= Number(session.expires_at || 0)) {
      throw new Error("The WorkBuddy sign-in has expired");
    }
    let token = session.token || null;
    if (!token) {
      const response = wbRequest(
        baseUrl,
        "GET",
        "/v2/plugin/auth/token?state=" + encodeURIComponent(session.state),
        {},
        undefined
      );
      if (
        response.transport ||
        response.status === 408 ||
        response.status === 429 ||
        response.code === 11217 ||
        (response.status === 200 && response.code === 0 && !response.data.accessToken)
      ) {
        return pendingStep(SIGN_IN_INTERVAL, session);
      }
      if (response.status !== 200 || response.code !== 0) {
        throw new Error("WorkBuddy sign-in failed with status " + response.status);
      }
      const got = response.data || {};
      const access = String(got.accessToken || "");
      if (!access) return pendingStep(SIGN_IN_INTERVAL, session);
      token = {
        accessToken: access,
        refreshToken: String(got.refreshToken || ""),
        expiresAt: got.expiresAt,
        expiresIn: got.expiresIn,
        refreshExpiresAt: got.refreshExpiresAt,
        refreshExpiresIn: got.refreshExpiresIn,
        domain: String(got.domain || ""),
        tokenType: String(got.tokenType || ""),
      };
    }
    const account = accountPoll(baseUrl, session, token);
    if (account.pending) {
      const nextSession = {
        stage: "account",
        state: session.state,
        expires_at: session.expires_at,
        token: token,
      };
      return pendingStep(SIGN_IN_INTERVAL, nextSession);
    }
    return accountDone(baseUrl, token, account.who || {}, ctx.credential);
  }
  throw new Error("Unsupported sign-in input");
}

export function refresh(ctx) {
  const data = ctx.credential || {};
  const refreshToken = String(data.refresh_token || "");
  if (!refreshToken) return { relogin: true };
  const baseUrl = baseUrlOf(ctx);
  const domain = String(data.domain || "") || requestHost(baseUrl) || BASE_HOST;
  const headers = {
    "X-Refresh-Token": refreshToken,
    "X-Auth-Refresh-Source": "plugin",
    "X-Domain": domain,
  };
  const ent = enterpriseHeaders(data);
  Object.keys(ent).forEach(function (name) {
    headers[name] = ent[name];
  });
  const response = wbRequest(
    baseUrl,
    "POST",
    "/v2/plugin/auth/token/refresh",
    headers,
    {}
  );
  if (
    response.status === 401 ||
    response.status === 403 ||
    response.code === 11001 ||
    response.code === 11002 ||
    response.code === 12153
  ) {
    return { relogin: true };
  }
  if (response.transport || response.status !== 200 || response.code !== 0) {
    throw new Error("WorkBuddy token refresh failed with status " + response.status);
  }
  const got = response.data || {};
  if (!got.accessToken) {
    throw new Error("WorkBuddy token refresh returned no access token");
  }
  const updated = mergeCredential(data, got, baseUrl);
  updated.uid = data.uid || "";
  updated.enterprise_id = data.enterprise_id || "";
  if (data.enterprise_name) updated.enterprise_name = data.enterprise_name;
  if (data.account_id) updated.account_id = data.account_id;
  if (data.label) updated.label = data.label;
  updated.source = "browser";
  const result = { credential: updated };
  if (updated.expires_at > 0) result.expiresAt = updated.expires_at;
  if (updated.label) result.label = updated.label;
  if (updated.account_id) result.accountId = updated.account_id;
  return result;
}

function credentialKey(ctx) {
  const data = ctx.credential || {};
  return String(data.api_key || ctx.apiKey || "").trim();
}

export function signRequest(ctx, request) {
  const data = ctx.credential || {};
  const host = requestHost(request.url);
  const baseHost = requestHost(ctx.baseUrl);
  if (!host || (host !== baseHost && host !== BASE_HOST)) return {};
  const key = credentialKey(ctx);
  const access = String(data.access_token || "").trim();
  if (!key && !access) return {};
  const headers = {};
  let userId = "";
  if (key) {
    headers.Authorization = "Bearer " + key;
    headers["X-API-Key"] = key;
    userId = "anonymous_" + key.slice(-8);
  } else {
    headers.Authorization = "Bearer " + access;
    userId = String(data.uid || "").trim();
    const domain = String(data.domain || "").trim() || host;
    headers["X-Domain"] = domain;
    const enterprise = enterpriseHeaders(data);
    Object.keys(enterprise).forEach(function (name) {
      headers[name] = enterprise[name];
    });
  }
  if (userId) headers["X-User-Id"] = userId;
  const defaults = {
    "X-Product": "SaaS",
    "X-IDE-Type": "WorkBuddy",
    "User-Agent": "WorkBuddy/" + APP_VERSION + " " + APP_NAME + "/" + APP_VERSION + " CLI/" + CLI_VERSION,
    "X-Requested-With": "XMLHttpRequest",
    "X-Agent-Intent": "craft",
    "X-Agent-Purpose": "conversation",
    "X-IDE-Name": "WorkBuddy",
    "X-IDE-Version": APP_VERSION,
  };
  Object.keys(defaults).forEach(function (name) {
    if (!hasHeader(request.headers, name)) headers[name] = defaults[name];
  });
  return { headers: headers };
}
const SUMMARY_PATH = "/billing/meter/get-user-resource-summary";
const BALANCE_REFRESH_SECONDS = 300;
const MAX_WINDOWS = 32;

function localized(en, zh) {
  return { en: en, zh: zh };
}

function numeric(value) {
  if (typeof value === "string" && value.trim() !== "") value = Number(value);
  return typeof value === "number" && isFinite(value) ? value : undefined;
}

function nonNegative(value) {
  const number = numeric(value);
  return number !== undefined && number >= 0 ? number : undefined;
}

function summaryData(env) {
  let data = env && env.data !== undefined ? env.data : env;
  if (data && data.Response && data.Response.Data && typeof data.Response.Data === "object") {
    data = data.Response.Data;
  }
  return data && typeof data === "object" && !Array.isArray(data) ? data : null;
}

function packageValues(item) {
  if (!item || typeof item !== "object") return null;
  let size = nonNegative(item.CycleTotalCapacity);
  if (size === undefined || size <= 0) size = nonNegative(item.CycleCapacitySize);
  if (size === undefined || size <= 0) size = nonNegative(item.CapacitySize);
  let remain = nonNegative(item.CycleRemainCapacity);
  if (remain === undefined) remain = nonNegative(item.CycleCapacityRemain);
  if (remain === undefined) remain = nonNegative(item.CapacityRemain);
  let used = nonNegative(item.CycleUsedCapacity);
  if (used === undefined) used = nonNegative(item.CycleCapacityUsed);
  if (used === undefined) used = nonNegative(item.CapacityUsed);
  if (size === undefined && remain === undefined && used === undefined) return null;
  if (size === undefined && remain !== undefined && used !== undefined) size = remain + used;
  if (remain === undefined && size !== undefined && used !== undefined) remain = Math.max(0, size - used);
  if (used === undefined && size !== undefined && remain !== undefined) used = Math.max(0, size - remain);
  if (used === undefined && size !== undefined) used = 0;
  if (size === undefined) return null;
  return {
    size: size,
    remain: remain === undefined ? Math.max(0, size - used) : Math.min(size, remain),
    used: Math.min(size, Math.max(used, size - (remain === undefined ? size : remain))),
  };
}

function remainingWindow(remaining) {
  if (remaining > 0) {
    return {
      name: localized("Remaining credits", "剩余积分"),
      used: 0,
      limit: remaining,
      unit: "credits",
    };
  }
  return { name: localized("Credits", "积分"), used: 1, limit: 1, unit: "credits" };
}

function summaryBalance(data) {
  if (!data) return null;
  const windows = [];
  let remaining = 0;
  let found = false;
  const packages = Array.isArray(data.Packages) ? data.Packages : [];
  for (let index = 0; index < packages.length && windows.length < MAX_WINDOWS; index++) {
    const values = packageValues(packages[index]);
    if (!values) continue;
    found = true;
    remaining += values.remain;
  }
  if (found) {
    let limit = 0;
    let used = 0;
    for (let index = 0; index < packages.length; index++) {
      const values = packageValues(packages[index]);
      if (!values) continue;
      limit += values.size;
      used += values.used;
    }
    if (limit > 0) {
      windows.push({
        name: localized("Credits", "积分"),
        used: Math.max(0, Math.min(limit, Math.max(used, limit - remaining))),
        limit: limit,
        unit: "credits",
      });
    }
  }
  const groups = data.CreditGroups;
  if (windows.length === 0 && Array.isArray(groups)) {
    const names = {
      plan_base: localized("Plan credits", "套餐额度"),
      plan_bonus: localized("Bonus credits", "赠送额度"),
      addon: localized("Add-on credits", "加购额度"),
      benefit: localized("Benefit credits", "福利额度"),
    };
    remaining = 0;
    found = false;
    for (let index = 0; index < groups.length && windows.length < MAX_WINDOWS; index++) {
      const group = groups[index];
      const values = packageValues(group);
      if (!values) continue;
      found = true;
      remaining += values.remain;
      if (values.size > 0) {
        const kind = String((group && group.Kind) || "").trim();
        windows.push({
          name: names[kind] || localized(kind || "Credits", kind || "积分"),
          used: values.used,
          limit: values.size,
          unit: "credits",
        });
      }
    }
  }
  if (windows.length === 0 && groups && typeof groups === "object" && !Array.isArray(groups)) {
    remaining = 0;
    found = false;
    Object.keys(groups).forEach(function (kind) {
      const value = nonNegative(groups[kind]);
      if (value === undefined) return;
      remaining += value;
      found = true;
    });
  }
  if (!found) {
    const total = nonNegative(data.TotalCredits);
    if (total === undefined) return null;
    remaining = total;
  }
  if (windows.length === 0) windows.push(remainingWindow(remaining));
  return { remaining: remaining, windows: windows };
}

function parseSummaryResponse(response) {
  if (response.status !== 200) {
    return { error: "WorkBuddy billing request failed with status " + response.status };
  }
  const env = parseBody(response.body);
  if (!env || Object.keys(env).length === 0) {
    return { error: "WorkBuddy billing response is empty" };
  }
  const code = env.code === undefined ? undefined : parseCode(env.code);
  if (code !== undefined && code !== 0 && code !== 200 && !env.data) {
    return { error: "WorkBuddy billing request failed: " + String(env.msg || "code " + code) };
  }
  const balance = summaryBalance(summaryData(env));
  if (!balance) return { error: "WorkBuddy billing response has no readable credits" };
  return balance;
}

export function buildBalanceRequest(ctx) {
  const data = (ctx && ctx.credential) || {};
  const headers = { Accept: "application/json" };
  const uid = String(data.uid || "").trim();
  if (uid) headers["X-Account-Uid"] = uid;
  return { method: "POST", path: SUMMARY_PATH, headers: headers, body: "{}" };
}

export function parseBalance(ctx, response) {
  const parsed = parseSummaryResponse(response);
  if (parsed.error) return { error: parsed.error };
  return { windows: parsed.windows };
}

function scheduledHeaders(ctx) {
  const data = ctx.credential || {};
  const headers = {
    Accept: "application/json",
    "Content-Type": "application/json",
    "User-Agent": "WorkBuddy/" + APP_VERSION + " " + APP_NAME + "/" + APP_VERSION + " CLI/" + CLI_VERSION,
    "X-Product": "SaaS",
    "X-IDE-Type": "WorkBuddy",
    "X-Requested-With": "XMLHttpRequest",
    "X-Agent-Intent": "craft",
    "X-Agent-Purpose": "conversation",
    "X-IDE-Name": "WorkBuddy",
    "X-IDE-Version": APP_VERSION,
  };
  const key = credentialKey(ctx);
  if (key) {
    headers.Authorization = "Bearer " + key;
    headers["X-API-Key"] = key;
    headers["X-User-Id"] = "anonymous_" + key.slice(-8);
    return headers;
  }
  const access = String(data.access_token || "").trim();
  if (!access) return null;
  headers.Authorization = "Bearer " + access;
  const uid = String(data.uid || "").trim();
  if (uid) {
    headers["X-User-Id"] = uid;
    headers["X-Account-Uid"] = uid;
  }
  const domain = String(data.domain || "").trim() || requestHost(ctx.baseUrl) || BASE_HOST;
  headers["X-Domain"] = domain;
  const enterprise = enterpriseHeaders(data);
  Object.keys(enterprise).forEach(function (name) {
    headers[name] = enterprise[name];
  });
  return headers;
}

export function scheduled(ctx) {
  const headers = scheduledHeaders(ctx);
  if (!headers) return { next: BALANCE_REFRESH_SECONDS };
  const response = utils.fetch({
    url: ctx.baseUrl + SUMMARY_PATH,
    method: "POST",
    headers: headers,
    body: "{}",
  });
  if (response.status === 401 || response.status === 403) {
    if (ctx.keyStatus !== "enabled") return { next: BALANCE_REFRESH_SECONDS };
    return {
      next: BALANCE_REFRESH_SECONDS,
      keyStatus: "auto_disabled",
      notify: localized("WorkBuddy account sign-in was rejected", "WorkBuddy 账号登录已失效"),
    };
  }
  const parsed = parseSummaryResponse(response);
  if (parsed.error) return { next: BALANCE_REFRESH_SECONDS };
  const result = { next: BALANCE_REFRESH_SECONDS, balance: { windows: parsed.windows } };
  if (parsed.remaining <= 0) {
    if (ctx.keyStatus === "enabled") {
      result.keyStatus = "auto_disabled";
      result.notify = localized(
        "WorkBuddy account credits are used up",
        "WorkBuddy 账号积分已用尽"
      );
    }
    return result;
  }
  if (ctx.keyStatus === "auto_disabled" && ctx.reason !== "disabled") {
    result.keyStatus = "enabled";
    result.notify = localized(
      "WorkBuddy account credits are available again",
      "WorkBuddy 账号积分已恢复"
    );
  }
  return result;
}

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

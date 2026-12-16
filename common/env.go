package common

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// PublicAPIBaseURL is advertised to API clients only. Site links and callbacks
// continue to use ServerAddress. A blank value preserves each client's default.
var PublicAPIBaseURL string

// Require ASCII DNS labels and reject numeric host shorthands that browsers
// interpret as IP addresses. IP literals are parsed separately with netip.
var publicAPIHostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

func InitPublicAPIBaseURL() error {
	raw := strings.TrimSpace(os.Getenv("PUBLIC_API_BASE_URL"))
	if raw == "" {
		PublicAPIBaseURL = ""
		return nil
	}

	// Never propagate URL parser errors: they can include credentials or query values.
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		strings.ContainsAny(raw, `?#%\`) || (u.Path != "" && u.Path != "/") || strings.HasSuffix(u.Host, ":") || u.Opaque != "" {
		return errors.New("PUBLIC_API_BASE_URL must be an HTTPS origin without credentials, path, query or fragment")
	}
	host := strings.ToLower(u.Hostname())
	ip, _ := netip.ParseAddr(host)
	if strings.HasPrefix(u.Host, "[") != ip.Is6() || (!ip.IsValid() && (len(host) > 253 || !publicAPIHostname.MatchString(host))) {
		return errors.New("PUBLIC_API_BASE_URL requires a valid DNS hostname or IP address")
	}
	if u.Scheme == "http" && host != "localhost" && (!ip.IsLoopback() || ip.Is4In6()) {
		return errors.New("PUBLIC_API_BASE_URL requires HTTPS except on localhost or loopback IP addresses")
	}
	if ip.Is6() {
		host = "[" + ip.String() + "]"
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil || port[0] == '0' {
			return errors.New("PUBLIC_API_BASE_URL port must be between 1 and 65535 without leading zeros")
		}
		if !(u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80") {
			host += ":" + port
		}
	}
	PublicAPIBaseURL = u.Scheme + "://" + host
	return nil
}

func GetEnvOrDefault(env string, defaultValue int) int {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	num, err := strconv.Atoi(os.Getenv(env))
	if err != nil {
		SysError(LogText("failed to parse %s: %s, using default value: %d", env, err.Error(), defaultValue))
		return defaultValue
	}
	return num
}

func GetEnvOrDefaultString(env string, defaultValue string) string {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	return os.Getenv(env)
}

func GetEnvOrDefaultBool(env string, defaultValue bool) bool {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	b, err := strconv.ParseBool(os.Getenv(env))
	if err != nil {
		SysError(LogText("failed to parse %s: %s, using default value: %t", env, err.Error(), defaultValue))
		return defaultValue
	}
	return b
}

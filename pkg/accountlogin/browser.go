package accountlogin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gorilla/websocket"
)

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpMessage struct {
	ID     int64             `json:"id"`
	Method string            `json:"method"`
	Params common.RawMessage `json:"params"`
	Result common.RawMessage `json:"result"`
	Error  *cdpError         `json:"error"`
}

type browserSession struct {
	cmd         *exec.Cmd
	userDataDir string
	trackDir    bool
	conn        *websocket.Conn
	writeMu     sync.Mutex
	pendingMu   sync.Mutex
	pending     map[int64]chan cdpMessage
	nextID      atomic.Int64
	closed      chan struct{}
	closeOnce   sync.Once
	waitDone    chan error
	urlsMu      sync.Mutex
	seenURLs    []string
}

func findChrome(explicit string) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return explicit, nil
		}
		if path, err := exec.LookPath(explicit); err == nil {
			return path, nil
		}
		return "", fmt.Errorf("Chrome executable not found: %s", explicit)
	}
	for _, env := range []string{"ACCOUNT_LOGIN_CHROME_PATH", "CHROME_PATH"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			if info, err := os.Stat(value); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return value, nil
			}
		}
	}
	home, _ := os.UserHomeDir()
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			filepath.Join(home, "Applications/Google Chrome.app/Contents/MacOS/Google Chrome"),
			filepath.Join(home, "Applications/Chromium.app/Contents/MacOS/Chromium"),
		}
	case "windows":
		candidates = []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("LocalAppData"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		}
	default:
		candidates = []string{
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/snap/bin/chromium",
		}
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "msedge"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("no Chrome or Chromium executable found; pass --chrome or set ACCOUNT_LOGIN_CHROME_PATH")
}

func launchBrowser(ctx context.Context, opts Options) (*browserSession, error) {
	chromePath, err := findChrome(opts.ChromePath)
	if err != nil {
		return nil, err
	}
	userDataDir := strings.TrimSpace(opts.UserDataDir)
	trackDir := false
	if userDataDir == "" {
		userDataDir, err = os.MkdirTemp("", "new-api-account-login-")
		if err != nil {
			return nil, errors.New("could not create browser profile directory")
		}
		trackDir = true
	} else if err := os.MkdirAll(userDataDir, 0o700); err != nil {
		return nil, errors.New("could not create browser profile directory")
	}
	args := []string{
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + userDataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-default-apps",
		"--disable-extensions",
		"--disable-sync",
		"--mute-audio",
		"--window-size=1280,900",
		"--lang=en-US",
		"about:blank",
	}
	if !opts.Headed {
		args = append([]string{"--headless=new"}, args...)
	}
	if trackDir {
		// A temporary profile signs in from an incognito window, like an
		// administrator does by hand: OpenAI counts paid accounts per device,
		// which is the oai-did cookie of the browser context, and an
		// off-the-record context never carries one over.
		args = append([]string{"--incognito"}, args...)
	}
	if opts.NoSandbox {
		args = append(args, "--no-sandbox")
	}
	if proxy := strings.TrimSpace(opts.ProxyURL); proxy != "" {
		args = append(args, "--proxy-server="+proxy)
	}
	cmd := exec.Command(chromePath, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		if trackDir {
			_ = os.RemoveAll(userDataDir)
		}
		return nil, errors.New("could not start Chrome")
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	port, err := waitForDevToolsPort(ctx, userDataDir, waitDone)
	if err != nil {
		killBrowserProcess(cmd, waitDone)
		if trackDir {
			_ = os.RemoveAll(userDataDir)
		}
		return nil, err
	}
	wsURL, err := pageTargetWebSocket(ctx, port)
	if err != nil {
		killBrowserProcess(cmd, waitDone)
		if trackDir {
			_ = os.RemoveAll(userDataDir)
		}
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, _, err := websocket.DefaultDialer.DialContext(dialCtx, wsURL, nil)
	if err != nil {
		killBrowserProcess(cmd, waitDone)
		if trackDir {
			_ = os.RemoveAll(userDataDir)
		}
		return nil, errors.New("could not connect to the browser debugging interface")
	}
	conn.SetReadLimit(8 << 20)
	session := &browserSession{
		cmd:         cmd,
		userDataDir: userDataDir,
		trackDir:    trackDir,
		conn:        conn,
		pending:     make(map[int64]chan cdpMessage),
		closed:      make(chan struct{}),
		waitDone:    waitDone,
	}
	go session.readLoop()
	for _, method := range []string{"Page.enable", "Runtime.enable", "Network.enable"} {
		if _, err := session.call(ctx, method, nil); err != nil {
			session.Close()
			return nil, err
		}
	}
	return session, nil
}

func waitForDevToolsPort(ctx context.Context, userDataDir string, waitDone <-chan error) (int, error) {
	portFile := filepath.Join(userDataDir, "DevToolsActivePort")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		select {
		case err := <-waitDone:
			if err == nil {
				return 0, errors.New("browser exited before its debugging port was ready")
			}
			return 0, errors.New("browser exited before its debugging port was ready")
		default:
		}
		data, err := os.ReadFile(portFile)
		if err == nil {
			scanner := bufio.NewScanner(strings.NewReader(string(data)))
			if scanner.Scan() {
				port, parseErr := strconv.Atoi(strings.TrimSpace(scanner.Text()))
				if parseErr == nil && port > 0 && port <= 65535 {
					return port, nil
				}
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return 0, errors.New("browser debugging port did not become ready")
}

func pageTargetWebSocket(ctx context.Context, port int) (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	listURL := fmt.Sprintf("http://127.0.0.1:%d/json/list", port)
	deadline := time.Now().Add(8 * time.Second)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if readErr == nil && resp.StatusCode == http.StatusOK {
				var targets []struct {
					Type                 string `json:"type"`
					WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
				}
				if common.Unmarshal(body, &targets) == nil {
					for _, target := range targets {
						if target.Type == "page" && target.WebSocketDebuggerURL != "" {
							return target.WebSocketDebuggerURL, nil
						}
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return "", errors.New("browser page target was not available")
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func killBrowserProcess(cmd *exec.Cmd, waitDone <-chan error) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
	}
}

func (s *browserSession) readLoop() {
	defer s.markClosed()
	for {
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg cdpMessage
		if common.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.ID != 0 {
			s.pendingMu.Lock()
			ch := s.pending[msg.ID]
			delete(s.pending, msg.ID)
			s.pendingMu.Unlock()
			if ch != nil {
				ch <- msg
			}
			continue
		}
		s.recordEvent(msg)
	}
}

func (s *browserSession) recordEvent(msg cdpMessage) {
	switch msg.Method {
	case "Network.requestWillBeSent":
		var params struct {
			Request struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if common.Unmarshal(msg.Params, &params) == nil && params.Request.URL != "" {
			s.recordURL(params.Request.URL)
		}
	case "Page.frameNavigated":
		var params struct {
			Frame struct {
				URL string `json:"url"`
			} `json:"frame"`
		}
		if common.Unmarshal(msg.Params, &params) == nil && params.Frame.URL != "" {
			s.recordURL(params.Frame.URL)
		}
	}
}

func (s *browserSession) recordURL(value string) {
	s.urlsMu.Lock()
	defer s.urlsMu.Unlock()
	if len(s.seenURLs) > 200 {
		s.seenURLs = s.seenURLs[len(s.seenURLs)-100:]
	}
	s.seenURLs = append(s.seenURLs, value)
}

func (s *browserSession) seenURLSnapshot() []string {
	s.urlsMu.Lock()
	defer s.urlsMu.Unlock()
	return append([]string(nil), s.seenURLs...)
}

func (s *browserSession) markClosed() {
	s.closeOnce.Do(func() {
		close(s.closed)
		s.pendingMu.Lock()
		for id, ch := range s.pending {
			delete(s.pending, id)
			close(ch)
		}
		s.pendingMu.Unlock()
	})
}

func (s *browserSession) call(ctx context.Context, method string, params any) (common.RawMessage, error) {
	id := s.nextID.Add(1)
	request := map[string]any{"id": id, "method": method}
	if params != nil {
		request["params"] = params
	}
	encoded, err := common.Marshal(request)
	if err != nil {
		return nil, err
	}
	ch := make(chan cdpMessage, 1)
	s.pendingMu.Lock()
	select {
	case <-s.closed:
		s.pendingMu.Unlock()
		return nil, errors.New("browser connection is closed")
	default:
	}
	s.pending[id] = ch
	s.pendingMu.Unlock()
	s.writeMu.Lock()
	err = s.conn.WriteMessage(websocket.TextMessage, encoded)
	s.writeMu.Unlock()
	if err != nil {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
		return nil, errors.New("browser connection write failed")
	}
	select {
	case msg, ok := <-ch:
		if !ok {
			return nil, errors.New("browser connection is closed")
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("browser command failed: %s", msg.Error.Message)
		}
		return msg.Result, nil
	case <-ctx.Done():
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
		return nil, ctx.Err()
	}
}

func (s *browserSession) navigate(ctx context.Context, target string) error {
	result, err := s.call(ctx, "Page.navigate", map[string]any{"url": target})
	if err != nil {
		return err
	}
	var outcome struct {
		ErrorText string `json:"errorText"`
	}
	if common.Unmarshal(result, &outcome) == nil && outcome.ErrorText != "" {
		return errors.New("browser navigation failed")
	}
	return nil
}

func (s *browserSession) evaluateString(ctx context.Context, expression string) (string, error) {
	result, err := s.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return "", err
	}
	var outcome struct {
		Result struct {
			Value common.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := common.Unmarshal(result, &outcome); err != nil {
		return "", errors.New("browser evaluation returned invalid JSON")
	}
	if outcome.ExceptionDetails != nil {
		return "", errors.New("browser page script failed")
	}
	if len(outcome.Result.Value) == 0 || string(outcome.Result.Value) == "null" {
		return "", nil
	}
	var value string
	if err := common.Unmarshal(outcome.Result.Value, &value); err != nil {
		return "", errors.New("browser evaluation returned a non-string value")
	}
	return value, nil
}

func (s *browserSession) Close() {
	if s == nil {
		return
	}
	s.markClosed()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	killBrowserProcess(s.cmd, s.waitDone)
	if s.trackDir {
		_ = os.RemoveAll(s.userDataDir)
	}
}

func newLoginHTTPClient(proxyURL string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL != "" {
		parsed, err := url.Parse(proxyURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return nil, errors.New("proxy URL is invalid")
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: transport}, nil
}

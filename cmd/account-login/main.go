package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/accountlogin"
)

type inputEntry struct {
	Line     int
	Cred     accountlogin.Credential
	Email    string
	ParseErr error
}

type entryOutcome struct {
	Result *accountlogin.CodexLoginResult
	Err    error
}

func main() {
	var (
		file           = flag.String("file", "", "input file with email----password----2fa_secret lines (default stdin)")
		outDir         = flag.String("out", "", "directory to write <email>.auth.json files")
		chromePath     = flag.String("chrome", "", "Chrome/Chromium executable path")
		headed         = flag.Bool("headed", false, "show the browser window (useful for manual verification)")
		noSandbox      = flag.Bool("no-sandbox", false, "start Chrome with --no-sandbox")
		proxyURL       = flag.String("proxy", "", "proxy URL for Chrome and the token exchange")
		profileDir     = flag.String("profile-dir", "", "reuse a Chrome user data directory")
		timeout        = flag.Duration("timeout", 2*time.Minute, "per-account login timeout")
		challengeGrace = flag.Duration("challenge-grace", 15*time.Second, "how long a verification challenge may remain before failing")
		concurrency    = flag.Int("concurrency", 1, "accounts to log in at once")
		authBaseURL    = flag.String("auth-base-url", "", "override OpenAI auth base URL")
		tokenURL       = flag.String("token-url", "", "override OpenAI token URL")
		redirectURI    = flag.String("redirect-uri", "", "override OAuth redirect URI")
	)
	flag.Parse()

	if *concurrency < 1 {
		fmt.Fprintln(os.Stderr, "--concurrency must be at least 1")
		os.Exit(2)
	}
	if *profileDir != "" && *concurrency > 1 {
		fmt.Fprintln(os.Stderr, "--profile-dir cannot be used with --concurrency greater than 1")
		os.Exit(2)
	}

	entries, err := readEntries(*file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(entries) == 0 {
		fmt.Fprintln(os.Stderr, "no credential lines found; expected email----password----2fa_secret")
		os.Exit(1)
	}

	var logMu sync.Mutex
	logf := func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}

	outcomes := make([]entryOutcome, len(entries))
	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	for index := range entries {
		entry := &entries[index]
		if entry.ParseErr != nil {
			outcomes[index] = entryOutcome{Err: entry.ParseErr}
			continue
		}
		wg.Add(1)
		go func(index int, cred accountlogin.Credential) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			opts := accountlogin.Options{
				AuthBaseURL:    *authBaseURL,
				TokenURL:       *tokenURL,
				RedirectURI:    *redirectURI,
				ProxyURL:       *proxyURL,
				ChromePath:     *chromePath,
				Headed:         *headed,
				NoSandbox:      *noSandbox,
				UserDataDir:    *profileDir,
				Timeout:        *timeout,
				ChallengeGrace: *challengeGrace,
				Progress: func(message string) {
					logf("[%s] %s", cred.Email, message)
				},
			}
			result, loginErr := accountlogin.LoginCodex(context.Background(), cred, opts)
			outcomes[index] = entryOutcome{Result: result, Err: loginErr}
		}(index, entry.Cred)
	}
	wg.Wait()

	var successes []accountlogin.CodexAuthFile
	failed := 0
	for index, entry := range entries {
		outcome := outcomes[index]
		if outcome.Err != nil {
			failed++
			logf("[fail] line %d: %s", entry.Line, outcome.Err.Error())
			continue
		}
		if outcome.Result == nil {
			failed++
			logf("[fail] line %d: login failed", entry.Line)
			continue
		}
		successes = append(successes, outcome.Result.AuthFile)
		logf("[ok] %s account_id=%s", entry.Cred.Email, outcome.Result.AccountID)
		if *outDir != "" {
			if writeErr := writeAuthFile(*outDir, entry.Cred.Email, outcome.Result.AuthJSON); writeErr != nil {
				failed++
				logf("[fail] %s: %v", entry.Cred.Email, writeErr)
				continue
			}
			logf("[file] %s", filepath.Join(*outDir, authFileName(entry.Cred.Email)))
		}
	}

	encoded, err := common.Marshal(successes)
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not encode auth files")
		os.Exit(1)
	}
	pretty, err := common.IndentJson(encoded)
	if err != nil {
		pretty = encoded
	}
	fmt.Println(string(pretty))
	if failed > 0 || len(successes) == 0 {
		os.Exit(1)
	}
}

func readEntries(path string) ([]inputEntry, error) {
	var scanner *bufio.Scanner
	if strings.TrimSpace(path) == "" || path == "-" {
		scanner = bufio.NewScanner(os.Stdin)
	} else {
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("could not open input file: %w", err)
		}
		defer file.Close()
		scanner = bufio.NewScanner(file)
	}
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var entries []inputEntry
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		cred, err := accountlogin.ParseCredentialLine(line)
		entry := inputEntry{Line: lineNo, Cred: cred, ParseErr: err}
		if err == nil {
			entry.Email = cred.Email
		}
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("could not read credential input: %w", err)
	}
	return entries, nil
}

func authFileName(email string) string {
	var builder strings.Builder
	for _, ch := range strings.ToLower(strings.TrimSpace(email)) {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '@', ch == '.', ch == '_', ch == '-':
			builder.WriteRune(ch)
		default:
			builder.WriteByte('_')
		}
	}
	name := strings.Trim(builder.String(), "._")
	if name == "" {
		name = "account"
	}
	return name + ".auth.json"
}

func writeAuthFile(dir, email string, authJSON []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create output directory failed")
	}
	payload := authJSON
	if pretty, err := common.IndentJson(authJSON); err == nil {
		payload = append(pretty, '\n')
	}
	path := filepath.Join(dir, authFileName(email))
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		return fmt.Errorf("write auth file failed")
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

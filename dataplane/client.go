package dataplane

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
)

const (
	ReservePath = "/internal/data-node/v1/reserve"
	SettlePath  = "/internal/data-node/v1/settle"
	ReleasePath = "/internal/data-node/v1/release"

	maxControlResponseBytes = 64 << 10
)

// APIError is a control-plane response carrying its own error envelope.
type APIError = nodebilling.APIError

// InvalidRequestError means local validation rejected the request before it was
// sent, so repeating it cannot change the outcome.
type InvalidRequestError struct {
	Err error
}

func (e *InvalidRequestError) Error() string {
	return "data node control request is invalid: " + e.Err.Error()
}
func (e *InvalidRequestError) Unwrap() error { return e.Err }

// IsPermanent reports whether the control plane gave a final answer for this
// event, so retrying cannot succeed. Only a known business error from the
// control plane qualifies. Protocol failures (credentials, routing, framing)
// and responses the data node does not recognize, including error envelopes
// produced by a proxy, must be sent again: nothing is dropped, and the failure
// stays visible on the event.
func IsPermanent(err error) bool {
	var invalid *InvalidRequestError
	if errors.As(err, &invalid) {
		return true
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Status < 400 || apiErr.Status >= 500 ||
		apiErr.Status == http.StatusRequestTimeout || apiErr.Status == http.StatusTooManyRequests {
		return false
	}
	return nodebilling.IsBusinessErrorCode(apiErr.Code)
}

type Client struct {
	baseURL *url.URL
	nodeID  string
	secret  []byte
	HTTP    *http.Client
	Now     func() time.Time
}

// NewClient creates a signed control-plane client. HTTPS is required except
// for loopback test endpoints; credentials, query strings, and base paths are
// rejected so the signed path is unambiguous.
func NewClient(baseURL, nodeID string, secret []byte, httpClient *http.Client) (*Client, error) {
	if err := nodebilling.ValidateNodeID(nodeID); err != nil {
		return nil, err
	}
	if len(secret) < 32 {
		return nil, errors.New("data node secret must contain at least 32 bytes")
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("invalid data node control URL")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return nil, errors.New("data node control URL must not contain a path")
	}
	host := strings.ToLower(parsed.Hostname())
	ip := net.ParseIP(host)
	loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopback) {
		return nil, errors.New("data node control URL requires HTTPS except on loopback")
	}
	parsed.Path = ""
	parsed.RawPath = ""
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	// A path-bound signature must not follow redirects, even with a custom transport.
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		baseURL: parsed, nodeID: nodeID, secret: append([]byte(nil), secret...),
		HTTP: &client, Now: time.Now,
	}, nil
}

func (c *Client) Reserve(ctx context.Context, req nodebilling.ReserveRequest) (*nodebilling.Reservation, error) {
	if err := req.Validate(); err != nil {
		return nil, &InvalidRequestError{Err: err}
	}
	return c.call(ctx, ReservePath, req)
}

func (c *Client) Settle(ctx context.Context, req nodebilling.SettleRequest) (*nodebilling.Reservation, error) {
	if err := req.Validate(); err != nil {
		return nil, &InvalidRequestError{Err: err}
	}
	return c.call(ctx, SettlePath, req)
}

func (c *Client) Release(ctx context.Context, req nodebilling.ReleaseRequest) (*nodebilling.Reservation, error) {
	if err := req.Validate(); err != nil {
		return nil, &InvalidRequestError{Err: err}
	}
	return c.call(ctx, ReleasePath, req)
}

func (c *Client) call(ctx context.Context, path string, payload any) (*nodebilling.Reservation, error) {
	body, err := common.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.baseURL.String(), "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	timestamp := strconv.FormatInt(c.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set(nodebilling.HeaderNodeID, c.nodeID)
	req.Header.Set(nodebilling.HeaderTimestamp, timestamp)
	req.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(c.secret, c.nodeID, timestamp, http.MethodPost, path, body))
	response, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, maxControlResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(responseBody) > maxControlResponseBytes {
		return nil, errors.New("data node control response too large")
	}
	var envelope nodebilling.Response
	if len(responseBody) > 0 {
		if decodeErr := common.Unmarshal(responseBody, &envelope); decodeErr != nil {
			if response.StatusCode < 200 || response.StatusCode >= 300 {
				return nil, fmt.Errorf("data node control API returned status %d without a valid response body", response.StatusCode)
			}
			return nil, errors.New("data node control response is invalid")
		}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// Only the control plane's own error envelope is a final answer. A 4xx
		// produced by a proxy, WAF, or tunnel carries none and is retried.
		if envelope.Error == nil || envelope.Error.Code == "" {
			return nil, fmt.Errorf("data node control API returned status %d without a control error envelope", response.StatusCode)
		}
		envelope.Error.Status = response.StatusCode
		return nil, envelope.Error
	}
	if envelope.Error != nil {
		return nil, &APIError{Status: response.StatusCode, Code: envelope.Error.Code, Message: envelope.Error.Message}
	}
	r := envelope.Reservation
	if r == nil || r.NodeID != c.nodeID {
		return nil, errors.New("missing or mismatched control reservation")
	}
	var matches bool
	switch sent := payload.(type) {
	case nodebilling.ReserveRequest:
		matches = r.Status == nodebilling.ReservationReserved && r.RequestID == sent.RequestID &&
			r.UserID == sent.UserID && r.TokenID == sent.TokenID && r.ReservedQuota == sent.EstimatedQuota &&
			r.Model == sent.Model && r.Group == sent.Group && r.PriceVersion == sent.PriceVersion
	case nodebilling.SettleRequest:
		matches = r.Status == nodebilling.ReservationSettled && r.RequestID == sent.RequestID &&
			r.ActualQuota != nil && *r.ActualQuota == sent.ActualQuota
	case nodebilling.ReleaseRequest:
		matches = r.Status == nodebilling.ReservationReleased && r.RequestID == sent.RequestID
	}
	if !matches {
		return nil, errors.New("control response does not match the requested transition")
	}
	return r, nil
}

// FlushResult summarizes one bounded outbox dispatch pass.
type FlushResult struct {
	Processed int
	Acked     int
	Retried   int
	Dead      int
}

// Sender drains the durable outbox with exponential backoff. A failed request
// keeps the same event ID so the control plane can apply it idempotently.
type Sender struct {
	Client    *Client
	Store     *Store
	Now       func() time.Time
	Batch     int
	BaseDelay time.Duration
	MaxDelay  time.Duration
}

func (s *Sender) FlushOnce(ctx context.Context) (FlushResult, error) {
	result := FlushResult{}
	if s == nil || s.Client == nil || s.Store == nil {
		return result, errors.New("sender requires client and store")
	}
	nowFn := s.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	events, err := s.Store.PendingEvents(now.Unix(), s.Batch)
	if err != nil {
		return result, err
	}
	baseDelay := s.BaseDelay
	if baseDelay <= 0 {
		baseDelay = 2 * time.Second
	}
	maxDelay := s.MaxDelay
	if maxDelay <= 0 {
		maxDelay = 5 * time.Minute
	}
	var firstErr error
	var storeErr error
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Processed++
		var callErr error
		switch event.Kind {
		case OutboxKindSettle:
			settle := nodebilling.SettleRequest{RequestID: event.RequestID, ActualQuota: event.ActualQuota, ChannelID: event.ChannelID}
			if event.LogJSON != "" {
				var consumeLog nodebilling.ConsumeLog
				if err := common.UnmarshalJsonStr(event.LogJSON, &consumeLog); err == nil {
					settle.Log = &consumeLog
				}
				if settle.Log == nil || settle.Validate() != nil {
					common.SysError(common.LogText("data node skipped invalid consume log: event=%d", event.Id))
					settle.Log = nil
				}
			}
			_, callErr = s.Client.Settle(ctx, settle)
		case OutboxKindRelease:
			_, callErr = s.Client.Release(ctx, nodebilling.ReleaseRequest{RequestID: event.RequestID, Reason: event.Reason})
		default:
			callErr = fmt.Errorf("unknown outbox event kind %q", event.Kind)
		}
		// A transition the store refuses to record is reported separately and
		// is not counted: the event keeps its previous state and is picked up
		// by a later pass.
		if callErr == nil {
			if markErr := s.Store.MarkAcked(event.Id, now.Unix()); markErr != nil {
				storeErr = errors.Join(storeErr, markErr)
				continue
			}
			result.Acked++
			continue
		}
		if firstErr == nil {
			firstErr = callErr
		}
		if IsPermanent(callErr) {
			if markErr := s.Store.MarkDead(event.Id, callErr.Error(), now.Unix()); markErr != nil {
				storeErr = errors.Join(storeErr, markErr)
				continue
			}
			result.Dead++
			continue
		}
		delay := baseDelay
		for range event.Attempts {
			if delay >= maxDelay/2 {
				delay = maxDelay
				break
			}
			delay *= 2
		}
		if delay > maxDelay {
			delay = maxDelay
		}
		nextAt := now.Add(delay).Unix()
		if markErr := s.Store.MarkRetry(event.Id, callErr.Error(), nextAt, now.Unix()); markErr != nil {
			storeErr = errors.Join(storeErr, markErr)
			continue
		}
		result.Retried++
	}
	return result, errors.Join(firstErr, storeErr)
}

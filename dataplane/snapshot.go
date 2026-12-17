package dataplane

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

var (
	ErrSnapshotStale    = errors.New("data node snapshot is stale")
	ErrSnapshotInvalid  = errors.New("data node snapshot is invalid")
	ErrSnapshotRollback = errors.New("data node snapshot rollback rejected")
)

// Client.Snapshot fetches a signed configuration snapshot. The response
// signature covers the nonce, fingerprint, HTTP status and exact body bytes.
func (c *Client) Snapshot(ctx context.Context, req nodebilling.SnapshotRequest) (*nodebilling.Snapshot, string, error) {
	if req.Nonce == "" || len(req.Nonce) > nodebilling.MaxRequestID || len(req.Fingerprint) > 64 || !isLowerHexOrID(req.Nonce) {
		return nil, "", fmt.Errorf("invalid snapshot request")
	}
	body, err := common.Marshal(req)
	if err != nil {
		return nil, "", err
	}
	url := strings.TrimRight(c.baseURL.String(), "/") + nodebilling.SnapshotPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	timestamp := fmt.Sprintf("%d", c.Now().Unix())
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set(nodebilling.HeaderNodeID, c.nodeID)
	httpReq.Header.Set(nodebilling.HeaderTimestamp, timestamp)
	httpReq.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(c.secret, c.nodeID, timestamp, http.MethodPost, nodebilling.SnapshotPath, body))
	response, err := c.HTTP.Do(httpReq)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, maxControlResponseBytes+1))
		var envelope nodebilling.Response
		if len(raw) <= maxControlResponseBytes && common.Unmarshal(raw, &envelope) == nil && envelope.Error != nil && envelope.Error.Code != "" {
			envelope.Error.Status = response.StatusCode
			return nil, "", envelope.Error
		}
		return nil, "", fmt.Errorf("data node snapshot failed with status %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, nodebilling.MaxSnapshotBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(raw) > nodebilling.MaxSnapshotBytes {
		return nil, "", fmt.Errorf("%w: too large", ErrSnapshotInvalid)
	}
	fingerprint := response.Header.Get(nodebilling.HeaderFingerprint)
	if fingerprint == "" {
		return nil, "", fmt.Errorf("%w: missing fingerprint", ErrSnapshotInvalid)
	}
	signature := response.Header.Get(nodebilling.HeaderSnapshotSig)
	if !nodebilling.VerifySnapshotResponse(c.secret, c.nodeID, req.Nonce, fingerprint, response.StatusCode, raw, signature) {
		return nil, "", fmt.Errorf("%w: bad signature", ErrSnapshotInvalid)
	}
	var envelope nodebilling.SnapshotResponse
	if err := common.Unmarshal(raw, &envelope); err != nil {
		return nil, "", fmt.Errorf("%w: bad body", ErrSnapshotInvalid)
	}
	if envelope.Fingerprint != fingerprint {
		return nil, "", fmt.Errorf("%w: mismatched fingerprint", ErrSnapshotInvalid)
	}
	if envelope.NotModified {
		if envelope.Snapshot != nil || req.Fingerprint != fingerprint {
			return nil, "", fmt.Errorf("%w: unexpected not-modified reply", ErrSnapshotInvalid)
		}
		return nil, fingerprint, nil
	}
	if envelope.Snapshot == nil {
		return nil, "", fmt.Errorf("%w: missing snapshot", ErrSnapshotInvalid)
	}
	if err := ValidateSnapshot(envelope.Snapshot); err != nil {
		return nil, "", err
	}
	return envelope.Snapshot, fingerprint, nil
}

func isLowerHexOrID(value string) bool {
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-", r)) {
			return false
		}
	}
	return true
}

// ValidateSnapshot checks structural and cross-reference invariants before a
// snapshot can be persisted. It does not treat the snapshot as trusted config;
// ApplyDataNodeOptions validates the pricing options separately.
func ValidateSnapshot(s *nodebilling.Snapshot) error {
	if s == nil || s.Version != 1 {
		return fmt.Errorf("%w: unsupported version", ErrSnapshotInvalid)
	}
	users := map[int]bool{}
	for _, u := range s.Users {
		if u.ID <= 0 || users[u.ID] || u.Username == "" || u.Group == "" || len(u.Username) > 255 || len(u.Group) > 64 || len(u.Language) > 32 {
			return fmt.Errorf("%w: invalid user", ErrSnapshotInvalid)
		}
		users[u.ID] = true
	}
	tokens := map[int]bool{}
	for _, t := range s.Tokens {
		if t.ID <= 0 || tokens[t.ID] || !users[t.UserID] || len(t.Lookup) != 64 || !isHexString(t.Lookup) ||
			len(t.Name) > 255 || len(t.Group) > 64 || len(t.Models) > 65535 || len(t.AutoGroups) > 65535 || (t.AllowIPs != nil && len(*t.AllowIPs) > 4096) {
			return fmt.Errorf("%w: invalid token", ErrSnapshotInvalid)
		}
		if t.Expires != -1 && t.Expires <= 0 || (!t.Unlimited && t.RemainQuota < 0) {
			return fmt.Errorf("%w: invalid token expiry or quota", ErrSnapshotInvalid)
		}
		tokens[t.ID] = true
	}
	channels := map[int]bool{}
	for _, ch := range s.Channels {
		if ch.ID <= 0 || channels[ch.ID] || ch.Type <= 0 || ch.Name == "" || len(ch.Name) > 255 || len(ch.Models) > 65535 || len(ch.Groups) > 1024 ||
			optionalLen(ch.OpenAIOrganization) > 255 || optionalLen(ch.Tag) > 255 ||
			optionalLen(ch.ParamOverride) > 65535 || optionalLen(ch.HeaderOverride) > 65535 ||
			(len(ch.Key) > 65535 || optionalLen(ch.BaseURL) > 1024 || len(ch.Other) > 65535 || len(ch.OtherSettings) > 65535 ||
				optionalLen(ch.Setting) > 65535 || optionalLen(ch.ModelMapping) > 65535 || optionalLen(ch.StatusMapping) > 65535) {
			return fmt.Errorf("%w: invalid channel", ErrSnapshotInvalid)
		}
		if ch.ChannelInfo != nil && (ch.ChannelInfo.MultiKeySize < 0 || len(ch.ChannelInfo.MultiKeyStatusList) > 10000 || len(ch.ChannelInfo.MultiKeyMode) > 32) {
			return fmt.Errorf("%w: invalid channel info", ErrSnapshotInvalid)
		}
		channels[ch.ID] = true
	}
	for _, a := range s.Abilities {
		if !channels[a.ChannelID] || a.Model == "" || a.Group == "" || len(a.Model) > 255 || len(a.Group) > 64 {
			return fmt.Errorf("%w: invalid ability", ErrSnapshotInvalid)
		}
	}
	if len(s.Options) > 4096 {
		return fmt.Errorf("%w: too many options", ErrSnapshotInvalid)
	}
	for k, v := range s.Options {
		if k == "" || len(k) > 255 || len(v) > 1<<20 {
			return fmt.Errorf("%w: invalid option", ErrSnapshotInvalid)
		}
	}
	return nil
}

func optionalLen(v *string) int {
	if v == nil {
		return 0
	}
	return len(*v)
}

func isHexString(v string) bool {
	for _, r := range v {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

type dataNodeSnapshotState struct {
	ID           int    `gorm:"primaryKey;autoIncrement:false"`
	Fingerprint  string `gorm:"type:varchar(64);not null"`
	Payload      string `gorm:"type:text;not null"`
	FetchedAt    int64  `gorm:"type:bigint;not null"`
	ExpiresAt    int64  `gorm:"type:bigint;not null"`
	PriceVersion string `gorm:"type:varchar(128);not null"`
}

func (dataNodeSnapshotState) TableName() string { return "data_node_snapshot_state" }

type snapshotMeta struct {
	loaded       bool
	fingerprint  string
	fetchedAt    int64
	expiresAt    int64
	priceVersion string
}

// SnapshotCache is the data node's local SQLite replica of control-plane
// configuration. A new snapshot replaces the previous one in one transaction,
// while freshness and pricing metadata are mirrored in memory for O(1) reads.
type SnapshotCache struct {
	db       *gorm.DB
	now      func() time.Time
	mu       sync.RWMutex
	lifetime time.Duration
	meta     snapshotMeta
}

func OpenSnapshotCache(path string) (*SnapshotCache, error) {
	if strings.TrimSpace(path) == "" || path != strings.TrimSpace(path) ||
		path == ":memory:" || strings.HasPrefix(strings.ToLower(path), "file:") || strings.ContainsAny(path, "?#\x00") {
		return nil, errors.New("data node snapshot path must be a plain file")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := prepareStoreFile(absolute); err != nil {
		return nil, err
	}
	dsn := absolute + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(&dataNodeSnapshotState{}); err != nil {
		closeGormDB(db)
		return nil, err
	}
	conn, err := db.DB()
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	conn.SetConnMaxLifetime(0)
	conn.SetConnMaxIdleTime(0)
	cache := &SnapshotCache{db: db, now: time.Now, lifetime: nodebilling.SnapshotLifetime}
	var state dataNodeSnapshotState
	if err := db.Select("fingerprint", "fetched_at", "expires_at", "price_version").Where("id = ?", 1).First(&state).Error; err == nil {
		cache.meta = snapshotMeta{
			loaded:       true,
			fingerprint:  state.Fingerprint,
			fetchedAt:    state.FetchedAt,
			expiresAt:    state.ExpiresAt,
			priceVersion: state.PriceVersion,
		}
	}
	return cache, nil
}

// SetLifetime sets how long an applied or confirmed snapshot stays fresh.
// Callers using a refresh interval longer than the default should scale this
// to at least 3x the interval so snapshots do not expire between ticks.
func (c *SnapshotCache) SetLifetime(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.mu.Lock()
	c.lifetime = d
	c.mu.Unlock()
}

func (c *SnapshotCache) currentLifetime() time.Duration {
	c.mu.RLock()
	d := c.lifetime
	c.mu.RUnlock()
	if d <= 0 {
		return nodebilling.SnapshotLifetime
	}
	return d
}

// invalidate stops serving a partially applied replica even if SQLite is
// unavailable. Keep the persisted rollback watermark. InitialSync always
// rebuilds the replica from a full snapshot after a restart.
func (c *SnapshotCache) invalidate() {
	c.mu.Lock()
	c.meta = snapshotMeta{}
	c.mu.Unlock()
}

// Fresh reports whether the cached snapshot metadata is valid at the given time
// without touching SQLite or decoding the snapshot payload.
func (c *SnapshotCache) Fresh(at time.Time) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	ok := c.meta.loaded && at.Unix() < c.meta.expiresAt
	c.mu.RUnlock()
	return ok
}

// Fingerprint returns the active snapshot fingerprint when fresh at at.
func (c *SnapshotCache) Fingerprint(at time.Time) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.meta.loaded || at.Unix() >= c.meta.expiresAt {
		return "", false
	}
	return c.meta.fingerprint, true
}

// PriceVersionAt returns the cached pricing version when fresh at at.
func (c *SnapshotCache) PriceVersionAt(at time.Time) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.meta.loaded || at.Unix() >= c.meta.expiresAt {
		return ""
	}
	return c.meta.priceVersion
}

func (c *SnapshotCache) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return closeGormDB(c.db)
}

// Apply stores a validated snapshot. FetchedAt must not move backwards, so a
// replayed response cannot replace a newer state or extend its expiration.
func (c *SnapshotCache) Apply(snapshot *nodebilling.Snapshot, fingerprint string, fetchedAt time.Time) error {
	if err := ValidateSnapshot(snapshot); err != nil {
		return err
	}
	if !isHexString(fingerprint) || len(fingerprint) != 64 {
		return fmt.Errorf("%w: invalid fingerprint", ErrSnapshotInvalid)
	}
	// The replica DB holds upstream channel config (with Key encrypted); the
	// snapshot cache needs only metadata and fingerprints, never plaintext keys,
	// proxy credentials, or custom auth headers.
	stored := *snapshot
	stored.Channels = append([]nodebilling.SnapshotChannel(nil), snapshot.Channels...)
	for i := range stored.Channels {
		stored.Channels[i].Key = ""
		stored.Channels[i].Other = ""
		stored.Channels[i].OtherSettings = ""
		stored.Channels[i].Setting = nil
		stored.Channels[i].HeaderOverride = nil
		stored.Channels[i].ParamOverride = nil
	}
	payload, err := common.Marshal(&stored)
	if err != nil {
		return err
	}
	fetched := fetchedAt.Unix()
	expiresAt := fetchedAt.Add(c.currentLifetime()).Unix()
	priceVersion := nodebilling.PriceVersion(snapshot.Options, snapshot.CountToken)
	state := dataNodeSnapshotState{
		ID: 1, Fingerprint: fingerprint, Payload: string(payload), FetchedAt: fetched,
		ExpiresAt: expiresAt, PriceVersion: priceVersion,
	}
	err = c.db.Transaction(func(tx *gorm.DB) error {
		var current dataNodeSnapshotState
		err := tx.Select("fetched_at").Where("id = ?", 1).First(&current).Error
		if err == nil && fetched < current.FetchedAt {
			return ErrSnapshotRollback
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Save(&state).Error
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.meta = snapshotMeta{
		loaded:       true,
		fingerprint:  fingerprint,
		fetchedAt:    fetched,
		expiresAt:    expiresAt,
		priceVersion: priceVersion,
	}
	c.mu.Unlock()
	return nil
}

// Current returns the snapshot if it has not expired.
func (c *SnapshotCache) Current(at time.Time) (*nodebilling.Snapshot, string, error) {
	if !c.Fresh(at) {
		return nil, "", ErrSnapshotStale
	}
	var state dataNodeSnapshotState
	if err := c.db.Where("id = ?", 1).First(&state).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ErrSnapshotStale
		}
		return nil, "", err
	}
	if at.Unix() >= state.ExpiresAt {
		return nil, "", ErrSnapshotStale
	}
	var snapshot nodebilling.Snapshot
	if err := common.UnmarshalJsonStr(state.Payload, &snapshot); err != nil {
		return nil, "", fmt.Errorf("%w: stored snapshot unreadable", ErrSnapshotInvalid)
	}
	if err := ValidateSnapshot(&snapshot); err != nil {
		return nil, "", err
	}
	return &snapshot, state.Fingerprint, nil
}

func (c *SnapshotCache) PriceVersion() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.meta.loaded {
		return ""
	}
	return c.meta.priceVersion
}

// Confirm extends the validity of an unchanged snapshot after a signed
// not-modified response. Time and the stored fingerprint must still match.
func (c *SnapshotCache) Confirm(fingerprint string, at time.Time) error {
	fetched := at.Unix()
	expiresAt := at.Add(c.currentLifetime()).Unix()
	result := c.db.Model(&dataNodeSnapshotState{}).
		Where("id = ? AND fingerprint = ? AND fetched_at <= ?", 1, fingerprint, fetched).
		Updates(map[string]any{
			"fetched_at": fetched,
			"expires_at": expiresAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrSnapshotStale
	}
	c.mu.Lock()
	if c.meta.loaded && c.meta.fingerprint == fingerprint {
		c.meta.fetchedAt = fetched
		c.meta.expiresAt = expiresAt
	}
	c.mu.Unlock()
	return nil
}

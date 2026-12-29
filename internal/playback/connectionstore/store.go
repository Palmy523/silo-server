// Package connectionstore keeps device connection observations shared by API replicas.
package connectionstore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Silo-Server/silo-server/internal/clientip"
	"github.com/Silo-Server/silo-server/internal/netaccess"
	"github.com/Silo-Server/silo-server/internal/streamlocation"
)

const (
	labelRemote = "remote"
	labelLocal  = "local"
	labelDirect = "direct"
)

// Class is the transport class a connection key identifies.
type Class uint8

const (
	// ClassRegular keys the connection by how the request reaches the server
	// over the regular network: provider, local or remote.
	ClassRegular Class = iota
	// ClassDirect keys the connection by the device's direct path.
	ClassDirect
)

// A home uplink such as Starlink dips for seconds to a minute at a time. A
// learned limit must come from sustained low throughput, fade once the link
// recovers, and never take Auto far below what the link recently proved.
const (
	// TTL is the longest a learned limit applies after its latest observation.
	TTL = 2 * time.Hour
	// LimitHold is how long a learned limit applies at full strength. After
	// it the limit doubles every LimitDoubling, so Auto probes upward again
	// within minutes and a limit stops mattering once it passes the reading.
	LimitHold     = 10 * time.Minute
	LimitDoubling = 10 * time.Minute
	// A rebuffer only records a strike. A limit is learned from a second
	// strike at least StrikeMinSpan after the first and within StrikeWindow of
	// it: the replans of one dip arrive within a minute or two of each other,
	// so they never span StrikeMinSpan, while a link that stays slow stalls
	// the stepped-down plan again minutes later.
	StrikeMinSpan = 3 * time.Minute
	StrikeWindow  = 20 * time.Minute
	// FloorPercent is the share of the connection's reading that no learned
	// limit or rebuffer estimate takes Auto below.
	FloorPercent = 50
	// Retention is how long a row survives without an update.
	Retention = 30 * 24 * time.Hour
)

// Limit is a learned limit: the step-down estimate sustained buffering
// recorded for one device on one connection. Kbps is the limit as it applies
// now, after decay; LearnedKbps is the value learned at ObservedAt.
type Limit struct {
	Kbps        int
	LearnedKbps int
	ObservedAt  time.Time
	ExpiresAt   time.Time
}

// newLimit is the limit learned as kbps, age after it was observed.
func newLimit(kbps int, observedAt time.Time, age time.Duration) *Limit {
	return &Limit{Kbps: DecayedKbps(kbps, age), LearnedKbps: kbps, ObservedAt: observedAt, ExpiresAt: observedAt.Add(TTL)}
}

// DecayedKbps is a limit learned as kbps, age after it was observed: kbps
// through LimitHold, then doubled at LimitHold and every LimitDoubling after.
func DecayedKbps(kbps int, age time.Duration) int {
	if age <= LimitHold {
		return kbps
	}
	steps := min(int((age-LimitHold)/LimitDoubling)+1, 16)
	return min(kbps<<steps, 1000000)
}

// Floor is the lowest estimate a limit or a rebuffer may set for a
// connection whose reading is reading; 0 without a reading.
func Floor(reading int) int {
	return reading * FloorPercent / 100
}

// Probe is the latest connection speed test a device reported. LowerBound
// marks a test that proved only "at least Kbps".
type Probe struct {
	Kbps       int
	LowerBound bool
	MeasuredAt time.Time
	Transport  string
}

// Sample is the best throughput playback reached on a connection, kept as a
// lower bound on its speed.
type Sample struct {
	Kbps       int
	MeasuredAt time.Time
}

// ProbeResult is one reported speed test, bounded by the API before it
// reaches the store. Manual marks a test the viewer started.
type ProbeResult struct {
	Kbps       int
	Bytes      int64
	DurationMS int
	Transport  string
	LowerBound bool
	Manual     bool
}

// State is what the calling device sees for the connection it is using now.
type State struct {
	Probe          *Probe
	PlaybackSample *Sample
	AutoBudgetKbps *int
	Connection     string
	LearnedLimit   *Limit
}

// Store reads and writes playback_connections. Every method on a nil Store,
// and every per-device method without a device or connection key, does
// nothing: a request with no device identity neither learns nor applies.
type Store struct{ Pool *pgxpool.Pool }

// Key never retains a public address. IPv6 rotations within a /64 share a key.
// An unresolved address has no identity and must not share another viewer's limit.
//
// ClassDirect returns directKey, the device's direct key from the direct
// state; an empty directKey is an unresolved path with no identity, never the
// regular key. ClassRegular never reads the direct path of ctx: an address
// keys the same way whichever transport carried the request.
func Key(ctx context.Context, secret string, class Class, directKey string) (key, label string) {
	if class == ClassDirect {
		return directKey, labelDirect
	}
	if provider := netaccess.PathFromContext(ctx).Provider; provider != "" {
		return "provider:" + provider, "provider:" + provider
	}
	ip := net.ParseIP(clientip.FromContext(ctx))
	if ip == nil {
		return "", labelRemote
	}
	// The address alone classifies the request: Path.Direct makes
	// streamlocation.FromContext answer remote, which would key a LAN request
	// that also holds a direct path as a remote one.
	if !clientip.ForwardedClientUnknown(ctx) && streamlocation.FromMetadata(clientip.FromContext(ctx), "") == streamlocation.Local {
		return labelLocal, labelLocal
	}
	if secret == "" {
		return "", labelRemote
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	} else {
		ip = ip.Mask(net.CIDRMask(64, 128))
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("playback-connection-v1\x00"))
	mac.Write(ip)
	return "remote:" + hex.EncodeToString(mac.Sum(nil)), labelRemote
}

// Get returns the unexpired learned limit for a device on a connection.
func (s *Store) Get(ctx context.Context, user int, device, key string) (*Limit, error) {
	if s == nil || device == "" || key == "" {
		return nil, nil
	}
	var (
		kbps     int
		observed time.Time
		age      float64
	)
	err := s.Pool.QueryRow(ctx, `
		SELECT limit_kbps, observed_at, extract(epoch FROM now() - observed_at)
		FROM playback_connections
		WHERE user_id = $1 AND device_id = $2 AND connection_key = $3
		  AND limit_kbps IS NOT NULL AND observed_at > now() - $4::interval`,
		user, device, key, TTL).Scan(&kbps, &observed, &age)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return newLimit(kbps, observed, time.Duration(age*float64(time.Second))), nil
}

// ReportRebuffer records a buffering client's step-down estimate and says
// whether it became the learned limit. The first rebuffer of an episode is
// only a strike; repeats within StrikeMinSpan keep the strike's start and its
// highest estimate. A rebuffer between StrikeMinSpan and StrikeWindow after
// the strike began learns the higher of the two estimates as the limit. A
// strike older than StrikeWindow is replaced.
func (s *Store) ReportRebuffer(ctx context.Context, user int, device, key string, kbps int) (bool, error) {
	if s == nil || device == "" || key == "" {
		return false, nil
	}
	const pending = `playback_connections.strike_kbps IS NOT NULL AND playback_connections.strike_at > now() - $6::interval`
	const promote = `(` + pending + ` AND playback_connections.strike_at <= now() - $5::interval)`
	var learned bool
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO playback_connections (user_id, device_id, connection_key, strike_kbps, strike_at, updated_at)
		VALUES ($1, $2, $3, $4, now(), now())
		ON CONFLICT (user_id, device_id, connection_key) DO UPDATE
		SET limit_kbps = CASE WHEN `+promote+` THEN GREATEST(playback_connections.strike_kbps, $4) ELSE playback_connections.limit_kbps END,
		    observed_at = CASE WHEN `+promote+` THEN now() ELSE playback_connections.observed_at END,
		    strike_kbps = CASE WHEN `+promote+` THEN NULL WHEN `+pending+` THEN GREATEST(playback_connections.strike_kbps, $4) ELSE $4 END,
		    strike_at = CASE WHEN `+promote+` THEN NULL WHEN `+pending+` THEN playback_connections.strike_at ELSE now() END,
		    updated_at = now()
		RETURNING observed_at IS NOT NULL AND observed_at = now()`,
		user, device, key, kbps, StrikeMinSpan, StrikeWindow).Scan(&learned)
	return learned, err
}

// Observe records a learned limit directly, replacing any earlier one and
// restarting its TTL. Playback learns through ReportRebuffer.
func (s *Store) Observe(ctx context.Context, user int, device, key string, kbps int) error {
	if s == nil || device == "" || key == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO playback_connections (user_id, device_id, connection_key, limit_kbps, observed_at, updated_at)
		VALUES ($1, $2, $3, $4, now(), now())
		ON CONFLICT (user_id, device_id, connection_key) DO UPDATE
		SET limit_kbps = EXCLUDED.limit_kbps, observed_at = now(), updated_at = now()`,
		user, device, key, kbps)
	return err
}

// Clear removes a learned limit and any pending strike, and keeps the probe
// and plan summary.
func (s *Store) Clear(ctx context.Context, user int, device, key string) error {
	if s == nil || device == "" || key == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE playback_connections
		SET limit_kbps = NULL, observed_at = NULL, strike_kbps = NULL, strike_at = NULL, updated_at = now()
		WHERE user_id = $1 AND device_id = $2 AND connection_key = $3`,
		user, device, key)
	return err
}

// DeleteDevices deletes every row of the named devices on the account.
func (s *Store) DeleteDevices(ctx context.Context, user int, devices []string) error {
	if s == nil || len(devices) == 0 {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM playback_connections WHERE user_id = $1 AND device_id = ANY($2)`, user, devices)
	return err
}

// Cleanup deletes rows that have not been updated within Retention.
func (s *Store) Cleanup(ctx context.Context) error {
	if s == nil {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM playback_connections WHERE updated_at < now() - $1::interval`, Retention)
	return err
}

// Reading is the connection's measured speed: the higher of the probe and the
// playback sample, or 0 without either. Callers pass only those within their
// lifetime.
func Reading(probe *Probe, sample *Sample) int {
	kbps := 0
	if probe != nil {
		kbps = probe.Kbps
	}
	if sample != nil && sample.Kbps > kbps {
		kbps = sample.Kbps
	}
	return kbps
}

// HouseholdReading is the best reading any of the account's devices holds on
// connection key within lifetime: a speed test, the best test kept, or a
// playback sample. A device that is new to the connection, such as a TV whose
// app was reinstalled, has no history of its own, and a test it runs while
// another stream fills the home uplink would otherwise set Auto alone.
func (s *Store) HouseholdReading(ctx context.Context, user int, key string, lifetime time.Duration) (int, error) {
	if s == nil || key == "" {
		return 0, nil
	}
	var kbps *int
	err := s.Pool.QueryRow(ctx, `
		SELECT max(GREATEST(
		         CASE WHEN measured_at > now() - $3::interval THEN probe_kbps END,
		         CASE WHEN probe_best_at > now() - $3::interval THEN probe_best_kbps END,
		         CASE WHEN sample_at > now() - $3::interval THEN sample_kbps END))
		FROM playback_connections
		WHERE user_id = $1 AND connection_key = $2`,
		user, key, lifetime).Scan(&kbps)
	if err != nil || kbps == nil {
		return 0, err
	}
	return *kbps, nil
}

// Budget uses the same margin as Auto (playback.StreamBudgetKbpsV3): 80% of
// the lower of the Reading and the learned limit, capped by capKbps. The
// limit counts no lower than the Floor of the Reading. A missing measurement
// is not a zero-speed link.
func Budget(probe *Probe, sample *Sample, limit *Limit, capKbps int) *int {
	reading := Reading(probe, sample)
	kbps := reading
	if limit != nil {
		if limited := max(limit.Kbps, Floor(reading)); kbps == 0 || limited < kbps {
			kbps = limited
		}
	}
	if kbps == 0 {
		return nil
	}
	kbps = kbps * 8 / 10
	if capKbps > 0 {
		kbps = min(kbps, capKbps)
	}
	return &kbps
}

// recoverSQL clears a learned limit and a pending strike that the reading $4
// shows the link outran: the dip that set them is over.
const recoverSQL = `
		    limit_kbps = CASE WHEN playback_connections.limit_kbps < $4 THEN NULL ELSE playback_connections.limit_kbps END,
		    observed_at = CASE WHEN playback_connections.limit_kbps < $4 THEN NULL ELSE playback_connections.observed_at END,
		    strike_kbps = CASE WHEN playback_connections.strike_kbps < $4 THEN NULL ELSE playback_connections.strike_kbps END,
		    strike_at = CASE WHEN playback_connections.strike_kbps < $4 THEN NULL ELSE playback_connections.strike_at END`

// ReportProbe stores a device's latest speed test on a connection and keeps
// the best test within lifetime, the reading lifetime, so one low automatic
// test cannot replace a good history. A test faster than the learned limit
// or a pending strike clears it. A manual test, which the viewer started,
// also restarts the history and clears the playback sample, so an older,
// higher reading cannot outvote it.
func (s *Store) ReportProbe(ctx context.Context, user int, device, key string, result ProbeResult, lifetime time.Duration) error {
	if s == nil || device == "" || key == "" {
		return nil
	}
	const replaceBest = `($9 OR playback_connections.probe_best_kbps IS NULL OR playback_connections.probe_best_kbps <= $4 OR playback_connections.probe_best_at <= now() - $10::interval)`
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO playback_connections (user_id, device_id, connection_key, probe_kbps, probe_bytes, probe_duration_ms, probe_transport, probe_lower_bound, measured_at, probe_best_kbps, probe_best_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now(), $4, now(), now())
		ON CONFLICT (user_id, device_id, connection_key) DO UPDATE
		SET probe_kbps = $4, probe_bytes = $5, probe_duration_ms = $6, probe_transport = $7, probe_lower_bound = $8, measured_at = now(), updated_at = now(),
		    probe_best_kbps = CASE WHEN `+replaceBest+` THEN $4 ELSE playback_connections.probe_best_kbps END,
		    probe_best_at = CASE WHEN `+replaceBest+` THEN now() ELSE playback_connections.probe_best_at END,
		    sample_kbps = CASE WHEN $9 THEN NULL ELSE playback_connections.sample_kbps END,
		    sample_at = CASE WHEN $9 THEN NULL ELSE playback_connections.sample_at END,`+recoverSQL,
		user, device, key, result.Kbps, result.Bytes, result.DurationMS, result.Transport, result.LowerBound, result.Manual, lifetime)
	return err
}

// ReportSample keeps the best playback throughput on a connection: kbps
// replaces the kept sample when it is at least as high, or when the kept one
// is older than lifetime, the reading lifetime. A sample faster than the
// learned limit or a pending strike clears it.
func (s *Store) ReportSample(ctx context.Context, user int, device, key string, kbps int, lifetime time.Duration) error {
	if s == nil || device == "" || key == "" {
		return nil
	}
	const replace = `(playback_connections.sample_kbps IS NULL OR playback_connections.sample_kbps <= $4 OR playback_connections.sample_at <= now() - $5::interval)`
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO playback_connections (user_id, device_id, connection_key, sample_kbps, sample_at, updated_at)
		VALUES ($1, $2, $3, $4, now(), now())
		ON CONFLICT (user_id, device_id, connection_key) DO UPDATE
		SET sample_kbps = CASE WHEN `+replace+` THEN $4 ELSE playback_connections.sample_kbps END,
		    sample_at = CASE WHEN `+replace+` THEN now() ELSE playback_connections.sample_at END,
		    updated_at = now(),`+recoverSQL,
		user, device, key, kbps, lifetime)
	return err
}

// AdminConnection is one connection a device used, as the admin device page
// shows it. ID is the opaque connection key the admin reset addresses.
type AdminConnection struct {
	ID             string
	Connection     string
	Probe          *Probe
	PlaybackSample *Sample
	// ProbeBest is the best speed test within its lifetime, kept so a single
	// low test does not replace the connection's history.
	ProbeBest    *Sample
	LearnedLimit *Limit
	PlanSummary  *PlanSummary
}

// List returns a device's retained connections, most recently updated first.
func (s *Store) List(ctx context.Context, user int, device string) ([]AdminConnection, error) {
	return s.list(ctx, user, device, "")
}

// Connection returns a device's retained row for one connection, or nil: its
// readings whatever their age, and its learned limit while unexpired.
func (s *Store) Connection(ctx context.Context, user int, device, key string) (*AdminConnection, error) {
	if s == nil || device == "" || key == "" {
		return nil, nil
	}
	rows, err := s.list(ctx, user, device, key)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// list reads a device's retained rows, only key's row when key is set.
func (s *Store) list(ctx context.Context, user int, device, key string) ([]AdminConnection, error) {
	result := []AdminConnection{}
	if s == nil {
		return result, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT connection_key, probe_kbps, probe_lower_bound, measured_at, probe_transport,
		       sample_kbps, sample_at,
		       CASE WHEN observed_at > now() - $3::interval THEN limit_kbps END,
		       CASE WHEN observed_at > now() - $3::interval THEN observed_at END,
		       coalesce(extract(epoch FROM now() - observed_at), 0),
		       probe_best_kbps, probe_best_at,
		       plan_summary
		FROM playback_connections
		WHERE user_id = $1 AND device_id = $2 AND updated_at > now() - $4::interval
		  AND ($5::text = '' OR connection_key = $5)
		ORDER BY updated_at DESC`,
		user, device, TTL, Retention, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r AdminConnection
		var probeKbps, sampleKbps, limitKbps, bestKbps *int
		var lowerBound bool
		var measured, sampled, observed, bestAt *time.Time
		var transport *string
		var age float64
		if err := rows.Scan(&r.ID, &probeKbps, &lowerBound, &measured, &transport, &sampleKbps, &sampled, &limitKbps, &observed, &age, &bestKbps, &bestAt, &r.PlanSummary); err != nil {
			return nil, err
		}
		if bestKbps != nil && bestAt != nil {
			r.ProbeBest = &Sample{Kbps: *bestKbps, MeasuredAt: *bestAt}
		}
		r.Connection = r.ID
		if strings.HasPrefix(r.ID, labelRemote+":") {
			r.Connection = labelRemote
		}
		if strings.HasPrefix(r.ID, labelDirect+":") {
			r.Connection = labelDirect
		}
		if probeKbps != nil && measured != nil && transport != nil {
			r.Probe = &Probe{Kbps: *probeKbps, LowerBound: lowerBound, MeasuredAt: *measured, Transport: *transport}
		}
		if sampleKbps != nil && sampled != nil {
			r.PlaybackSample = &Sample{Kbps: *sampleKbps, MeasuredAt: *sampled}
		}
		if limitKbps != nil && observed != nil {
			r.LearnedLimit = newLimit(*limitKbps, *observed, time.Duration(age*float64(time.Second)))
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// PlanSummary is the latest plan_summary route event a device reported on a
// connection, with the server's receipt time.
type PlanSummary struct {
	PlanID      string            `json:"plan_id"`
	ReportedAt  time.Time         `json:"reported_at"`
	Diagnostics map[string]string `json:"diagnostics"`
}

// ReportSummary keeps the newest plan summary; an older one that arrives late
// does not replace it.
func (s *Store) ReportSummary(ctx context.Context, user int, device, key string, summary PlanSummary) error {
	if s == nil || device == "" || key == "" {
		return nil
	}
	body, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO playback_connections (user_id, device_id, connection_key, plan_summary, summary_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (user_id, device_id, connection_key) DO UPDATE
		SET plan_summary = $4, summary_at = $5, updated_at = now()
		WHERE playback_connections.summary_at IS NULL OR playback_connections.summary_at <= $5`,
		user, device, key, body, summary.ReportedAt)
	return err
}

package connectionstore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Silo-Server/silo-server/internal/clientip"
	"github.com/Silo-Server/silo-server/internal/netaccess"
)

func TestConnectionIdentity(t *testing.T) {
	key := func(ip, secret string) string {
		k, _ := Key(clientip.SetContext(context.Background(), ip), secret, ClassRegular, "")
		return k
	}
	if key("192.168.1.1", "secret") != "local" || key("::1", "secret") != "local" {
		t.Fatal("private address must be local")
	}
	a := key("2001:db8:1234:abcd::1", "secret")
	if a != key("2001:db8:1234:abcd::2", "secret") {
		t.Fatal("IPv6 rotations must share the /64 key")
	}
	if a == key("2001:db8:1234:abce::1", "secret") || a == key("2001:db8:1234:abcd::1", "other") {
		t.Fatal("prefix and secret must isolate keys")
	}
	if strings.Contains(a, "2001") || !strings.HasPrefix(a, "remote:") || len(a) != 71 {
		t.Fatalf("unexpected opaque key %q", a)
	}
	if key("invalid", "secret") != "" || key("8.8.8.8", "") != "" {
		t.Fatal("unknown identity must not share a key")
	}
}

// The direct class keys a connection by the device's direct key and nothing
// else; the regular class never reads the direct path, so an N4 request keys
// like any other request from the same address.
func TestConnectionKeyClasses(t *testing.T) {
	ctx := clientip.SetContext(context.Background(), "203.0.113.7")
	regular, label := Key(ctx, "secret", ClassRegular, "")
	if !strings.HasPrefix(regular, "remote:") || label != labelRemote {
		t.Fatalf("regular key = %q (%s)", regular, label)
	}
	viaDirect := netaccess.WithPath(ctx, netaccess.Path{Direct: &netaccess.DirectPath{HostID: "api", PeerKey: "nodekey:peer", UserID: 7, DeviceID: "tv-1", Class: "direct"}})
	if got, gotLabel := Key(viaDirect, "secret", ClassRegular, "ignored"); got != regular || gotLabel != label {
		t.Fatalf("a request on the direct path keyed %q (%s), want the regular key %q", got, gotLabel, regular)
	}
	// A LAN address stays local when the request also rides the direct path:
	// the regular key never reads Path.Direct.
	lan := clientip.SetContext(context.Background(), "192.168.1.10")
	local, _ := Key(lan, "secret", ClassRegular, "")
	lanDirect := netaccess.WithPath(lan, netaccess.Path{Direct: &netaccess.DirectPath{HostID: "api", PeerKey: "nodekey:peer", UserID: 7, DeviceID: "tv-1", Class: "direct"}})
	if got, _ := Key(lanDirect, "secret", ClassRegular, ""); got != local || local != labelLocal {
		t.Fatalf("a LAN request on the direct path keyed %q, want %q (plain LAN key %q)", got, labelLocal, local)
	}
	direct, label := Key(ctx, "secret", ClassDirect, "direct:abc")
	if direct != "direct:abc" || label != labelDirect {
		t.Fatalf("direct key = %q (%s)", direct, label)
	}
	if key, label := Key(ctx, "secret", ClassDirect, ""); key != "" || label != labelDirect {
		t.Fatalf("an unresolved direct path got key %q (%s), want none", key, label)
	}
}

func TestStoreLifecycle(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var user int
	if err := pool.QueryRow(ctx, `INSERT INTO users(username,role) VALUES($1,'user') RETURNING id`, fmt.Sprintf("connection-test-%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user) }()
	s := &Store{Pool: pool}
	if err := s.Observe(ctx, user, "device", "local", 44100); err != nil {
		t.Fatal(err)
	}
	limit, err := s.Get(ctx, user, "device", "local")
	if err != nil || limit == nil || limit.Kbps != 44100 || limit.ExpiresAt.Sub(limit.ObservedAt) != TTL {
		t.Fatalf("read: %+v %v", limit, err)
	}
	other, err := s.Get(ctx, user, "other", "local")
	if err != nil || other != nil {
		t.Fatal("device isolation failed")
	}
	if err := s.Observe(ctx, user, "device", "local", 22120); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE playback_connections SET observed_at=now()-interval '8 days' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	limit, err = s.Get(ctx, user, "device", "local")
	if err != nil || limit != nil {
		t.Fatal("expired limit applied")
	}
	if _, err := pool.Exec(ctx, `UPDATE playback_connections SET updated_at=now()-interval '31 days' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM playback_connections WHERE user_id=$1`, user).Scan(&count); err != nil || count != 0 {
		t.Fatal("retention failed", err)
	}
	if err := s.Observe(ctx, user, "device", "local", 44100); err != nil {
		t.Fatal(err)
	}
	checkResetPreservesObservations(t, s, user)
	checkManualTest(t, s, user)
	if err := s.Observe(ctx, user, "device", "local", 44100); err != nil {
		t.Fatal(err)
	}
	if err := s.Observe(ctx, user, "other", "local", 44100); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDevices(ctx, user, []string{"device"}); err != nil {
		t.Fatal(err)
	}
	limit, err = s.Get(ctx, user, "device", "local")
	if err != nil || limit != nil {
		t.Fatal("device deletion retained limit")
	}
	if other, err := s.Get(ctx, user, "other", "local"); err != nil || other == nil {
		t.Fatal("device deletion removed another device's limit", err)
	}
}

func TestBudgetVectors(t *testing.T) {
	data, err := os.ReadFile("../../../docs/design/schemas/buffering-quality/v1/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Cases []struct {
			Name   string `json:"name"`
			Probe  int    `json:"probe_kbps"`
			Sample int    `json:"playback_sample_kbps"`
			Limit  int    `json:"learned_limit_kbps"`
			Cap    int    `json:"admin_cap_kbps"`
			Want   *int   `json:"expected_kbps"`
		} `json:"connection_budget_cases"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Cases) == 0 {
		t.Fatal("no connection vectors")
	}
	for _, v := range vectors.Cases {
		t.Run(v.Name, func(t *testing.T) {
			var p *Probe
			var sample *Sample
			var l *Limit
			if v.Probe > 0 {
				p = &Probe{Kbps: v.Probe}
			}
			if v.Sample > 0 {
				sample = &Sample{Kbps: v.Sample}
			}
			if v.Limit > 0 {
				l = &Limit{Kbps: v.Limit}
			}
			got := Budget(p, sample, l, v.Cap)
			if (got == nil) != (v.Want == nil) || (got != nil && *got != *v.Want) {
				t.Fatalf("budget=%v want=%v", got, v.Want)
			}
		})
	}
}

func checkResetPreservesObservations(t *testing.T, s *Store, user int) {
	t.Helper()
	ctx := t.Context()
	if err := s.ReportProbe(ctx, user, "device", "local", ProbeResult{Kbps: 40000, Bytes: 10000000, DurationMS: 2000, Transport: "wifi"}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.ReportSummary(ctx, user, "device", "local", PlanSummary{PlanID: "plan-1", ReportedAt: time.Now(), Diagnostics: map[string]string{"stall_count": "2"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List(ctx, user, "device")
	if err != nil || len(rows) != 1 || rows[0].LearnedLimit == nil || rows[0].LearnedLimit.Kbps != 44100 || rows[0].LearnedLimit.ExpiresAt.Sub(rows[0].LearnedLimit.ObservedAt) != TTL {
		t.Fatalf("admin view lost the limit: %+v %v", rows, err)
	}
	if err := s.Clear(ctx, user, "device", "local"); err != nil {
		t.Fatal(err)
	}
	limit, err := s.Get(ctx, user, "device", "local")
	if err != nil || limit != nil {
		t.Fatal("reset failed")
	}
	rows, err = s.List(ctx, user, "device")
	if err != nil || len(rows) != 1 || rows[0].LearnedLimit != nil || rows[0].Probe == nil || rows[0].Probe.Kbps != 40000 || rows[0].PlanSummary == nil {
		t.Fatalf("reset lost observations: %+v %v", rows, err)
	}
}

// checkManualTest: a test faster than the learned limit clears it, whether the
// viewer started it or not, and a slower one keeps it. Only a manual test
// clears the playback sample.
func checkManualTest(t *testing.T, s *Store, user int) {
	t.Helper()
	ctx := t.Context()
	for _, step := range []struct {
		kbps         int
		manual, kept bool
	}{
		{kbps: 30000, kept: true},
		{kbps: 44100, manual: true, kept: true},
		{kbps: 60000},
		{kbps: 60000, manual: true},
	} {
		if err := s.Observe(ctx, user, "device", "local", 44100); err != nil {
			t.Fatal(err)
		}
		if err := s.ReportSample(ctx, user, "device", "local", 20000, 7*24*time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := s.ReportProbe(ctx, user, "device", "local", ProbeResult{Kbps: step.kbps, Bytes: 1, DurationMS: 1, Transport: "wifi", Manual: step.manual}, 7*24*time.Hour); err != nil {
			t.Fatal(err)
		}
		if limit, err := s.Get(ctx, user, "device", "local"); err != nil || (limit != nil) != step.kept {
			t.Fatalf("after a %d kbps test (manual %v): limit %+v (%v), want kept %v", step.kbps, step.manual, limit, err, step.kept)
		}
		if c, err := s.Connection(ctx, user, "device", "local"); err != nil || c == nil || (c.PlaybackSample != nil) == step.manual {
			t.Fatalf("after a %d kbps test (manual %v): row %+v (%v), want the sample kept only after an automatic test", step.kbps, step.manual, c, err)
		}
	}
}

// TestReadingsDB: a probe keeps whether it was a lower bound, and a playback
// sample is replaced only by a higher one, or by any once the kept sample is
// older than the reading lifetime.
func TestReadingsDB(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var user int
	if err := pool.QueryRow(ctx, `INSERT INTO users(username,role) VALUES($1,'user') RETURNING id`, fmt.Sprintf("connection-readings-%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user) }()
	s := &Store{Pool: pool}
	const lifetime = 7 * 24 * time.Hour

	if err := s.ReportProbe(ctx, user, "device", "local", ProbeResult{Kbps: 115000, Bytes: 7187500, DurationMS: 500, Transport: "ethernet", LowerBound: true}, lifetime); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Connection(ctx, user, "device", "local"); err != nil || c == nil || c.Probe == nil || c.Probe.Kbps != 115000 || !c.Probe.LowerBound {
		t.Fatalf("lower-bound probe read back as %+v (%v)", c, err)
	}
	if c, err := s.Connection(ctx, user, "device", "remote:other"); err != nil || c != nil {
		t.Fatalf("another connection's row read back as %+v (%v)", c, err)
	}
	for _, step := range []struct {
		report, want int
		age          string
	}{
		{report: 30000, want: 30000},
		{report: 20000, want: 30000},
		{report: 40000, want: 40000},
		{age: "8 days", report: 10000, want: 10000},
	} {
		if step.age != "" {
			if _, err := pool.Exec(ctx, `UPDATE playback_connections SET sample_at = now() - $2::interval WHERE user_id = $1`, user, step.age); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.ReportSample(ctx, user, "device", "local", step.report, lifetime); err != nil {
			t.Fatal(err)
		}
		if c, err := s.Connection(ctx, user, "device", "local"); err != nil || c == nil || c.PlaybackSample == nil || c.PlaybackSample.Kbps != step.want {
			t.Fatalf("after a %d sample (kept one aged %q): %+v (%v), want %d", step.report, step.age, c, err, step.want)
		}
	}
	rows, err := s.List(ctx, user, "device")
	if err != nil || len(rows) != 1 || rows[0].Probe == nil || !rows[0].Probe.LowerBound || rows[0].PlaybackSample == nil || rows[0].PlaybackSample.Kbps != 10000 {
		t.Fatalf("admin view: %+v (%v)", rows, err)
	}
}

// TestLimitDecayAndFloor: a learned limit holds for LimitHold, then doubles
// every LimitDoubling; the budget never counts a limit below the Floor of the
// reading, so a brief dip cannot take Auto far below what the link proved.
func TestLimitDecayAndFloor(t *testing.T) {
	for _, tc := range []struct {
		age  time.Duration
		want int
	}{
		{0, 1000},
		{LimitHold, 1000},
		{LimitHold + time.Second, 2000},
		{LimitHold + LimitDoubling, 4000},
		{LimitHold + 3*LimitDoubling, 16000},
		{TTL, 1000000},
	} {
		if got := DecayedKbps(1000, tc.age); got != tc.want {
			t.Errorf("DecayedKbps(1000, %v) = %d, want %d", tc.age, got, tc.want)
		}
	}
	// Mom on 2026-12-28: 7938 kbps proven by playback, 2044 kbps learned from
	// one evening dip. The floor keeps Auto at 80% of half the reading.
	sample := &Sample{Kbps: 7938}
	if got := Budget(nil, sample, &Limit{Kbps: 2044}, 0); got == nil || *got != 3175 {
		t.Fatalf("floored budget = %v, want 3175", got)
	}
	// A limit above the floor still applies as learned.
	if got := Budget(nil, sample, &Limit{Kbps: 5000}, 0); got == nil || *got != 4000 {
		t.Fatalf("limit above the floor = %v, want 4000", got)
	}
	// Without a reading there is nothing to floor against.
	if got := Budget(nil, nil, &Limit{Kbps: 800}, 0); got == nil || *got != 640 {
		t.Fatalf("limit without a reading = %v, want 640", got)
	}
}

// TestBriefDipDB: on a link that dips briefly (a Starlink uplink), one
// rebuffer, or a burst of them from the same dip, learns no limit, and one
// low speed test does not replace the connection's best. Only a second
// episode at least StrikeMinSpan later learns a limit; it decays, and a
// faster playback sample clears it.
func TestBriefDipDB(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var user int
	if err := pool.QueryRow(ctx, `INSERT INTO users(username,role) VALUES($1,'user') RETURNING id`, fmt.Sprintf("brief-dip-%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user) }()
	s := &Store{Pool: pool}
	const key, lifetime = "remote:dip", 7 * 24 * time.Hour
	age := func(column string, by time.Duration) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE playback_connections SET `+column+` = now() - $2::interval WHERE user_id = $1 AND `+column+` IS NOT NULL`, user, by); err != nil {
			t.Fatal(err)
		}
	}
	rebuffer := func(kbps int, wantLearned bool) {
		t.Helper()
		learned, err := s.ReportRebuffer(ctx, user, "tv", key, kbps)
		if err != nil || learned != wantLearned {
			t.Fatalf("rebuffer at %d: learned=%v (%v), want %v", kbps, learned, err, wantLearned)
		}
	}
	noLimit := func(when string) {
		t.Helper()
		if limit, err := s.Get(ctx, user, "tv", key); err != nil || limit != nil {
			t.Fatalf("%s: limit %+v (%v), want none", when, limit, err)
		}
	}

	if err := s.ReportProbe(ctx, user, "tv", key, ProbeResult{Kbps: 8000, Bytes: 1000000, DurationMS: 1000, Transport: "wifi"}, lifetime); err != nil {
		t.Fatal(err)
	}
	// One dip: the client's replans all arrive within a minute or two.
	rebuffer(1500, false)
	age("strike_at", time.Minute)
	rebuffer(1100, false)
	age("strike_at", 2*time.Minute)
	rebuffer(800, false)
	noLimit("after one dip's burst of rebuffers")

	// A single low automatic test is kept as the latest but not as the best.
	if err := s.ReportProbe(ctx, user, "tv", key, ProbeResult{Kbps: 334, Bytes: 41751, DurationMS: 1000, Transport: "other"}, lifetime); err != nil {
		t.Fatal(err)
	}
	c, err := s.Connection(ctx, user, "tv", key)
	if err != nil || c == nil || c.Probe == nil || c.Probe.Kbps != 334 || c.ProbeBest == nil || c.ProbeBest.Kbps != 8000 {
		t.Fatalf("after a 334 kbps test: %+v (%v), want latest 334 and best 8000", c, err)
	}
	if c.LearnedLimit != nil {
		t.Fatalf("a low test learned a limit: %+v", c.LearnedLimit)
	}

	// A dip long past the strike window starts over.
	age("strike_at", StrikeWindow+time.Minute)
	rebuffer(1000, false)
	noLimit("after a rebuffer outside the strike window")

	// A faster playback sample ends the episode: its strike is cleared, so a
	// later rebuffer starts a new one.
	if err := s.ReportSample(ctx, user, "tv", key, 6000, lifetime); err != nil {
		t.Fatal(err)
	}
	age("strike_at", 5*time.Minute)
	rebuffer(1000, false)
	noLimit("after playback recovered between two rebuffers")

	// Sustained: the stepped-down plan stalls again minutes later.
	age("strike_at", 4*time.Minute)
	rebuffer(1200, true)
	limit, err := s.Get(ctx, user, "tv", key)
	if err != nil || limit == nil || limit.Kbps != 1200 || limit.LearnedKbps != 1200 {
		t.Fatalf("sustained buffering learned %+v (%v), want 1200", limit, err)
	}
	// The limit decays once its hold is over.
	age("observed_at", LimitHold+LimitDoubling+time.Minute)
	if limit, err = s.Get(ctx, user, "tv", key); err != nil || limit == nil || limit.Kbps != 4800 || limit.LearnedKbps != 1200 {
		t.Fatalf("decayed limit %+v (%v), want 4800 from 1200", limit, err)
	}
	// Playback that outruns the limit clears it.
	if err := s.ReportSample(ctx, user, "tv", key, 3000, lifetime); err != nil {
		t.Fatal(err)
	}
	noLimit("after a faster playback sample")

	// A manual test restarts the best-test history.
	if err := s.ReportProbe(ctx, user, "tv", key, ProbeResult{Kbps: 2000, Bytes: 250000, DurationMS: 1000, Transport: "wifi", Manual: true}, lifetime); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Connection(ctx, user, "tv", key); err != nil || c == nil || c.ProbeBest == nil || c.ProbeBest.Kbps != 2000 {
		t.Fatalf("after a manual test: %+v (%v), want best 2000", c, err)
	}
}

package contract

import (
	"fmt"
	"sort"
	"testing"
	"time"
)

// budget is the promise about contract lookups: under half a millisecond, so an
// agent asking "what does the pool package offer?" never waits on Atrui.
const budget = 500 * time.Microsecond

// project writes a project with n packages, each with a contract the size of
// the pool's, and returns its cache.
func project(tb testing.TB, n int) Cache {
	tb.Helper()
	root := tb.TempDir()
	for i := 0; i < n; i++ {
		writeContract(tb, root, fmt.Sprintf("internal/pkg%02d/interface.go", i), poolContract)
	}
	c, err := New(root)
	if err != nil {
		tb.Fatal(err)
	}
	return c
}

func percentile(timings []time.Duration, p float64) time.Duration {
	sorted := append([]time.Duration(nil), timings...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[min(int(p*float64(len(sorted))), len(sorted)-1)]
}

// BenchmarkContractRegistry times looking a package's contract up, which is
// what the `atrui contract <pkg>` command does for an agent. Run it with:
// go test -bench ContractRegistry ./internal/contract
func BenchmarkContractRegistry(b *testing.B) {
	c := project(b, 40)
	names := c.Packages()
	if len(names) != 40 {
		b.Fatalf("the project has %d contracts, want 40", len(names))
	}
	timings := make([]time.Duration, 0, 1<<16)
	b.ResetTimer()
	i := 0
	for b.Loop() {
		start := time.Now()
		if _, err := c.Get(names[i%len(names)]); err != nil {
			b.Fatal(err)
		}
		timings = append(timings, time.Since(start))
		i++
	}
	b.StopTimer()

	p50, p95 := percentile(timings, 0.50), percentile(timings, 0.95)
	b.ReportMetric(float64(p50.Nanoseconds())/1000, "p50-µs")
	b.ReportMetric(float64(p95.Nanoseconds())/1000, "p95-µs")
	if len(timings) >= 100 && p95 >= budget {
		b.Fatalf("p95 is %v: a contract lookup must stay under %v", p95, budget)
	}
}

// The same promise as a test, so the ordinary test run keeps it. It is
// skipped under -race (see raceDetectorOn), where everything runs several
// times slower than in the real program.
func TestAContractLookupIsUnderHalfAMillisecond(t *testing.T) {
	if raceDetectorOn || testing.Short() {
		t.Skip("speed is only checked without -race and -short")
	}
	c := project(t, 40)
	names := c.Packages()
	for attempt := 0; attempt < 3; attempt++ {
		timings := make([]time.Duration, 0, 2000)
		for i := 0; i < 2000; i++ {
			start := time.Now()
			if _, err := c.Get(names[i%len(names)]); err != nil {
				t.Fatal(err)
			}
			timings = append(timings, time.Since(start))
		}
		p50, p95 := percentile(timings, 0.50), percentile(timings, 0.95)
		if p95 < budget {
			t.Logf("p50 %v, p95 %v over %d lookups", p50, p95, len(timings))
			return
		}
		if attempt == 2 {
			t.Fatalf("p50 %v, p95 %v: over the %v budget in every attempt", p50, p95, budget)
		}
	}
}

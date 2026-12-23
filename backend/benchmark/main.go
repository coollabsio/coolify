// The load generator runs in the benchmark's loopback-only network namespace.
// It takes no external target address and never prints credentials or bodies.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

type fixture struct {
	Projects                int
	UUID, Token             string
	Team                    int64
	Server, Service, Writer string
	Targets                 []string
}

type target struct {
	runtime string
	url     string
	token   string
	body    []byte
	patch   *patchWork
}

var client = &http.Client{
	Timeout:       20 * time.Second,
	Transport:     &http.Transport{MaxIdleConns: 256, MaxIdleConnsPerHost: 128, DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (t target) read(buf *bytes.Buffer) error {
	return t.request(buf, nil, "")
}

func (t target) request(buf *bytes.Buffer, remaining *int, patch string) error {
	method, status := "GET", 200
	var payload io.Reader
	if patch != "" {
		method, status = "PATCH", 201
		payload = strings.NewReader(patch)
	}
	req, err := http.NewRequest(method, t.url, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if patch != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if t.token != "" {
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		return fmt.Errorf("%s returned %d", t.runtime, res.StatusCode)
	}
	if remaining != nil {
		*remaining, err = strconv.Atoi(res.Header.Get("X-RateLimit-Remaining"))
		if err != nil {
			return fmt.Errorf("%s missing rate limit", t.runtime)
		}
	}
	buf.Reset()
	if _, err = buf.ReadFrom(res.Body); err != nil {
		return err
	}
	if t.body != nil && !bytes.Equal(buf.Bytes(), t.body) {
		return fmt.Errorf("%s response changed", t.runtime)
	}
	return nil
}

// Check Go first, before PHP can touch this token or start its rate window.
func verifyEffects(f fixture) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, "postgres://postgres@127.0.0.1/coolify_benchmark?sslmode=disable")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close(ctx)
	id, _, _ := strings.Cut(f.Token, "|")
	used := func() bool {
		var value bool
		if err := db.QueryRow(ctx, "SELECT last_used_at IS NOT NULL FROM personal_access_tokens WHERE id=$1", id).Scan(&value); err != nil {
			log.Fatal("cannot read fixture usage")
		}
		return value
	}
	read := func(runtime, port string) int {
		t := target{runtime: runtime, url: "http://127.0.0.1:" + port + "/api/v1/version", token: f.Token}
		var remaining int
		if err := t.request(new(bytes.Buffer), &remaining, ""); err != nil {
			log.Fatal(err)
		}
		return remaining
	}
	if used() {
		log.Fatal("fixture token already used")
	}
	remaining := read("go", "8082")
	if !used() {
		log.Fatal("Go did not update token usage")
	}
	if read("php", "8080") != remaining-1 {
		log.Fatal("rate limits are not shared")
	}
	log.Print("Go token usage and shared rate limits verified")
}

func equivalent(left, right []byte) bool {
	if bytes.Equal(left, right) {
		return true
	}
	var a, b any
	return json.Unmarshal(left, &a) == nil && json.Unmarshal(right, &b) == nil && reflect.DeepEqual(a, b)
}

func verify(endpoint string, f fixture) []target {
	path := "/api/v1/" + endpoint
	switch endpoint {
	case "health":
		f.Token = ""
	case "detail":
		path = "/api/v1/projects/" + f.UUID
	case "environments":
		path = "/api/v1/projects/" + f.UUID + "/environments"
	case "resources":
		path = "/api/v1/servers/" + f.Server + "/resources"
	case "patch":
		path = "/api/v1/projects/"
		f.Token = f.Writer
	}
	pair := []target{
		{runtime: "php", url: "http://127.0.0.1:8080" + path, token: f.Token},
		{runtime: "go", url: "http://127.0.0.1:8082" + path, token: f.Token},
	}
	if endpoint == "patch" {
		for i := range pair {
			pair[i].patch = &patchWork{fixture: f}
		}
		return pair
	}
	for i, t := range pair {
		var buf bytes.Buffer
		if err := t.read(&buf); err != nil {
			log.Fatalf("preflight %s: %v", endpoint, err)
		}
		pair[i].body = buf.Bytes()
	}
	if !equivalent(pair[0].body, pair[1].body) {
		log.Fatalf("preflight %s: responses differ", endpoint)
	}
	switch endpoint {
	case "projects":
		var projects []struct{ UUID string }
		if json.Unmarshal(pair[0].body, &projects) != nil || len(projects) != f.Projects {
			log.Fatal("unexpected project count")
		}
	case "detail":
		var item struct{ UUID string }
		if json.Unmarshal(pair[0].body, &item) != nil || item.UUID != f.UUID {
			log.Fatal("unexpected project")
		}
	case "tags", "teams", "team", "teams/current", "environments", "resources":
		if !matchesFixture(endpoint, pair[0].body, f) {
			log.Fatalf("unexpected %s response", endpoint)
		}
	case "health":
		if string(pair[0].body) != "OK" {
			log.Fatal("upgrade not ready")
		}
	case "version":
		if len(pair[0].body) == 0 {
			log.Fatal("empty version")
		}
	default:
		log.Fatal("unknown route")
	}
	return pair
}

func percentile(sorted []time.Duration, p int) time.Duration {
	return sorted[(len(sorted)*p+99)/100-1]
}

func (t target) counter(file string, fields ...string) int64 {
	b, err := os.ReadFile("/stats/" + t.runtime + "/" + file)
	if err != nil {
		log.Fatal(err)
	}
	var total int64
	for _, field := range fields {
		_, tail, ok := strings.Cut("\n"+string(b), "\n"+field+" ")
		if !ok {
			log.Fatalf("missing cgroup counter %s", field)
		}
		s, _, _ := strings.Cut(tail, "\n")
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			log.Fatal(err)
		}
		total += n
	}
	return total
}

// Count private anonymous pages plus shared memory (including OPcache) once per container.
func (t target) memory() float64 {
	return float64(t.counter("memory.stat", "anon", "shmem")) / (1024 * 1024)
}

func queries(db *pgx.Conn) int64 {
	var calls int64
	err := db.QueryRow(context.Background(), `SELECT coalesce(sum(calls),0)::bigint FROM pg_stat_statements
 WHERE dbid = (SELECT oid FROM pg_database WHERE datname='coolify_benchmark')`).Scan(&calls)
	if err != nil {
		log.Fatal(err)
	}
	return calls
}

// Each worker keeps one request in flight. Finish outstanding requests before stopping the clock.
func (t target) load(n int, duration time.Duration) ([]time.Duration, time.Duration) {
	var wg sync.WaitGroup
	samples := make([][]time.Duration, n)
	start := time.Now()
	for i := range n {
		wg.Go(func() {
			buf := bytes.NewBuffer(make([]byte, 0, len(t.body)+512))
			for {
				before := time.Now()
				var err error
				if t.patch == nil {
					err = t.read(buf)
				} else {
					err = t.update(buf, i)
				}
				if err != nil {
					log.Fatal(err)
				}
				samples[i] = append(samples[i], time.Since(before))
				if time.Since(start) >= duration {
					return
				}
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	return slices.Concat(samples...), elapsed
}

func (t target) measure(db *pgx.Conn, run, size int, endpoint string, n int, warm, duration time.Duration, baseline float64) {
	if t.patch != nil {
		t.patch.prepare(n)
	}
	t.load(n, warm)
	if t.patch != nil {
		t.patch.check()
		t.patch.prepare(n)
	}
	before := queries(db)
	idle := t.memory()
	stop := make(chan struct{})
	peak := make(chan float64)
	go func() {
		high := idle
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				peak <- max(high, t.memory())
				return
			case <-tick.C:
				high = max(high, t.memory())
			}
		}
	}()
	cpu := t.counter("cpu.stat", "usage_usec")
	samples, elapsed := t.load(n, duration)
	used := t.counter("cpu.stat", "usage_usec") - cpu
	close(stop)
	calls := queries(db) - before
	if t.patch != nil {
		t.patch.check()
	}
	if calls <= 0 {
		log.Fatal("no application queries measured")
	}
	slices.Sort(samples)
	var sum time.Duration
	for _, s := range samples {
		sum += s
	}
	count := float64(len(samples))
	fmt.Printf("%d,%d,%s,%d,%s,%d,%.4f,%.2f,%.3f,%.3f,%.3f,%.2f,%.1f,%.1f,%.1f,%.3f\n",
		run, size, endpoint, n, t.runtime, len(samples), elapsed.Seconds(), count/elapsed.Seconds(), sum.Seconds()*1000/count,
		percentile(samples, 95).Seconds()*1000, percentile(samples, 99).Seconds()*1000,
		float64(used)/elapsed.Seconds()/1e4, baseline, idle, <-peak, float64(calls)/count)
}

func main() {
	phase2 := flag.Bool("phase2", false, "use --phase2 for metadata reads and audited PATCH, default concurrency 1,2,4,8 (max 10)")
	patchOnly := flag.Bool("patch-only", false, "with --phase2, measure only audited project updates")
	duration := flag.Duration("duration", 5*time.Second, "measured time per case before draining")
	warm := flag.Duration("warmup", time.Second, "warmup per case")
	runs := flag.Int("runs", 1, "matrix repetitions, reversing runtime order each repeat")
	concurrency := flag.String("concurrency", "", "comma-separated in-flight request counts (1-100, default 1,10,50,100)")
	flag.Parse()
	if (*patchOnly && !*phase2) || *runs < 1 || *duration <= 0 || *warm <= 0 || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *concurrency == "" {
		*concurrency = "1,10,50,100"
		if *phase2 {
			*concurrency = "1,2,4,8"
		}
	}
	var levels []int
	for s := range strings.SplitSeq(*concurrency, ",") {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 || (*phase2 && n > 10) {
			log.Fatal("invalid concurrency")
		}
		levels = append(levels, n)
	}
	data, err := os.ReadFile("/fixtures/data.json")
	if err != nil {
		log.Fatal(err)
	}
	var fixtures []fixture
	if json.Unmarshal(data, &fixtures) != nil || len(fixtures) != 2 {
		log.Fatal("invalid fixtures")
	}
	db, err := pgx.Connect(context.Background(), "postgres://postgres@127.0.0.1/postgres?sslmode=disable")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close(context.Background())
	// Neither server has received a request yet.
	baseline := map[string]float64{}
	for _, runtime := range []string{"go", "php"} {
		baseline[runtime] = target{runtime: runtime}.memory()
	}
	verify("health", fixtures[0])
	verifyEffects(fixtures[0])
	var version bytes.Buffer
	if err := (target{url: "http://127.0.0.1:8080/check-opcache", runtime: "php-fpm"}).read(&version); err != nil {
		log.Fatal(err)
	}
	log.Printf("PHP-FPM %s with OPcache verified", version.String())
	fmt.Println("run,projects,endpoint,concurrency,runtime,requests,seconds,rps,mean_ms,p95_ms,p99_ms,cpu_pct,idle_mib,warm_mib,peak_mib,sql_per_request")
	for run := 1; run <= *runs; run++ {
		for i, f := range fixtures {
			endpoints := []string{"projects", "detail"}
			if i == 0 {
				endpoints = append([]string{"health", "version"}, endpoints...)
			}
			if *patchOnly {
				endpoints = []string{"patch"}
			} else if *phase2 {
				endpoints = []string{"environments", "resources", "patch"}
				if i == 0 {
					endpoints = append([]string{"team", "teams", "teams/current", "tags"}, endpoints...)
				}
			}
			for _, endpoint := range endpoints {
				log.Printf("run %d: %s (%d projects)", run, endpoint, f.Projects)
				pair := verify(endpoint, f)
				if run%2 == 0 {
					slices.Reverse(pair)
				}
				for _, n := range levels {
					for _, t := range pair {
						t.measure(db, run, f.Projects, endpoint, n, *warm, *duration, baseline[t.runtime])
					}
					slices.Reverse(pair)
				}
			}
		}
	}
}

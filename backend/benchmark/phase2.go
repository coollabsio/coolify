package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

func matchesFixture(endpoint string, body []byte, f fixture) bool {
	type item struct {
		ID               int64
		UUID, Name, Type string
	}
	if endpoint == "team" || endpoint == "teams/current" {
		var team item
		return json.Unmarshal(body, &team) == nil && team.ID == f.Team
	}
	var rows []item
	if json.Unmarshal(body, &rows) != nil || len(rows) != 1 {
		return false
	}
	switch endpoint {
	case "teams":
		return rows[0].ID == f.Team
	case "tags":
		return rows[0].Name == "benchmark"
	case "environments":
		return rows[0].Name == "production"
	case "resources":
		return rows[0].Type == "service" && rows[0].UUID == f.Service
	}
	return false
}

// Each worker owns a project. No two concurrent PATCHes can collapse into a
// single audit event or benchmark the no-op path.
type patchWork struct {
	fixture fixture
	counts  []int
	lastID  int64
}

func patchName(count int) string {
	if count%2 == 0 {
		return "Bench A"
	}
	return "Bench B"
}

func (t target) update(buf *bytes.Buffer, i int) error {
	p := t.patch
	p.counts[i]++
	uuid, name := p.fixture.Targets[i], patchName(p.counts[i])
	t.url += uuid
	if err := t.request(buf, nil, `{"name":"`+name+`"}`); err != nil {
		return err
	}
	want := []byte(`{"uuid":"` + uuid + `","name":"` + name + `","description":null}`)
	if !equivalent(buf.Bytes(), want) {
		return fmt.Errorf("%s unexpected PATCH response", t.runtime)
	}
	return nil
}

// Run state probes outside the timing and pg_stat_statements intervals.
func (p *patchWork) state(prepare bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, "postgres://postgres@127.0.0.1/coolify_benchmark?sslmode=disable")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close(ctx)
	cache := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", DB: 1})
	defer cache.Close()
	key := "pilot_database_pilot_cache_global_search_items_" + strconv.FormatInt(p.fixture.Team, 10)
	if prepare {
		result, err := db.Exec(ctx, `UPDATE projects SET name=$1, updated_at='2000-01-01' WHERE team_id=$2 AND uuid=ANY($3)`, patchName(0), p.fixture.Team, p.fixture.Targets[:len(p.counts)])
		if err != nil || result.RowsAffected() != int64(len(p.counts)) {
			log.Fatal("cannot reset benchmark projects")
		}
		if err := db.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM audit_events`).Scan(&p.lastID); err != nil {
			log.Fatal(err)
		}
		if err := cache.Set(ctx, key, "stale", 0).Err(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if n, err := cache.Exists(ctx, key).Result(); err != nil || n != 0 {
		log.Fatal("project cache was not evicted")
	}
	id, _, _ := strings.Cut(p.fixture.Writer, "|")
	for i, count := range p.counts {
		var name string
		var updated bool
		var audited int
		err := db.QueryRow(ctx, `SELECT p.name,p.updated_at > '2000-01-01',(
    SELECT count(*) FROM audit_events a WHERE a.id>$3 AND a.event='api.project.updated'
    AND a.team_id=p.team_id AND a.resource_uuid=p.uuid AND a.actor_token_id=$4 AND a.changes IS NOT NULL)
   FROM projects p WHERE p.team_id=$1 AND p.uuid=$2 AND p.description IS NULL`,
			p.fixture.Team, p.fixture.Targets[i], p.lastID, id).Scan(&name, &updated, &audited)
		if err != nil || name != patchName(count) || !updated || audited != count {
			log.Fatal("PATCH persistence, timestamp or audit count mismatch")
		}
	}
}

func (p *patchWork) prepare(n int) {
	if len(p.fixture.Targets) < n || p.fixture.Writer == "" {
		log.Fatal("missing Phase 2 fixture. Use --phase2")
	}
	p.counts = make([]int, n)
	p.state(true)
}

func (p *patchWork) check() { p.state(false) }

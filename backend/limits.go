package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// The pilot runs in one process. Laravel Go rate.Attempt uses a token bucket,
// while the PHP API resets the entire counter one minute after the first hit.
type limits struct {
	mu      sync.Mutex
	entries map[string]*window
	sweepAt int64
}

type window struct {
	hits, strikes        int
	reset, until, forget int64
}

func (l *limits) entry(key string, now int64) *window {
	if l.entries == nil {
		l.entries = make(map[string]*window)
	}
	if now >= l.sweepAt {
		for k, v := range l.entries {
			if now >= v.reset && now >= v.forget {
				delete(l.entries, k)
			}
		}
		l.sweepAt = now + 60
	}
	v := l.entries[key]
	if v == nil {
		v = &window{}
		l.entries[key] = v
	}
	if now >= v.reset {
		v.hits = 0
		v.reset = now + 60
	}
	return v
}

func (l *limits) allow(w http.ResponseWriter, key string, maxHits int, now int64) bool {
	l.mu.Lock()
	v := l.entry("api:"+key, now)
	ok := v.hits < maxHits
	if ok {
		v.hits++
	}
	left, reset := max(0, maxHits-v.hits), v.reset
	l.mu.Unlock()
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(maxHits))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(left))
	if !ok {
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
		reject(w, reset-now, "Too Many Attempts.")
	}
	return ok
}

func (l *limits) blocked(key string, now int64) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v := l.entries[key]; v != nil {
		return max(0, v.until-now)
	}
	return 0
}

func (l *limits) record(key string, status, limit int, now int64) {
	if limit <= 0 || !(status == 401 || status == 403 || (status == 404 && strings.HasPrefix(key, "ip:"))) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.entry(key, now)
	if now < v.until {
		return
	}
	v.hits++
	if v.hits >= limit {
		if now >= v.forget {
			v.strikes = 0
		}
		v.until = now + [3]int64{60, 300, 900}[min(2, v.strikes)]
		v.strikes++
		v.forget = now + 3600
		v.hits, v.reset = 0, 0
	}
}

func reject(w http.ResponseWriter, wait int64, message string) {
	w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(http.StatusTooManyRequests)
	json.NewEncoder(w).Encode(map[string]string{"message": message})
}

func (l *limits) checkBlock(w http.ResponseWriter, key string, now int64) bool {
	if wait := l.blocked(key, now); wait > 0 {
		reject(w, wait, fmt.Sprintf("Too many failed API requests. Retry after %d seconds.", wait))
		return true
	}
	return false
}

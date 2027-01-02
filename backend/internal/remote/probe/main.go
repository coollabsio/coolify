// Command probe lets the PHP comparison suite call the remote and outbound packages. It reads a JSON
// list of operations from stdin and writes one result for each. It is not part of a release.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"time"

	"app/internal/cryptreader"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/sqltext"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

type operation struct {
	Op                string
	Server            int64
	Commands          []string
	Command, User     string
	Path, Content, To string
	Input             *string
	Known, Locked     []string
	Chunks            []string
	Opts              struct {
		IgnoreErrors, NoSudo, DisableMultiplexing, Short bool
		Timeout, MaxAttempts                             int
	}

	Rule                       outbound.Rule
	Method, URL, Token         string
	JSON                       any
	Header                     map[string]string
	Redirects                  outbound.Redirects
	Checked                    bool
	Tries, TimeoutMilliseconds int
	WhenServerError            bool
	Storage                    int64
}

type result struct {
	Value any    `json:"value"`
	Error string `json:"error,omitempty"`
	Code  int    `json:"code,omitempty"`
}

func main() {
	var operations []operation
	if err := json.NewDecoder(os.Stdin).Decode(&operations); err != nil {
		log.Fatal(err)
	}
	p := probe{}
	if url := os.Getenv("DATABASE_URL"); url != "" {
		db, err := sql.Open("pgx", url)
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		p.db = sqltext.New(db)
		key, err := cryptreader.New()
		if err != nil {
			log.Fatal(err)
		}
		options := remote.Options{DB: p.db, Key: key, OnHostKeyMismatch: func(_ context.Context, id int64) { p.mismatches = append(p.mismatches, id) }}
		if values, locks := os.Getenv("COOLIFY_CACHE_URL"), os.Getenv("COOLIFY_QUEUE_URL"); values != "" && locks != "" {
			options.Cache = remote.RedisCache{Values: connect(values), Locks: connect(locks), Prefix: os.Getenv("REDIS_PREFIX") + os.Getenv("CACHE_PREFIX")}
		}
		p.runner = remote.New(options)
	}
	p.http = outbound.New(p.db, os.Getenv("COOLIFY_CLOUD") == "true")
	if raw := os.Getenv("PROBE_HOSTS"); raw != "" {
		var hosts map[string][]netip.Addr
		if err := json.Unmarshal([]byte(raw), &hosts); err != nil {
			log.Fatal(err)
		}
		p.http.LookupHost = func(host string) []netip.Addr {
			if ips, ok := hosts[host]; ok {
				return ips
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}
		}
	}
	results := make([]result, len(operations))
	for i, o := range operations {
		value, err := p.do(context.Background(), o)
		results[i].Value = value
		if err != nil {
			results[i].Value = nil
			results[i].Error = err.Error()
			if failure, ok := errors.AsType[*remote.Error](err); ok {
				results[i].Code = failure.Code
			}
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}

func connect(url string) *redis.Client {
	options, err := redis.ParseURL(url)
	if err != nil {
		log.Fatal(err)
	}
	return redis.NewClient(options)
}

type probe struct {
	db         *sqltext.DB
	runner     *remote.Runner
	http       *outbound.Client
	mismatches []int64
}

func (p *probe) do(ctx context.Context, o operation) (any, error) {
	switch o.Op {
	case "sudo lines":
		return remote.SudoLines(o.Commands, o.User), nil
	case "sudo line":
		return remote.SudoLine(o.Command, o.User), nil
	case "redact":
		return remote.Redact(o.Content, o.Known, o.Locked), nil
	case "utf8":
		return remote.SanitizeUTF8(string(decode(o.Content))), nil
	case "complete output":
		pending, taken := "", []string{}
		for i, chunk := range o.Chunks {
			pending += chunk
			taken = append(taken, remote.TakeCompleteOutput(&pending, i == len(o.Chunks)-1))
		}
		return taken, nil
	case "validate url":
		return p.http.Validate(ctx, o.Rule, "url", o.URL, o.To), nil
	case "resolve url":
		target, err := p.http.Resolve(ctx, o.Rule, o.URL)
		if err != nil {
			return nil, err
		}
		ips := []string{}
		for _, ip := range target.IPs {
			ips = append(ips, ip.String())
		}
		return map[string]any{"host": target.Host, "port": target.Port, "ips": ips}, nil
	case "http":
		return p.request(ctx, o)
	case "cleanup keys":
		now, err := time.Parse(time.RFC3339, o.Content)
		if err != nil {
			return nil, err
		}
		return nil, p.runner.CleanupKeys(ctx, now)
	case "cleanup mux":
		return nil, p.runner.CleanupMux(ctx)
	case "mismatches":
		return p.mismatches, nil
	case "test storage":
		storage, err := outbound.LoadStorage(ctx, p.db, p.runner.Key, o.Storage)
		if err != nil {
			return nil, err
		}
		pathStyle, err := p.http.TestStorage(ctx, storage, o.To)
		return map[string]any{"path_style": pathStyle}, err
	case "s3":
		storage, err := outbound.LoadStorage(ctx, p.db, p.runner.Key, o.Storage)
		if err != nil {
			return nil, err
		}
		response, err := p.http.S3(ctx, storage, o.Method, o.Path, nil, []byte(o.Content))
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": response.Status, "body": string(response.Body), "length": response.Header.Get("Content-Length")}, nil
	}
	server, err := remote.LoadServer(ctx, p.db, o.Server)
	if err != nil {
		return nil, err
	}
	opts := remote.Opts{IgnoreErrors: o.Opts.IgnoreErrors, NoSudo: o.Opts.NoSudo, DisableMultiplexing: o.Opts.DisableMultiplexing,
		Short: o.Opts.Short, MaxAttempts: o.Opts.MaxAttempts, Timeout: time.Duration(o.Opts.Timeout) * time.Second}
	text := func(out remote.Output, err error) (any, error) {
		if err != nil || out.Null {
			return nil, err
		}
		return out.Text, nil
	}
	switch o.Op {
	case "run":
		return text(p.runner.Run(ctx, server, o.Commands, opts))
	case "write":
		return nil, p.runner.WriteFile(ctx, server, o.Path, o.Content, opts)
	case "upload":
		return text(p.runner.Upload(ctx, server, o.Path, o.To, opts))
	case "download":
		return text(p.runner.Download(ctx, server, o.Path, o.To, opts))
	case "stream":
		output := map[string]string{remote.Stdout: "", remote.Stderr: ""}
		done, err := p.runner.Stream(ctx, server, remote.DeploymentLine(o.Command, server.User), remote.StreamOpts{
			Input: o.Input, OnOutput: func(stream, chunk string) { output[stream] += chunk }})
		return map[string]any{"code": done.Code, "output": output}, err
	case "probe":
		software, algorithm, err := p.runner.Probe(ctx, server)
		return []string{software, algorithm}, err
	case "assert managed here":
		return nil, server.AssertNotTransferredAway()
	case "stop master":
		p.runner.StopMaster(ctx, server)
		return nil, nil
	}
	return nil, fmt.Errorf("unknown operation %q", o.Op)
}

func decode(base64 string) []byte {
	var data []byte
	if err := json.Unmarshal([]byte(`"`+base64+`"`), &data); err != nil {
		log.Fatal(err)
	}
	return data
}

func (p *probe) request(ctx context.Context, o operation) (any, error) {
	req := outbound.Request{Method: o.Method, URL: o.URL, Token: o.Token, JSON: o.JSON, Header: o.Header, Redirects: o.Redirects,
		Timeout: time.Duration(o.TimeoutMilliseconds) * time.Millisecond,
		Retry:   outbound.Retry{Times: o.Tries, Delay: outbound.Backoff(time.Millisecond)}}
	if o.Checked {
		req.Rule = &o.Rule
	}
	if o.WhenServerError {
		req.Retry.When = func(err error) bool {
			status, ok := errors.AsType[*outbound.StatusError](err)
			return !ok || status.Response.Status >= 500
		}
	}
	response, err := p.http.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	message := ""
	if err := response.Err(); err != nil {
		message = err.Error()
	}
	return map[string]any{"status": response.Status, "body": string(response.Body), "message": message}, nil
}
